import assert from "node:assert/strict";
import { test } from "node:test";
import {
  ExternalRootRefresh,
  type WindowFocusState,
} from "../../src/external-refresh.ts";
import { withTestResources } from "../support/test-resources.ts";

function deferred<T = void>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return { promise, resolve, reject };
}

// A window whose focus changes only when the test sets it, with one listener
// slot the owner must release.
function testWindow(focused: boolean) {
  let listener: ((state: WindowFocusState) => unknown) | undefined;
  const state = { focused };
  return {
    window: {
      state,
      onDidChangeWindowState(next: (state: WindowFocusState) => unknown) {
        assert.equal(listener, undefined, "one owner listens");
        listener = next;
        return {
          dispose: () => {
            listener = undefined;
          },
        };
      },
    },
    focus(value: boolean) {
      state.focused = value;
      listener?.({ focused: value });
    },
    get listening() {
      return listener !== undefined;
    },
  };
}

// Records every sweep and holds each until the test releases it.
function sweeps() {
  const calls: {
    roots: string[] | "all";
    signal: AbortSignal;
    done: ReturnType<typeof deferred<void>>;
  }[] = [];
  const started: (() => void)[] = [];
  const admitted: Promise<void>[] = [];
  return {
    calls,
    admitted,
    sweep: (roots: ReadonlySet<string> | undefined, signal: AbortSignal) => {
      const done = deferred();
      calls.push({ roots: roots ? [...roots].sort() : "all", signal, done });
      started.shift()?.();
      return done.promise;
    },
    admit: (work: Promise<void>) => {
      admitted.push(work);
      work.catch(() => undefined);
    },
    /** Resolves when the next sweep starts. */
    next() {
      return new Promise<void>((resolve) => started.push(resolve));
    },
  };
}

/**
 * Owns one refresh. Its disposal, the release of every held sweep and the
 * join are registered at setup; a body failure and a cleanup failure are both
 * retained.
 */
async function owned(
  focused: boolean,
  body: (
    refresh: ExternalRootRefresh<string>,
    window: ReturnType<typeof testWindow>,
    recorded: ReturnType<typeof sweeps>,
  ) => Promise<void>,
) {
  await withTestResources({ cleanupTimeoutMs: 5000 }, async (resources) => {
    const window = testWindow(focused);
    const recorded = sweeps();
    const refresh = new ExternalRootRefresh<string>(
      window.window,
      recorded.sweep,
      recorded.admit,
    );
    resources.defer("external refresh", async () => {
      refresh.dispose();
      for (const call of recorded.calls) call.done.resolve();
      await refresh.join();
      assert.equal(window.listening, false, "dispose releases the listener");
    });
    await body(refresh, window, recorded);
  });
}

test(
  "only a focus gain sweeps every external root",
  { timeout: 30000 },
  async () => {
    await owned(false, async (_refresh, window, recorded) => {
      window.focus(false);
      assert.equal(recorded.calls.length, 0, "unfocused to unfocused");
      let started = recorded.next();
      window.focus(true);
      await started;
      assert.deepEqual(recorded.calls[0].roots, "all");
      recorded.calls[0].done.resolve();
      await recorded.admitted[0];
      window.focus(true);
      await Promise.resolve();
      assert.equal(recorded.calls.length, 1, "focused to focused");
      window.focus(false);
      assert.equal(recorded.calls.length, 1, "losing focus");
      started = recorded.next();
      window.focus(true);
      await started;
      assert.equal(recorded.calls.length, 2, "regaining focus");
    });
  },
);

test(
  "a window that starts focused sweeps only after losing and regaining focus",
  { timeout: 30000 },
  async () => {
    await owned(true, async (_refresh, window, recorded) => {
      window.focus(true);
      await Promise.resolve();
      assert.equal(recorded.calls.length, 0);
      window.focus(false);
      const started = recorded.next();
      window.focus(true);
      await started;
      assert.equal(recorded.calls.length, 1);
    });
  },
);

