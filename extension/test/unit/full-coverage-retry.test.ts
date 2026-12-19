import assert from "node:assert/strict";
import { test } from "node:test";
import {
  mkdir,
  mkdtemp,
  readFile,
  realpath,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import { dirname, join } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash, type AnalysisRecord } from "../../src/protocol.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

async function fixture() {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-full-coverage-")),
  );
  const replacementRoot = join(root, "replacement");
  await mkdir(replacementRoot, { recursive: true });
  await writeFile(join(root, ".saltbox-lint"), "");
  await writeFile(join(replacementRoot, ".saltbox-lint"), "");
  const primary = "roles/example/tasks/main.yml";
  const newerPrimary = "roles/example/defaults/main.yml";
  const template = "roles/example/templates/router.conf";
  for (const filename of [primary, newerPrimary, template]) {
    await mkdir(dirname(join(root, filename)), { recursive: true });
    await writeFile(
      join(root, filename),
      filename === template ? "original context\n" : "[]\n",
    );
  }
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const published: string[] = [];
  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [],
    onSetDiagnostics: (uri) => {
      published.push(uri.toString());
    },
  });
  const timers = new Map<number, { delay: number; callback: () => void }>();
  let timerID = 0;
  let report: AnalysisRecord | undefined;
  let onReport: (() => void | Promise<void>) | undefined;
  const requests: { args: readonly string[] }[] = [];
  const editor = new EditorIntegration("supplied-wire-no-process", {
    vscode: host.api,
    schedule: (callback, milliseconds) => {
      const id = ++timerID;
      timers.set(id, { delay: milliseconds, callback });
      return () => {
        timers.delete(id);
      };
    },
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      requests.push({ args: request.args });
      await onReport?.();
      assert.ok(report, "test must supply a wire report");
      return JSON.stringify({
        schema_version: 2,
        diagnostics: [],
        fixes: [],
        analysis: report,
      });
    },
  });
  await editor.ready();
  // Drain the initial root-ready refresh timer with no workspace folders so
  // EditorIntegration clears its own pendingRefresh and refreshTimer slots
  // without launching any background scan or populating dependencies/diagnostics.
  host.setFolders([]);
  const startup = [...timers.values()];
  timers.clear();
  for (const entry of startup) entry.callback();
  await editor.join();
  host.setFolders([folder]);
  host.diagnostics.clear();
  published.length = 0;
  requests.length = 0;
  timers.clear();

  async function analysis(source: string): Promise<AnalysisRecord> {
    const files = await Promise.all(
      [source, template].map(async (filename) => ({
        path: filename,
        state: "read" as const,
        sha256: hash(await readFile(join(root, filename))),
      })),
    );
    return {
      schema_version: 1,
      root,
      generation: hash("generation"),
      complete: true,
      sources: [
        {
          path: source,
          source_sha256: files[0].sha256,
          files,
          identity: [],
          discovery: [],
          directories: [],
        },
      ],
    };
  }
  const waitForNextRequest = async (expectedCount: number) => {
    const deadline = Date.now() + 5000;
    while (requests.length < expectedCount && Date.now() < deadline)
      await new Promise<void>((resolve) => setImmediate(resolve));
    // Give the completed checkSaved a few microtasks to finish storing/publishing.
    for (let i = 0; i < 10; i++)
      await new Promise<void>((resolve) => setImmediate(resolve));
  };
  return {
    root,
    primary,
    newerPrimary,
    template,
    folder,
    host,
    published,
    timers,
    editor,
    analysis,
    requests,
    setReport(value: AnalysisRecord, callback?: () => void | Promise<void>) {
      report = value;
      onReport = callback;
    },
    async flush(expectedRequests?: number) {
      const entries = [...timers.values()];
      timers.clear();
      for (const entry of entries) entry.callback();
      if (expectedRequests !== undefined)
        await waitForNextRequest(expectedRequests);
      else {
        for (let i = 0; i < 10; i++)
          await new Promise<void>((resolve) => setImmediate(resolve));
      }
    },
    async close() {
      timers.clear();
      editor.dispose();
      await editor.join().catch(() => undefined);
      host.dispose();
      await rm(root, { recursive: true, force: true });
    },
  };
}

