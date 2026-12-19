import assert from "node:assert/strict";
import { mkdtemp, realpath, rm, writeFile, lstat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, type TestContext } from "node:test";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import { runProcess } from "../../src/process.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

function latch() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

type ProcessingBoundary = "identity" | "rules" | "render" | "observe";

async function fixture(t: TestContext, boundary?: ProcessingBoundary) {
  const dir = await mkdtemp(join(tmpdir(), "saltbox-live-preemption-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const root = await realpath(dir);
  await writeFile(join(root, ".saltbox-lint"), "");
  const text = "value: 😀é\r\n";
  const aPath = join(root, "a.yml");
  const bPath = join(root, "b.yml");
  await writeFile(aPath, text);
  await writeFile(bPath, text);

  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const makeDoc = (filePath: string) => {
    const state = { version: 1, isDirty: true, isClosed: false };
    return {
      uri: mockUri(filePath),
      languageId: "yaml",
      get version() {
        return state.version;
      },
      set version(v: number) {
        state.version = v;
      },
      get isDirty() {
        return state.isDirty;
      },
      set isDirty(v: boolean) {
        state.isDirty = v;
      },
      get isClosed() {
        return state.isClosed;
      },
      set isClosed(v: boolean) {
        state.isClosed = v;
      },
      getText: () => text,
    } as unknown as vscode.TextDocument;
  };
  const a = makeDoc(aPath);
  const b = makeDoc(bPath);

  const entered = latch();
  const aborted = latch();
  const release = latch();
  const processing = latch();
  const seen: string[] = [];
  const published: string[] = [];
  const publishWaiters: (() => void)[] = [];
  const scans: string[] = [];
  const errors: string[] = [];
  let launches = 0;
  let completed = 0;
  let cancelled = false;
  let pausedOnce = false;
  let admitHook: (() => Promise<void>) | undefined;
  let rulesCallCount = 0;

  async function pause(at: ProcessingBoundary) {
    if (boundary !== at || completed !== 1 || pausedOnce) return;
    pausedOnce = true;
    assert.equal(
      completed,
      1,
      "the subprocess has closed before processing pauses",
    );
    processing.resolve();
    await release.promise;
  }

  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [a, b],
    settings: { checkOnType: true },
    onSetDiagnostics: (uri) => {
      published.push(uri.toString());
      for (const wake of publishWaiters.splice(0)) wake();
    },
  });

  // Deterministic owned timers for LiveChecks typing debounce.
  const liveTimersMap = new Map<number, () => void>();
  let nextLiveId = 0;
  const liveTimers = {
    setTimeout(cb: () => void) {
      const id = ++nextLiveId;
      liveTimersMap.set(id, cb);
      return id;
    },
    clearTimeout(id: unknown) {
      liveTimersMap.delete(id as number);
    },
    tick() {
      const cbs = [...liveTimersMap.values()];
      liveTimersMap.clear();
      for (const cb of cbs) cb();
    },
    size: () => liveTimersMap.size,
  };

  // Capture background refresh timers (e.g. from checkSaved or refresh).
  const refreshTimers: (() => void)[] = [];
  let onCheckComplete: (() => void) | undefined;
  let checkCompletions = 0;
  const checkReport = (rel: string, inputText: string) =>
    JSON.stringify({
      schema_version: 2,
      diagnostics: [],
      fixes: [],
      analysis: {
        schema_version: 1,
        root,
        generation: hash("generation"),
        complete: true,
        sources: [
          {
            path: rel,
            source_sha256: hash(inputText),
            identity: [],
            discovery: [],
            files: [{ path: rel, state: "read", sha256: hash(inputText) }],
            directories: [],
          },
        ],
      },
    });

  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    liveTimers,
    schedule: (cb) => {
      refreshTimers.push(cb);
      return () => {
        const index = refreshTimers.indexOf(cb);
        if (index >= 0) refreshTimers.splice(index, 1);
      };
    },
    createOutputChannel: () => ({
      name: "Saltbox Lint",
      append() {},
      appendLine(line: string) {
        errors.push(line);
      },
      replace() {},
      clear() {},
      show() {},
      hide() {},
      dispose() {},
    }),
    files: {
      realpath: async (filename: string) => {
        if (admitHook && filename === aPath) await admitHook();
        if (filename === aPath && completed === 1) await pause("identity");
        return realpath(filename);
      },
      lstat: (async (filename: string, options: { bigint: true }) => {
        if (filename === aPath && completed === 1) await pause("observe");
        return lstat(filename, options);
      }) as typeof lstat,
    },
    renderDiagnostics: async () => {
      await pause("render");
      return [];
    },
    runProcess: async (request, signal) => {
      if (request.args[0] === "--version") {
        rulesCallCount++;
        if (rulesCallCount === 1) await pause("rules");
        return "0.0.0-test";
      }
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      if (!request.args.includes("--stdin-filename")) {
        const last = request.args.at(-1)!;
        if (last === ".") {
          seen.push("workspace");
          scans.push("workspace");
          return checkReport("a.yml", text);
        }
        return checkReport(last, "u: 1\n");
      }
      const filename =
        request.args[request.args.indexOf("--stdin-filename") + 1];
      const rel = filename === aPath ? "a.yml" : "b.yml";
      seen.push(rel);
      if (++launches === 1 && !boundary) {
        entered.resolve();
        signal?.addEventListener(
          "abort",
          () => {
            cancelled = true;
            aborted.resolve();
          },
          { once: true },
        );
        await release.promise;
        seen.push("joined");
      }
      const report = checkReport(rel, String(request.input ?? text));
      if (!boundary) {
        checkCompletions++;
        onCheckComplete?.();
        return report;
      }
      // Run the process adapter through a real child close. Result
      // processing, rather than a native operation, owns the later latch.
      const wire = await runProcess(
        {
          executable: process.execPath,
          cwd: process.cwd(),
          args: ["-e", "process.stdout.write(process.argv[1])", report],
        },
        signal,
      );
      completed++;
      return wire;
    },
  });
  await editor.ready();
  const initialCoverage = refreshTimers.splice(0);

  t.after(async () => {
    release.resolve();
    editor.dispose();
    await editor.join().catch(() => undefined);
    host.dispose();
    assert.deepEqual(errors, []);
  });

  const settle = async (turns = 12) => {
    for (let i = 0; i < turns; i++)
      await new Promise<void>((resolve) => setImmediate(resolve));
  };
  const waitForPublished = async (uri: string) => {
    const deadline = Date.now() + 5000;
    while (!published.includes(uri) && Date.now() < deadline) {
      await new Promise<void>((resolve) => {
        const timer = setTimeout(resolve, 25);
        publishWaiters.push(() => {
          clearTimeout(timer);
          resolve();
        });
      });
    }
  };
  const waitForCompletions = async (target: number) => {
    while (checkCompletions < target) {
      await new Promise<void>((resolve) => {
        onCheckComplete = () => {
          onCheckComplete = undefined;
          resolve();
        };
      });
    }
    await settle();
  };

  return {
    root,
    editor,
    folder,
    host,
    a,
    b,
    entered,
    aborted,
    release,
    seen,
    published,
    errors,
    scans,
    processing,
    liveTimers,
    refreshTimers,
    initialCoverage,
    settle,
    waitForPublished,
    waitForCompletions,
    setAdmitHook: (fn: (() => Promise<void>) | undefined) => {
      admitHook = fn;
    },
    completed: () => completed,
    cancelled: () => cancelled,
    disable: () => {
      host.settings.set("checkOnType", false);
      host.fireConfiguration("saltboxLint.checkOnType");
    },
    unmark: async () => {
      await rm(join(root, ".saltbox-lint"), { force: true });
      editor.configureRoots();
      await editor.ready();
    },
  };
}

