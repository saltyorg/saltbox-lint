import assert from "node:assert/strict";
import type * as vscode from "vscode";
import { runtimeVscode, type VscodeApi } from "../../src/vscode-runtime.ts";

export interface WaitForOptions {
  timeoutMs?: number;
  intervalMs?: number;
  vscode?: Pick<VscodeApi, "languages">;
  events?: readonly vscode.Event<unknown>[];
  now?: () => number;
  signal?: AbortSignal;
}

/**
 * Waits for `predicate` to return true, waking immediately when VS Code
 * diagnostic or caller-supplied events fire and falling back to a bounded
 * timer for non-event conditions (such as external filesystem or process gates).
 * Listeners are installed before the first evaluation so events arriving during
 * an asynchronous predicate check cannot be missed, and all subscriptions and
 * timers are released on every exit path.
 */
export async function waitForCondition(
  predicate: () => boolean | Promise<boolean>,
  message: string,
  options: WaitForOptions = {},
): Promise<void> {
  const timeoutMs = options.timeoutMs ?? 15000;
  const intervalMs = options.intervalMs ?? 50;
  const now = options.now ?? Date.now;
  const signal = options.signal;

  const sources: vscode.Event<unknown>[] = [];
  const api = options.vscode ?? tryRuntimeVscode();
  if (api?.languages?.onDidChangeDiagnostics)
    sources.push(api.languages.onDidChangeDiagnostics);
  if (options.events) sources.push(...options.events);

  let changed = false;
  let wake: (() => void) | undefined;
  const trigger = () => {
    changed = true;
    const current = wake;
    wake = undefined;
    current?.();
  };

  const subscriptions: vscode.Disposable[] = [];
  const onAbort = () => trigger();
  try {
    for (const event of sources) subscriptions.push(event(trigger));
    signal?.addEventListener("abort", onAbort, { once: true });

    const deadline = now() + timeoutMs;
    while (true) {
      changed = false;
      if (await predicate()) return;
      if (signal?.aborted) {
        const reason = signal.reason;
        throw reason instanceof Error
          ? reason
          : new Error(`${message} (aborted)`);
      }
      if (changed) continue;
      const remaining = deadline - now();
      if (remaining <= 0) break;
      await new Promise<void>((resolve) => {
        const timer = setTimeout(
          () => {
            wake = undefined;
            resolve();
          },
          Math.min(intervalMs, Math.max(1, remaining)),
        );
        wake = () => {
          clearTimeout(timer);
          resolve();
        };
      });
    }
    if (await predicate()) return;
  } finally {
    signal?.removeEventListener("abort", onAbort);
    wake = undefined;
    for (const subscription of subscriptions) subscription.dispose();
  }
  assert.fail(message);
}

function tryRuntimeVscode(): Pick<VscodeApi, "languages"> | undefined {
  try {
    return runtimeVscode();
  } catch {
    return undefined;
  }
}