for (const rejection of [
  "changed fingerprint echo",
  "dependency event",
] as const) {
  test(`rejected full scan retains one coverage retry after ${rejection}`, async () => {
    const f = await fixture();
    try {
      const old = await f.analysis(f.primary);
      if (rejection === "changed fingerprint echo") {
        await writeFile(join(f.root, f.template), "changed context\n");
        const newer = await f.analysis(f.newerPrimary);
        // Accept a newer saved check so the real dependency graph already
        // holds the changed template fingerprint.
        f.setReport(newer);
        f.editor.refresh([mockUri(join(f.root, f.newerPrimary))]);
        await f.editor.settleContext();
        await f.flush(1);
        const readyDeadline = Date.now() + 5000;
        while (
          !f.host.diagnostics.has(
            mockUri(join(f.root, f.newerPrimary)).toString(),
          ) &&
          Date.now() < readyDeadline
        )
          await new Promise<void>((resolve) => setImmediate(resolve));
        f.published.length = 0;
        f.requests.length = 0;
        f.timers.clear();
        f.setReport(old);
      } else {
        // A dependency event on a non-primary context file arriving during each
        // full scan invalidates its dependency token without queuing a file check.
        const contextFile = "roles/example/files/context.txt";
        await mkdir(dirname(join(f.root, contextFile)), { recursive: true });
        await writeFile(join(f.root, contextFile), "initial\n");
        old.sources[0].files.push({
          path: contextFile,
          state: "read",
          sha256: hash("initial\n"),
        });
        let count = 0;
        f.setReport(old, async () => {
          await writeFile(
            join(f.root, contextFile),
            `changed context ${++count}\n`,
          );
          f.editor.removeFile(mockUri(join(f.root, contextFile)));
          await f.editor.settleContext();
        });
      }
      await f.editor.checkWorkspace();
      assert.equal(
        f.host.diagnostics.has(mockUri(join(f.root, f.primary)).toString()),
        false,
        "rejected full scan must not publish stale diagnostics",
      );
      assert.equal(
        f.published.includes(mockUri(join(f.root, f.primary)).toString()),
        false,
      );
      assert.ok(
        f.timers.size >= 1,
        "a rejected full scan retains a coverage retry timer",
      );
      const timersAfterFirst = f.timers.size;
      await f.editor.checkWorkspace();
      assert.equal(
        f.timers.size,
        timersAfterFirst,
        "multiple rejections coalesce on the existing coverage timer",
      );
      f.setReport(await f.analysis(f.primary));
      const pendingTimers = [...f.timers.values()];
      f.timers.clear();
      // Execute the coalesced coverage timer(s).
      for (const entry of pendingTimers) entry.callback();
      const deadline = Date.now() + 5000;
      while (
        !f.host.diagnostics.has(mockUri(join(f.root, f.primary)).toString()) &&
        Date.now() < deadline
      )
        await new Promise<void>((resolve) => setImmediate(resolve));
      const fullScans = f.requests.filter((r) => r.args.includes("."));
      assert.equal(
        fullScans.length,
        3,
        "the queue launches exactly one replacement full scan",
      );
      assert.equal(f.timers.size, 0, "accepted coverage does not retry again");
      assert.equal(
        f.host.diagnostics.has(mockUri(join(f.root, f.primary)).toString()),
        true,
      );
    } finally {
      await f.close();
    }
  });
}

for (const scenario of [
  "disposed",
  "root revision",
  "scan revision",
  "admission revision",
  "removed folder",
  "untrusted",
  "unavailable root",
  "replaced root",
] as const) {
  test(`rejected full scan does not queue coverage for ${scenario}`, async () => {
    const f = await fixture();
    try {
      const old = await f.analysis(f.primary);
      f.setReport(old, async () => {
        // Always invalidate dependency observation first so checkSaved rejects
        // and enters its retry guard for every scenario.
        await writeFile(join(f.root, f.template), "changed during scan\n");
        f.editor.removeFile(mockUri(join(f.root, f.template)));
        await f.editor.settleContext();
        f.timers.clear();
        if (scenario === "disposed") f.editor.dispose();
        if (scenario === "root revision") {
          f.editor.refresh([f.folder.uri]);
          f.timers.clear();
        }
        if (scenario === "scan revision") {
          f.editor.refresh();
          f.timers.clear();
        }
        if (scenario === "admission revision") {
          await writeFile(join(f.root, ".gitignore"), "ignored\n");
          f.editor.removeFile(mockUri(join(f.root, ".gitignore")));
          await f.editor.settleContext();
          f.timers.clear();
        }
        if (scenario === "removed folder") f.host.setFolders([]);
        if (scenario === "untrusted") f.host.setTrusted(false);
        if (scenario === "unavailable root") {
          await rm(join(f.root, ".saltbox-lint"), { force: true });
          f.editor.configureRoots();
          await f.editor.ready();
          f.timers.clear();
        }
        if (scenario === "replaced root") {
          f.host.settings.set("root", "replacement");
          f.editor.configureRoots();
          await f.editor.ready();
          f.timers.clear();
        }
      });
      await f.editor.checkWorkspace();
      assert.equal(f.timers.size, 0);
      assert.equal(
        f.host.diagnostics.has(mockUri(join(f.root, f.primary)).toString()),
        false,
      );
      assert.deepEqual(f.published, []);
    } finally {
      await f.close();
    }
  });
}