test(
  "explicit workspace check aborts and joins typing before completing, then resumes its eligible buffer",
  { timeout: 10000 },
  async (t) => {
    const f = await fixture(t);
    f.editor.change(f.a);
    f.liveTimers.tick();
    await f.entered.promise;
    const command = f.editor.checkWorkspace();
    await f.aborted.promise;
    assert.deepEqual(f.seen, ["a.yml"], "workspace waits for typing join");
    f.release.resolve();
    await command;
    assert.equal(f.scans.length, 1, "workspace diagnostics are accepted");
    await f.settle();
    assert.deepEqual(f.seen, ["a.yml", "joined", "workspace"]);
    f.liveTimers.tick();
    await f.waitForCompletions(2);
    await f.waitForPublished(f.a.uri.toString());
    assert.deepEqual(f.seen, ["a.yml", "joined", "workspace", "a.yml"]);
    assert.ok(f.published.includes(f.a.uri.toString()));
  },
);

test(
  "background workspace coverage stays priority zero and does not abort active typing",
  { timeout: 10000 },
  async (t) => {
    const f = await fixture(t);
    // Drain the startup refreshFolders timer so pendingRefresh is cleared, then
    // reset recorded calls before starting the typing + priority-0 coverage test.
    f.host.setTrusted(false);
    for (const cb of f.initialCoverage) cb();
    await f.settle(20);
    f.host.setTrusted(true);
    f.seen.length = 0;
    f.scans.length = 0;

    f.editor.change(f.a);
    f.liveTimers.tick();
    await f.entered.promise;
    // Queue a priority-0 background coverage scan via a discovery file event
    // (calls queueCoverage -> checkSaved(folder, false), never refreshFolders).
    const gitignore = join(f.root, ".gitignore");
    await writeFile(gitignore, "ignored\n");
    f.editor.removeFile(mockUri(gitignore));
    await f.editor.settleContext();
    const coverageTimers = f.refreshTimers.splice(0);
    assert.equal(coverageTimers.length, 1, "one coverage scan timer scheduled");
    coverageTimers[0]();
    await f.settle();
    assert.equal(
      f.cancelled(),
      false,
      "background priority-0 workspace coverage does not preempt active typing",
    );
    assert.deepEqual(f.seen, ["a.yml"]);
    f.release.resolve();
    await f.waitForCompletions(1);
    // After typing completes, the queued background workspace scan runs.
    const deadline = Date.now() + 5000;
    while (!f.seen.includes("workspace") && Date.now() < deadline)
      await f.settle(4);
    assert.deepEqual(f.seen, ["a.yml", "joined", "workspace"]);
  },
);

