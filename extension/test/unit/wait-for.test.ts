import assert from "node:assert/strict";
import { test } from "node:test";
import type * as vscode from "vscode";
import { waitForCondition } from "../support/wait-for.ts";
import { MockDisposable, MockEmitter } from "../support/vscode-double.ts";

test("waitForCondition wakes immediately on diagnostic events without waiting for fallback interval", async () => {
  const diagnosticsChanged = new MockEmitter<vscode.DiagnosticChangeEvent>();
  let subscriptions = 0;
  let disposed = 0;
  const api = {
    languages: {
      onDidChangeDiagnostics: (
        listener: (e: vscode.DiagnosticChangeEvent) => unknown,
      ) => {
        subscriptions++;
        const sub = diagnosticsChanged.event(listener);
        return new MockDisposable(() => {
          disposed++;
          sub.dispose();
        });
      },
    },
  } as unknown as Pick<
    import("../../src/vscode-runtime.ts").VscodeApi,
    "languages"
  >;

  let ready = false;
  const started = Date.now();
  const pending = waitForCondition(() => ready, "diagnostic event wait", {
    vscode: api,
    timeoutMs: 5000,
    intervalMs: 4000,
  });

  // Yield once so waitForCondition enters its event wait.
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(subscriptions, 1);
  assert.equal(disposed, 0);

  ready = true;
  diagnosticsChanged.fire({ uris: [] });
  await pending;

  assert.ok(
    Date.now() - started < 1000,
    "diagnostic event should wake well before the 4s fallback interval",
  );
  assert.equal(disposed, 1, "listener must be disposed on settle");
  diagnosticsChanged.dispose();
});

test("waitForCondition re-evaluates immediately when an event arrives during an async predicate", async () => {
  const custom = new MockEmitter<void>();
  let calls = 0;
  let ready = false;
  const started = Date.now();

  await waitForCondition(
    async () => {
      calls++;
      if (calls === 1) {
        await Promise.resolve();
        ready = true;
        custom.fire(undefined);
        return false;
      }
      return ready;
    },
    "async re-evaluation",
    {
      vscode: { languages: {} } as unknown as Pick<
        import("../../src/vscode-runtime.ts").VscodeApi,
        "languages"
      >,
      events: [custom.event],
      timeoutMs: 5000,
      intervalMs: 4000,
    },
  );

  assert.equal(calls, 2);
  assert.ok(Date.now() - started < 1000);
  custom.dispose();
});

test("waitForCondition falls back to interval polling for non-event conditions", async () => {
  let checks = 0;
  await waitForCondition(() => ++checks >= 3, "fallback tick", {
    vscode: { languages: {} } as unknown as Pick<
      import("../../src/vscode-runtime.ts").VscodeApi,
      "languages"
    >,
    timeoutMs: 2000,
    intervalMs: 5,
  });
  assert.equal(checks, 3);
});

test("waitForCondition disposes listeners on timeout, predicate failure, and abort", async () => {
  let active = 0;
  const emitter = new MockEmitter<void>();
  const event: vscode.Event<unknown> = (listener) => {
    active++;
    const sub = emitter.event(listener);
    return new MockDisposable(() => {
      active--;
      sub.dispose();
    });
  };
  const noDiag = { languages: {} } as unknown as Pick<
    import("../../src/vscode-runtime.ts").VscodeApi,
    "languages"
  >;

  await assert.rejects(
    waitForCondition(() => false, "expected timeout message", {
      vscode: noDiag,
      events: [event],
      timeoutMs: 15,
      intervalMs: 5,
    }),
    /expected timeout message/,
  );
  assert.equal(active, 0, "listener disposed on timeout");

  const boom = new Error("predicate exploded");
  await assert.rejects(
    waitForCondition(
      () => {
        throw boom;
      },
      "should preserve predicate error",
      {
        vscode: noDiag,
        events: [event],
        timeoutMs: 1000,
        intervalMs: 50,
      },
    ),
    (error) => error === boom,
  );
  assert.equal(active, 0, "listener disposed on predicate throw");

  const controller = new AbortController();
  const abortError = new Error("caller aborted");
  const aborted = waitForCondition(() => false, "abort wait", {
    vscode: noDiag,
    events: [event],
    timeoutMs: 5000,
    intervalMs: 4000,
    signal: controller.signal,
  });
  await new Promise<void>((resolve) => setImmediate(resolve));
  assert.equal(active, 1);
  controller.abort(abortError);
  await assert.rejects(aborted, (error) => error === abortError);
  assert.equal(active, 0, "listener disposed on abort");
  emitter.dispose();
});