test("rejected selected batch retries its selection without full coverage", async () => {
  const f = await fixture();
  try {
    // Establish complete scan coverage first so file events take the selected
    // batch path (75ms timer) rather than a full coverage scan (100ms timer).
    const old = await f.analysis(f.primary);
    await writeFile(join(f.root, f.template), "changed context\n");
    const newer = await f.analysis(f.newerPrimary);
    f.setReport(newer);
    await f.editor.checkWorkspace();
    f.published.length = 0;
    f.requests.length = 0;
    f.timers.clear();

    // Queue a selected file refresh returning the stale `old` report.
    f.setReport(old);
    const filename = join(f.root, f.primary);
    f.editor.refresh([mockUri(filename)]);
    await f.editor.settleContext();
    assert.equal(f.timers.size, 1);
    await f.flush(1);
    const retryDeadline = Date.now() + 5000;
    while (f.timers.size < 1 && Date.now() < retryDeadline)
      await new Promise<void>((resolve) => setImmediate(resolve));
    // The rejected selected batch queues ONLY a selected-file retry, not full coverage.
    assert.equal(f.timers.size, 1);
    f.setReport(await f.analysis(f.primary));
    await f.flush(2);
    assert.equal(f.requests.length, 2);
    assert.ok(
      f.requests[1].args.includes(f.primary) &&
        !f.requests[1].args.includes("."),
      "retry re-checks only the selected primary file without full coverage",
    );
  } finally {
    await f.close();
  }
});

// Directory scans select templates, including symlinked template spellings
// reported under their lexical paths. Diagnostics are keyed by canonical
// identity, so those aliases are skipped while their targets stay published.
test("full scan publishes templates and skips symlinked template aliases", async () => {
  const f = await fixture();
  try {
    const templateAlias = "roles/example/templates/alias.conf";
    const yamlAlias = "roles/example/tasks/alias.yml";
    await symlink(join(f.root, f.primary), join(f.root, templateAlias), "file");
    const scan = async (aliases: string[]): Promise<AnalysisRecord> => {
      const record = await f.analysis(f.primary);
      for (const rel of [f.template, ...aliases]) {
        const sha256 = hash(await readFile(join(f.root, rel)));
        record.sources.push({
          path: rel,
          source_sha256: sha256,
          files: [{ path: rel, state: "read", sha256 }],
          identity: [],
          discovery: [],
          directories: [],
        });
      }
      record.sources.sort((a, b) =>
        a.path < b.path ? -1 : a.path > b.path ? 1 : 0,
      );
      return record;
    };
    f.setReport(await scan([templateAlias]));
    await f.editor.checkWorkspace();
    assert.deepEqual(
      [...f.published].sort(),
      [
        mockUri(join(f.root, f.primary)).toString(),
        mockUri(join(f.root, f.template)).toString(),
      ].sort(),
    );
    assert.equal(
      f.host.outputLines.some((line) =>
        line.includes("Source identity changed"),
      ),
      false,
    );
    // YAML aliases keep their existing identity failure.
    f.published.length = 0;
    await symlink(join(f.root, f.primary), join(f.root, yamlAlias), "file");
    f.setReport(await scan([yamlAlias]));
    await f.editor.checkWorkspace();
    assert.ok(
      f.host.outputLines.some((line) =>
        line.includes("Source identity changed"),
      ),
      "YAML aliases still fail with Source identity changed",
    );
    assert.deepEqual(f.published, []);
  } finally {
    await f.close();
  }
});