for (const control of [
  "current typing",
  "disabled",
  "aborted",
  "disabled and aborted",
  "manual",
  "open",
  "saved",
] as const) {
  test(
    `admission EACCES after asynchronous wait handles ${control}`,
    { timeout: 10000 },
    async (t) => {
      const f = await fixture(t);
      const admitting = latch();
      const reject = latch();
      const error = Object.assign(new Error("admission denied"), {
        code: "EACCES",
      });
      f.setAdmitHook(async () => {
        admitting.resolve();
        await reject.promise;
        throw error;
      });
      const typing = !["manual", "open", "saved"].includes(control);
      const abort = new AbortController();
      if (!typing) f.disable();
      if (control === "saved") (f.a as { isDirty: boolean }).isDirty = false;
      const check = f.editor.check(
        f.a,
        control === "manual",
        f.a.version,
        typing,
        abort.signal,
      );
      await admitting.promise;
      assert.notEqual(f.editor.status(f.a).state, "failed");
      if (control === "disabled" || control === "disabled and aborted")
        f.disable();
      if (control === "aborted" || control === "disabled and aborted")
        abort.abort();
      reject.resolve();
      await check;
      const publish = !["disabled", "aborted", "disabled and aborted"].includes(
        control,
      );
      assert.equal(f.editor.status(f.a).state === "failed", publish);
      assert.equal(
        f.errors.some((line) => line.includes("admission denied")),
        publish,
      );
      assert.deepEqual(f.seen, [], "admission failure never launches a check");
      f.errors.length = 0;
    },
  );
}

for (const priority of ["manual", "save"] as const) {
  test(
    `${priority} on B joins interrupted typing A and checks its unchanged paused buffer later`,
    { timeout: 10000 },
    async (t) => {
      const f = await fixture(t);
      f.editor.change(f.a);
      f.liveTimers.tick();
      await f.entered.promise;
      const command =
        priority === "manual"
          ? f.editor.check(f.b, true)
          : (f.editor.saved(f.b), f.editor.check(f.b));
      await f.aborted.promise;
      assert.deepEqual(f.seen, ["a.yml"], "successor waits for global join");
      f.release.resolve();
      await command;
      await f.settle();
      assert.deepEqual(f.seen, ["a.yml", "joined", "b.yml"]);
      f.liveTimers.tick();
      await f.waitForCompletions(3);
      await f.waitForPublished(f.a.uri.toString());
      assert.deepEqual(f.seen, ["a.yml", "joined", "b.yml", "a.yml"]);
      assert.ok(f.published.includes(f.b.uri.toString()));
      assert.ok(f.published.includes(f.a.uri.toString()));
      assert.equal(f.a.version, 1);
      assert.equal(f.a.isDirty, true);
    },
  );
}

for (const control of [
  "close",
  "setting",
  "root",
  "reconfigure",
  "dispose",
] as const) {
  test(
    `preempted typing cannot resume after ${control}`,
    { timeout: 10000 },
    async (t) => {
      const f = await fixture(t);
      f.editor.change(f.a);
      f.liveTimers.tick();
      await f.entered.promise;
      const command = f.editor.check(f.b, true);
      await f.aborted.promise;
      if (control === "close") {
        (f.a as { isClosed: boolean }).isClosed = true;
        f.editor.close(f.a);
      }
      if (control === "setting") f.disable();
      if (control === "root") await f.unmark();
      if (control === "reconfigure") f.editor.configureRoots();
      if (control === "dispose") f.editor.dispose();
      f.release.resolve();
      await command;
      await f.settle();
      f.liveTimers.tick();
      await f.settle();
      assert.equal(f.seen.filter((value) => value === "a.yml").length, 1);
      assert.ok(!f.published.includes(f.a.uri.toString()));
    },
  );
}

