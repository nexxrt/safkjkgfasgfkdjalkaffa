import type { ModuleEvent } from "./contracts";

interface Subscription {
  id: number;
  moduleId: string;
  pattern: string;
  handler: (event: ModuleEvent) => void;
}

function matchTopicPattern(pattern: string, topic: string): boolean {
  if (pattern === "*" || pattern === topic) return true;
  if (pattern.endsWith(".*")) {
    return topic.startsWith(pattern.slice(0, -1));
  }
  return false;
}

/**
 * Centralized error-isolated EventBus connecting HyperCord Core and client/hybrid modules.
 * Throwing handlers are caught and reported without interrupting Core or other modules.
 */
export class ModuleEventBus {
  private nextId = 1;
  private subs: Subscription[] = [];
  private onError?: (moduleId: string, topic: string, error: unknown) => void;

  constructor(onError?: (moduleId: string, topic: string, error: unknown) => void) {
    this.onError = onError;
  }

  subscribe(moduleId: string, pattern: string, handler: (event: ModuleEvent) => void): () => void {
    const id = this.nextId++;
    this.subs.push({ id, moduleId, pattern, handler });
    return () => {
      this.subs = this.subs.filter((s) => s.id !== id);
    };
  }

  unsubscribeModule(moduleId: string): void {
    this.subs = this.subs.filter((s) => s.moduleId !== moduleId);
  }

  publish(event: ModuleEvent): void {
    const snapshot = this.subs.slice();
    for (const sub of snapshot) {
      if (!matchTopicPattern(sub.pattern, event.topic)) continue;
      try {
        sub.handler(event);
      } catch (err) {
        this.onError?.(sub.moduleId, event.topic, err);
      }
    }
  }

  subscriberCount(): number {
    return this.subs.length;
  }
}