test(
  "a save sweeps only its own external root",
  { timeout: 30000 },
  async () => {
    await owned(true, async (refresh, _window, recorded) => {
      const started = recorded.next();
      refresh.saved("file:///work/a");
      await started;
      assert.deepEqual(recorded.calls[0].roots, ["file:///work/a"]);
    });
  },
);

test(
  "requests during a sweep merge into one follow-up and never overlap",
  { timeout: 30000 },
  async () => {
    await owned(false, async (refresh, window, recorded) => {
      const first = recorded.next();
      refresh.saved("file:///work/a");
      await first;
      // A focus storm and saves while the first sweep runs.
      for (let i = 0; i < 20; i++) {
        window.focus(true);
        window.focus(false);
        refresh.saved("file:///work/b");
      }
      await Promise.resolve();
      assert.equal(recorded.calls.length, 1, "no overlapping sweep");
      const second = recorded.next();
      recorded.calls[0].done.resolve();
      await second;
      assert.equal(recorded.calls.length, 2);
      assert.deepEqual(
        recorded.calls[1].roots,
        "all",
        "focus covers all roots",
      );
      recorded.calls[1].done.resolve();
      await refresh.join();
      assert.equal(recorded.calls.length, 2, "one follow-up only");
    });
  },
);

test(
  "saves during a sweep merge their roots into one follow-up",
  { timeout: 30000 },
  async () => {
    await owned(true, async (refresh, _window, recorded) => {
      const first = recorded.next();
      refresh.saved("file:///work/a");
      await first;
      refresh.saved("file:///work/b");
      refresh.saved("file:///work/c");
      refresh.saved("file:///work/b");
      const second = recorded.next();
      recorded.calls[0].done.resolve();
      await second;
      assert.deepEqual(recorded.calls[1].roots, [
        "file:///work/b",
        "file:///work/c",
      ]);
    });
  },
);

test(
  "join waits for a follow-up admitted while it waits",
  { timeout: 30000 },
  async () => {
    await owned(true, async (refresh, _window, recorded) => {
      const first = recorded.next();
      refresh.saved("file:///work/a");
      await first;
      refresh.saved("file:///work/b");
      let joined = false;
      const joining = refresh.join().then(() => {
        joined = true;
      });
      const second = recorded.next();
      recorded.calls[0].done.resolve();
      await second;
      await new Promise<void>((resolve) => setImmediate(resolve));
      assert.equal(joined, false, "the follow-up is still running");
      recorded.calls[1].done.resolve();
      await joining;
    });
  },
);

test(
  "a failed sweep reaches its owner and does not block the next one",
  { timeout: 30000 },
  async () => {
    await owned(true, async (refresh, _window, recorded) => {
      const original = new Error("sweep failed");
      const first = recorded.next();
      refresh.saved("file:///work/a");
      await first;
      assert.equal(recorded.admitted.length, 1, "the owner holds the sweep");
      refresh.saved("file:///work/a");
      const second = recorded.next();
      recorded.calls[0].done.reject(original);
      await assert.rejects(recorded.admitted[0], (error) => error === original);
      await second;
      assert.equal(recorded.calls.length, 2);
    });
  },
);

test(
  "dispose cancels the running sweep, drops the follow-up and joins",
  { timeout: 30000 },
  async () => {
    await owned(false, async (refresh, window, recorded) => {
      const first = recorded.next();
      refresh.saved("file:///work/a");
      await first;
      refresh.saved("file:///work/b");
      refresh.dispose();
      assert.equal(
        recorded.calls[0].signal.aborted,
        true,
        "running sweep aborts",
      );
      assert.equal(window.listening, false);
      window.focus(true);
      refresh.saved("file:///work/c");
      let joined = false;
      const joining = refresh.join().then(() => {
        joined = true;
      });
      await Promise.resolve();
      assert.equal(joined, false, "join waits for the admitted sweep");
      recorded.calls[0].done.resolve();
      await joining;
      assert.equal(recorded.calls.length, 1, "no sweep after dispose");
      await recorded.admitted[0];
    });
  },
);