test(
  "manual supersession on A publishes once without another typing request",
  { timeout: 10000 },
  async (t) => {
    const f = await fixture(t);
    f.editor.change(f.a);
    f.liveTimers.tick();
    await f.entered.promise;
    const command = f.editor.check(f.a, true);
    await f.aborted.promise;
    f.release.resolve();
    await command;
    await f.settle();
    f.liveTimers.tick();
    await f.settle();
    assert.deepEqual(f.seen, ["a.yml", "joined", "a.yml"]);
    assert.ok(f.published.includes(f.a.uri.toString()));
  },
);

test(
  "new typing while preemption joins replaces the interrupted snapshot",
  { timeout: 10000 },
  async (t) => {
    const f = await fixture(t);
    f.editor.change(f.a);
    f.liveTimers.tick();
    await f.entered.promise;
    const command = f.editor.check(f.b, true);
    await f.aborted.promise;
    (f.a as { version: number }).version++;
    f.editor.change(f.a);
    f.liveTimers.tick();
    assert.deepEqual(f.seen, ["a.yml"]);
    f.release.resolve();
    await command;
    await f.waitForCompletions(3);
    await f.waitForPublished(f.a.uri.toString());
    assert.deepEqual(f.seen, ["a.yml", "joined", "b.yml", "a.yml"]);
    assert.ok(f.published.includes(f.b.uri.toString()));
    assert.ok(f.published.includes(f.a.uri.toString()));
    f.liveTimers.tick();
    await f.settle();
    assert.equal(f.seen.length, 4);
  },
);

test(
  "unclassified cancellation via change cannot create a duplicate typing retry",
  { timeout: 10000 },
  async (t) => {
    const f = await fixture(t);
    f.editor.change(f.a);
    f.liveTimers.tick();
    await f.entered.promise;
    // Disabling checkOnType cancels live typing without typingPreempted reason.
    f.disable();
    await f.aborted.promise;
    f.release.resolve();
    await f.settle();
    f.liveTimers.tick();
    await f.settle();
    assert.deepEqual(f.seen, ["a.yml", "joined"]);
    assert.deepEqual(f.published, []);
  },
);

for (const boundary of ["identity", "rules", "render", "observe"] as const) {
  for (const control of [
    "enabled",
    "setting",
    "close",
    "supersede",
    "newer buffer",
    "root",
    "reconfigure",
    "dispose",
  ] as const) {
    test(
      `completed typing result at ${boundary} handles ${control} after subprocess close`,
      { timeout: 10000 },
      async (t) => {
        const f = await fixture(t, boundary);
        f.editor.change(f.a);
        f.liveTimers.tick();
        await f.processing.promise;
        assert.equal(f.completed(), 1);
        assert.equal(f.published.length, 0);
        if (control === "setting") f.disable();
        if (control === "close") {
          (f.a as { isClosed: boolean }).isClosed = true;
          f.editor.close(f.a);
        }
        if (control === "supersede") f.editor.change(f.a);
        if (control === "newer buffer") {
          (f.a as { version: number }).version++;
          f.editor.change(f.a);
        }
        if (control === "root") await f.unmark();
        if (control === "reconfigure") f.editor.configureRoots();
        if (control === "dispose") f.editor.dispose();
        // Ignore invalidation publications emitted by the control itself.
        f.published.length = 0;
        f.release.resolve();
        const accepted = control === "enabled";
        if (accepted) await f.waitForPublished(f.a.uri.toString());
        else await f.settle(20);
        assert.equal(
          f.completed(),
          1,
          "cancelled results do not launch retries",
        );
        assert.equal(f.published.includes(f.a.uri.toString()), accepted);
        if (control === "supersede" || control === "newer buffer") {
          f.liveTimers.tick();
          const deadline = Date.now() + 5000;
          while (
            (f.completed() < 2 || !f.published.includes(f.a.uri.toString())) &&
            Date.now() < deadline
          )
            await f.settle(6);
          assert.equal(f.completed(), 2);
          assert.ok(f.published.includes(f.a.uri.toString()));
        } else {
          f.liveTimers.tick();
          await f.settle(10);
          assert.equal(f.completed(), 1);
        }
      },
    );
  }
}
