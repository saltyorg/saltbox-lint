import assert from "node:assert/strict";
import {
  mkdir,
  mkdtemp,
  readFile,
  realpath,
  rm,
  writeFile,
} from "node:fs/promises";
import { rmSync, statSync, type BigIntStats } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import type * as vscode from "vscode";
import {
  EditorIntegration,
  type WritableStageCollector,
} from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import { collectWritableOwnershipStages } from "../host/writable-ownership-failure.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

const primary = new Error("original operation failure");
const text = "a: 1\n";
const cases = [
  "accepted",
  "format-accepted",
  "fixall-document",
  "fixall-folder",
  "format-preflight",
  "snapshot-admission",
  "disk-utf8",
  "before-submission",
  "after-submission",
  "operation-failed",
  "parser-failed",
  "format-result-authority",
  "format-return-authority",
  "fixall-result",
  "fixall-write-authority",
  "root-failed",
  "operation-cancelled",
] as const;
type Scenario = (typeof cases)[number];

async function invoke(scenario: Scenario, collect?: WritableStageCollector) {
  const dir = await mkdtemp(join(tmpdir(), "saltbox-writable-stage-"));
  const root = await realpath(dir);
  const operations: string[] = [];
  const errors: unknown[] = [];
  const isTemplateCase = scenario === "format-preflight";
  const relPath = isTemplateCase
    ? "roles/a/templates/source.yml"
    : "source.yml";
  const sourceFile = join(root, relPath);
  const markerFile = join(root, ".saltbox-lint");
  await mkdir(join(sourceFile, ".."), { recursive: true });
  await writeFile(sourceFile, text);
  if (scenario !== "root-failed") await writeFile(markerFile, "");

  let version = 1;
  let cancel: (() => void) | undefined;
  let statSyncCalls = 0;
  let allowRootFailure = false;
  let watcherCount = 0;

  const document = {
    uri: mockUri(sourceFile),
    languageId: "yaml",
    isClosed: false,
    isDirty: scenario !== "disk-utf8" && scenario !== "before-submission",
    get version() {
      operations.push("version");
      return version;
    },
    getText() {
      operations.push("text");
      return text;
    },
  } as unknown as vscode.TextDocument;

  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;

  const host = createVscodeHostDouble({
    folders: scenario === "fixall-folder" ? [] : [folder],
    documents: scenario === "fixall-document" ? [] : [document],
    onApplyEdit: async () => {
      operations.push("apply");
      return true;
    },
    onShowErrorMessage: () => {
      operations.push("notice");
    },
  });

  // Track WorkspaceEdit.set() and trigger fixall-write-authority right before
  // fixAll performs its final authority check.
  const BaseWorkspaceEdit = host.raw.WorkspaceEdit;
  host.raw.WorkspaceEdit = class extends BaseWorkspaceEdit {
    override set(uri: vscode.Uri, edits: vscode.TextEdit[]) {
      operations.push("edit");
      if (scenario === "fixall-write-authority") {
        rmSync(sourceFile, { force: true });
      }
      super.set(uri, edits);
    }
  };

  // For root-failed, fail watcher creation on refresh after initial readiness.
  const origCreateWatcher = host.raw.workspace.createFileSystemWatcher;
  host.raw.workspace.createFileSystemWatcher = (pattern) => {
    watcherCount++;
    if (scenario === "root-failed" && allowRootFailure && watcherCount > 0)
      throw primary;
    return origCreateWatcher(pattern);
  };

  let editor: EditorIntegration | undefined;
  let outcome: unknown;
  try {
    editor = new EditorIntegration("fixture-cli", {
      vscode: host.api,
      schedule: () => () => {},
      createOutputChannel: () => ({
        name: "Saltbox Lint",
        append() {},
        appendLine(line: string) {
          operations.push("output");
          errors.push(line);
        },
        replace() {},
        clear() {},
        show() {},
        hide() {},
        dispose() {},
      }),
      readFile: (async (filename: string) => {
        operations.push("read");
        if (scenario === "disk-utf8") return Buffer.from([255]);
        if (scenario === "before-submission") {
          version++;
          return Buffer.from(text);
        }
        return readFile(filename);
      }) as typeof readFile,
      files: {
        statSync: (
          filename: string,
          _options: { bigint: true },
        ): BigIntStats => {
          statSyncCalls++;
          if (
            scenario === "format-return-authority" &&
            filename === sourceFile &&
            statSyncCalls === 2
          ) {
            throw Object.assign(new Error("missing"), { code: "ENOENT" });
          }
          const result = statSync(filename, { bigint: true });
          if (
            scenario === "fixall-result" &&
            filename === sourceFile &&
            statSyncCalls === 1
          ) {
            version++;
          }
          return result;
        },
      },
      runProcess: async (request) => {
        if (request.args[0] === "--version") return "0.0.0-test";
        if (request.args[0] === "rules")
          return JSON.stringify({ schema_version: 1, rules: [] });
        operations.push("operation");
        if (scenario === "operation-failed") throw primary;
        if (scenario === "after-submission") version++;
        if (scenario === "operation-cancelled") cancel?.();
        if (scenario === "format-result-authority")
          await rm(sourceFile, { force: true });
        return scenario === "parser-failed"
          ? "invalid private response"
          : JSON.stringify({
              schema_version: 1,
              path: relPath,
              source_sha256: hash(text),
              status: "ready",
              edits: [
                {
                  range: {
                    start: { line: 1, column: 4 },
                    end: { line: 1, column: 5 },
                  },
                  span: { start: 3, end: 4 },
                  text: "2",
                },
              ],
            });
      },
    });
    await editor.ready();
    if (scenario === "snapshot-admission") {
      await rm(markerFile, { force: true });
      editor.configureRoots();
      await editor.ready();
    }
    if (scenario === "root-failed") {
      // Create marker after initial unmarked startup so roots.refresh() creates
      // context watchers and throws primary.
      await writeFile(markerFile, "");
      allowRootFailure = true;
    }
    if (scenario === "fixall-write-authority") {
      // Make WorkspaceEdit.set() delete synchronously before writableSnapshot runs.
      const fsSync = await import("node:fs");
      host.raw.WorkspaceEdit = class extends BaseWorkspaceEdit {
        override set(uri: vscode.Uri, edits: vscode.TextEdit[]) {
          operations.push("edit");
          fsSync.rmSync(sourceFile, { force: true });
          super.set(uri, edits);
        }
      };
    }

    const token = {
      isCancellationRequested: false,
      onCancellationRequested(listener: () => void) {
        cancel = listener;
        return {
          dispose() {
            operations.push("detach");
          },
        };
      },
    } as vscode.CancellationToken;

    try {
      outcome =
        scenario === "format-accepted" ||
        scenario === "format-return-authority" ||
        scenario === "operation-cancelled"
          ? await editor.format(document, "canonical", token, collect)
          : await editor.fixAll(document.uri, collect);
    } catch (error) {
      outcome = error;
    }
  } finally {
    editor?.dispose();
    await editor?.join().catch(() => undefined);
    host.dispose();
    await rm(dir, { recursive: true, force: true });
  }
  return { operations, errors, outcome };
}

