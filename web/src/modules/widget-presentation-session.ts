import type {
  WidgetPresentationBinding, WidgetPresentationPolicy, WidgetPresentationRequest,
  WidgetPresentationSelection,
} from "./widget-presentation-capability";
import type { PresentationFactName, PresentationFacts } from "./widget-presentation";

// Host-owned, volatile approvals. This is not a persisted package grant store.
// The resource owner must supply current policy and signal policy revisions.
export const MAX_WIDGET_APPROVAL_MS = 5 * 60_000;
type Operation = WidgetPresentationRequest["operation"];
type Subscribe = (listener: () => void) => () => void;

export interface WidgetPresentationOwner {
  authorize: WidgetPresentationPolicy;
  subscribe: Subscribe;
}
export interface WidgetPresentationSession {
  readonly identity: WidgetPresentationBinding["identity"];
  readonly requests: WidgetPresentationBinding["requests"];
  approve(operation: Operation, facts: readonly PresentationFactName[], ttlMs: number): boolean;
  revoke(operation: Operation): void;
  select(facts: PresentationFacts): WidgetPresentationSelection | null;
  canOpen(): boolean;
  open(): boolean;
  getSnapshot(): number;
  subscribe: Subscribe;
  dispose(): void;
}
interface SessionHost {
  bind(policy: WidgetPresentationPolicy): Promise<WidgetPresentationBinding>;
  subscribeRuntime: Subscribe;
  owner: WidgetPresentationOwner;
  onClose(): void;
}

export async function createWidgetPresentationSession(host: SessionHost): Promise<WidgetPresentationSession> {
  const authorizeOwner = host.owner.authorize;
  const subscribeOwner = host.owner.subscribe;
  if (typeof authorizeOwner !== "function" || typeof subscribeOwner !== "function") {
    throw new Error("Widget presentation owner unavailable");
  }
  const grants = new Map<Operation, number>();
  const listeners = new Set<() => void>();
  let revision = 0;
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let binding: WidgetPresentationBinding | undefined;
  let unsubscribeOwner: (() => void) | undefined;
  let unsubscribeRuntime: (() => void) | undefined;

  const publish = () => {
    revision++;
    for (const listener of [...listeners]) {
      try { listener(); } catch { console.error("Widget presentation notification failed"); }
    }
  };
  const cancelTimer = () => {
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
  };
  const current = () => !closed && binding?.isCurrent() === true;
  const liveGrant = (operation: Operation) => {
    const expiry = grants.get(operation);
    return current() && expiry !== undefined && performance.now() < expiry;
  };
  const requestFor = (operation: Operation) => binding?.requests.find(r => r.operation === operation);
  const ownerAllows = (request: WidgetPresentationRequest) => {
    try { return authorizeOwner(request) === true; } catch { return false; }
  };
  const authorize: WidgetPresentationPolicy = request => {
    if (requestFor(request.operation) !== request || !liveGrant(request.operation)) return false;
    const before = revision;
    return ownerAllows(request) && revision === before && liveGrant(request.operation);
  };
  const schedule = () => {
    cancelTimer();
    if (closed || !grants.size) return;
    const next = Math.min(...grants.values());
    timer = setTimeout(() => {
      timer = undefined;
      const now = performance.now();
      let changed = false;
      for (const [operation, expiry] of grants) {
        if (now >= expiry) { grants.delete(operation); changed = true; }
      }
      schedule();
      if (changed) publish();
    }, Math.max(1, Math.ceil(next - performance.now())));
  };
  const invalidate = () => {
    if (closed) return;
    grants.clear();
    cancelTimer();
    // Invalidate even during an in-progress approval with no previous grants.
    publish();
  };
  const unsubscribe = (fn: (() => void) | undefined) => {
    try { fn?.(); } catch { console.error("Widget presentation subscription cleanup failed"); }
  };
  const dispose = () => {
    if (closed) return;
    closed = true;
    binding?.revoke();
    grants.clear();
    cancelTimer();
    unsubscribe(unsubscribeOwner);
    unsubscribe(unsubscribeRuntime);
    host.onClose();
    publish();
    listeners.clear();
  };

  try {
    binding = await host.bind(authorize);
    if (!current()) throw new Error("Widget presentation session unavailable");
    // Install both subscriptions before returning a grant issuer.
    const runtimeUnsubscribe = host.subscribeRuntime(() => { if (!current()) dispose(); });
    if (typeof runtimeUnsubscribe !== "function") throw new Error("Widget presentation runtime unavailable");
    if (closed) unsubscribe(runtimeUnsubscribe); else unsubscribeRuntime = runtimeUnsubscribe;
    if (!current()) throw new Error("Widget presentation session unavailable");
    const ownerUnsubscribe = subscribeOwner(invalidate);
    if (typeof ownerUnsubscribe !== "function") throw new Error("Widget presentation owner unavailable");
    if (closed) unsubscribe(ownerUnsubscribe); else unsubscribeOwner = ownerUnsubscribe;
    if (!current()) throw new Error("Widget presentation owner unavailable");
  } catch (error) {
    dispose();
    throw error;
  }
  const bound = binding;
  return Object.freeze({
    identity: bound.identity,
    requests: bound.requests,
    approve(operation: Operation, facts: readonly PresentationFactName[], ttlMs: number): boolean {
      const request = requestFor(operation);
      if (!current() || !request || !Number.isInteger(ttlMs) || ttlMs < 1 || ttlMs > MAX_WIDGET_APPROVAL_MS ||
          !Array.isArray(facts) || facts.length !== request.facts.length ||
          !request.facts.every((fact, i) => facts[i] === fact)) return false;
      const before = revision;
      if (!ownerAllows(request) || revision !== before || !current()) return false;
      grants.set(operation, performance.now() + ttlMs);
      schedule();
      publish();
      return true;
    },
    revoke(operation: Operation): void {
      if (closed) return;
      grants.delete(operation);
      schedule();
      // Also cancels any in-progress approval of this operation.
      publish();
    },
    select(facts: PresentationFacts): WidgetPresentationSelection | null {
      const before = revision;
      const selected = bound.select(facts);
      return revision === before && liveGrant("select-frame") ? selected : null;
    },
    canOpen(): boolean {
      const request = requestFor("open-own-module");
      return Boolean(request && authorize(request));
    },
    open(): boolean { return bound.open(); },
    getSnapshot: () => revision,
    subscribe(listener: () => void): () => void {
      if (closed) return () => {};
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    dispose,
  });
}
