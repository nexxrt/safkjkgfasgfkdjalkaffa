import {
  parseWidgetPresentation, requiredPresentationFacts, selectWidgetFrame,
  type DrawingFrame, type PresentationFactName, type PresentationFacts, type WidgetPresentation,
} from "./widget-presentation";

// Trusted host boundary, not a module-facing SDK, persistent grant store or
// publisher verifier. The resource owner must authorize the exact request.
export interface WidgetPresentationIdentity {
  readonly accountId: string;
  readonly moduleId: string;
  readonly moduleVersion: string;
  readonly artifactSha256: string;
  readonly bindingId: string;
}
export type WidgetPresentationRequest = Readonly<WidgetPresentationIdentity & (
  {operation: "select-frame"; facts: readonly PresentationFactName[]} |
  {operation: "open-own-module"; facts: readonly []}
)>;
export type WidgetPresentationPolicy = (request: WidgetPresentationRequest) => boolean;
export interface WidgetPresentationSelection {
  readonly presentation: WidgetPresentation;
  readonly frame: DrawingFrame;
}
export interface WidgetPresentationBinding {
  readonly identity: WidgetPresentationIdentity;
  readonly requests: readonly WidgetPresentationRequest[];
  isCurrent(): boolean;
  select(facts: PresentationFacts): WidgetPresentationSelection | null;
  open(): boolean;
  revoke(): void;
}
interface HostBinding {
  accountId: string;
  moduleId: string;
  moduleVersion: string;
  isCurrent(): boolean;
  canReadTelemetry(): boolean;
  authorize: WidgetPresentationPolicy;
  openOwnModule(): void;
}

const deny = (): never => { throw new Error("Widget presentation binding unavailable"); };
const emptyFacts: Readonly<PresentationFacts> = Object.freeze({
  connected: false, latencyMs: 0, idleSeconds: 0, loadHigh: false,
  hasServerVersion: false, updateAvailable: false,
});

export async function bindPresentationForHost(raw: string, host: HostBinding): Promise<WidgetPresentationBinding> {
  const {accountId, moduleId, moduleVersion, isCurrent, canReadTelemetry, authorize, openOwnModule} = host;
  if (!isCurrent() || typeof authorize !== "function" || typeof openOwnModule !== "function") deny();
  const presentation = parseWidgetPresentation(raw);
  const required = requiredPresentationFacts(presentation);
  if (required.length && !canReadTelemetry()) deny();
  // Hash exactly the bytes interpreted by this parser. This does not prove a
  // publisher identity; approval is the resource owner's separate decision.
  const bytes = new TextEncoder().encode(raw);
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  if (!isCurrent() || (required.length && !canReadTelemetry())) deny();
  const identity = Object.freeze({
    accountId, moduleId, moduleVersion, bindingId: crypto.randomUUID(),
    artifactSha256: Array.from(digest, b => b.toString(16).padStart(2, "0")).join(""),
  });
  const readRequest: WidgetPresentationRequest = Object.freeze({
    ...identity, operation: "select-frame", facts: required,
  });
  const openRequest: WidgetPresentationRequest = Object.freeze({
    ...identity, operation: "open-own-module", facts: Object.freeze([] as []),
  });
  let revoked = false;
  const current = () => !revoked && isCurrent();
  const allowed = (request: WidgetPresentationRequest) => {
    const eligible = () => current() && (request.operation !== "select-frame" ||
      !request.facts.length || canReadTelemetry());
    if (!eligible()) return false;
    try {
      // Only a synchronous explicit true grants this operation. Recheck
      // lifecycle after the policy callback, including reentrant revocation.
      return authorize(request) === true && eligible();
    } catch { return false; }
  };
  return Object.freeze({
    identity, requests: Object.freeze([readRequest, openRequest]), isCurrent: current,
    select(facts: PresentationFacts): WidgetPresentationSelection | null {
      if (!allowed(readRequest)) return null;
      try {
        // Only declared, approved facts are read, never passed to package code.
        // Unused facts receive inert defaults for the existing finite evaluator.
        const selected = {...emptyFacts};
        for (const key of required) Object.assign(selected, {[key]: facts[key]});
        const frame = selectWidgetFrame(presentation, selected);
        return current() && (!required.length || canReadTelemetry()) ?
          Object.freeze({presentation, frame}) : null;
      } catch { return null; }
    },
    open(): boolean {
      if (!allowed(openRequest)) return false;
      openOwnModule();
      return true;
    },
    revoke(): void { revoked = true; },
  });
}