test("passive invocation stages preserve default results, guards, operations and original errors", async () => {
  for (const scenario of cases) {
    const absent = await invoke(scenario);
    const collector = collectWritableOwnershipStages();
    const observed = await invoke(scenario, collector.collect);
    const throwing = await invoke(scenario, () => {
      throw new Error("collector failure");
    });
    assert.deepEqual(observed.operations, absent.operations, scenario);
    assert.deepEqual(throwing.operations, absent.operations, scenario);
    const errorMessages = (errors: unknown[]) =>
      errors.map((error) => String(error));
    assert.deepEqual(
      errorMessages(observed.errors),
      errorMessages(absent.errors),
      scenario,
    );
    assert.deepEqual(
      errorMessages(throwing.errors),
      errorMessages(absent.errors),
      scenario,
    );
    assert.equal(
      Array.isArray(observed.outcome)
        ? observed.outcome.length
        : observed.outcome,
      Array.isArray(absent.outcome) ? absent.outcome.length : absent.outcome,
      scenario,
    );
    assert.equal(
      Array.isArray(throwing.outcome)
        ? throwing.outcome.length
        : throwing.outcome,
      Array.isArray(absent.outcome) ? absent.outcome.length : absent.outcome,
      scenario,
    );
    if (scenario === "operation-failed")
      assert.ok(
        observed.errors.some((e) => String(e).includes(primary.message)),
        scenario,
      );
    if (scenario === "root-failed") {
      assert.equal(observed.outcome, primary);
      assert.deepEqual(collector.records, []);
    } else if (scenario === "accepted" || scenario === "format-accepted") {
      assert.deepEqual(
        collector.records.map(({ stage }) => stage),
        [
          ...(scenario === "accepted" ? ["root-refresh-returned"] : []),
          "snapshot-present",
          "submission-entered",
          "operation-returned",
          "parser-accepted",
          "final-authority-accepted",
          "final-authority-accepted",
        ],
      );
      assert.equal(
        observed.operations.includes("apply"),
        scenario === "accepted",
      );
    } else if (
      ["operation-failed", "operation-cancelled", "parser-failed"].includes(
        scenario,
      )
    )
      assert.ok(
        collector.records.some(({ stage }) => stage === scenario),
        scenario,
      );
    else
      assert.ok(
        collector.records.some(
          ({ guard, stage }) =>
            guard === scenario &&
            (stage.endsWith("declined") || stage === "submission-refused"),
        ),
        scenario,
      );
    for (const record of collector.records) {
      if (record.stage === "final-authority-accepted")
        assert.equal(Object.hasOwn(record, "guard"), false, scenario);
      if (record.guard !== undefined)
        assert.ok(
          record.stage.endsWith("declined") ||
            record.stage === "submission-refused",
          scenario,
        );
    }
    assert.ok(collector.records.length <= 24);
    assert.doesNotMatch(
      JSON.stringify(collector.records),
      /private|source.yml|invalid/,
    );
  }
});
