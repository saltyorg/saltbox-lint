import assert from "node:assert/strict";
import { test } from "node:test";
import { mkdir, mkdtemp, realpath, rm, writeFile } from "node:fs/promises";
import * as fs from "node:fs/promises";
import * as syncFs from "node:fs";
import { rmSync, symlinkSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import {
  createVscodeHostDouble,
  MockRange,
  mockUri,
} from "../support/vscode-double.ts";

test("pending writable requests and final application retain the original source owner without watcher delivery", async () => {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-writable-owner-")),
  );
  const external = root + "-external";
  const original = join(root, "roles/demo/defaults");
  const template = join(root, "roles/demo/templates");
  const other = join(root, "roles/other/defaults");
  const administrative = join(root, ".git");
  const alias = join(root, "alias");
  const text = "a:  1\n";
  const aliasFile = join(alias, "main.yaml");
  const retarget = (destination: string) => {
    rmSync(alias, { recursive: true, force: true });
    symlinkSync(destination, alias, "junction");
  };

  let beforeApplyPlan: (() => void) | undefined;
  let beforeIdentity: (() => void) | undefined;
  let afterIdentity: (() => void) | undefined;
  let afterImmediateSource: (() => void) | undefined;

  const edits = [
    {
      range: {
        start: { line: 1, column: 4 },
        end: { line: 1, column: 5 },
      },
      span: { start: 3, end: 4 },
      text: "",
    },
  ];
  const formatWire = JSON.stringify({
    schema_version: 1,
    path: "roles/demo/defaults/main.yaml",
    source_sha256: hash(text),
    status: "ready",
    edits,
  });
  const checkWire = JSON.stringify({
    schema_version: 2,
    diagnostics: [
      {
        path: "roles/demo/defaults/main.yaml",
        range: {
          start: { line: 1, column: 4 },
          end: { line: 1, column: 5 },
        },
        span: { start: 3, end: 4 },
        rule_id: "demo-fix",
        severity: "warning",
        message: "fixable",
        fix_id: "fix",
      },
    ],
    fixes: [
      {
        id: "fix",
        path: "roles/demo/defaults/main.yaml",
        message: "Apply fix",
        edits,
      },
    ],
    analysis: {
      schema_version: 1,
      root,
      generation: hash("gen"),
      complete: true,
      sources: [
        {
          path: "roles/demo/defaults/main.yaml",
          source_sha256: hash(text),
          files: [
            {
              path: "roles/demo/defaults/main.yaml",
              state: "read",
              sha256: hash(text),
            },
          ],
          identity: [],
          discovery: [],
          directories: [],
        },
      ],
    },
  });

  const mismatches: string[] = [];
  try {
    for (const directory of [
      original,
      template,
      other,
      external,
      administrative,
    ]) {
      await mkdir(directory, { recursive: true });
      await writeFile(join(directory, "main.yaml"), text);
    }
    await writeFile(join(root, ".saltbox-lint"), "");
    await writeFile(join(other, ".saltbox-lint"), "");

    const makeCase = async (onFormatEnter: () => Promise<string>) => {
      let applied = 0;
      let finalStats = 0;
      let finalIdentities = 0;
      let handoffs = 0;
      let buffer = text;
      const state = { version: 1, isClosed: false, isDirty: false };
      const document = {
        uri: mockUri(aliasFile),
        languageId: "yaml",
        get isClosed() {
          return state.isClosed;
        },
        get isDirty() {
          return state.isDirty;
        },
        get version() {
          return state.version;
        },
        getText: () => buffer,
      } as unknown as vscode.TextDocument;
      const folder = {
        uri: mockUri(root),
        name: "root",
        index: 0,
      } as vscode.WorkspaceFolder;
      const host = createVscodeHostDouble({
        folders: [folder],
        documents: [document],
        onApplyEdit: async () => {
          applied++;
          return true;
        },
      });
      const BaseWorkspaceEdit = host.raw.WorkspaceEdit;
      host.raw.WorkspaceEdit = class extends BaseWorkspaceEdit {
        override set(uri: vscode.Uri, list: vscode.TextEdit[]) {
          beforeApplyPlan?.();
          super.set(uri, list);
        }
      };
      // MockRange needs intersection() for editor.actions()
      const BaseRange = host.raw.Range;
      host.raw.Range = class extends BaseRange {
        intersection() {
          return this;
        }
      };
      const editor = new EditorIntegration("controlled-formatter", {
        vscode: host.api,
        schedule: () => () => {},
        stat: (async (filename: string) => {
          const entry = await fs.stat(filename);
          if (beforeIdentity || afterIdentity) finalStats++;
          return entry;
        }) as typeof fs.stat,
        files: {
          realpath: async (filename: string) => {
            if (filename === aliasFile) {
              const before = beforeIdentity;
              beforeIdentity = undefined;
              if (before) {
                finalIdentities++;
                assert.equal(finalStats, 1, "physical stat precedes identity");
                before();
              }
            }
            const canonical = await fs.realpath(filename);
            if (filename === aliasFile) {
              const after = afterIdentity;
              afterIdentity = undefined;
              if (after) {
                finalIdentities++;
                assert.equal(finalStats, 1, "physical stat precedes identity");
                after();
              }
            }
            return canonical;
          },
          statSync: ((filename: string) => {
            const entry = syncFs.statSync(filename, { bigint: true });
            if (filename === aliasFile) {
              const after = afterImmediateSource;
              afterImmediateSource = undefined;
              if (after) {
                handoffs++;
                queueMicrotask(after);
              }
            }
            return entry;
          }) as (
            filename: string,
            options: { bigint: true },
          ) => syncFs.BigIntStats,
        },
        runProcess: async (request) => {
          if (request.args[0] === "--version") return "0.0.0-test";
          if (request.args[0] === "rules")
            return JSON.stringify({ schema_version: 1, rules: [] });
          if (request.args[0] === "check") return checkWire;
          return onFormatEnter();
        },
      });
      await editor.ready();
      return {
        editor,
        host,
        document,
        state,
        setBuffer: (next: string) => {
          buffer = next;
        },
        applied: () => applied,
        finalIdentities: () => finalIdentities,
        handoffs: () => handoffs,
        async sharedReportId() {
          await editor.check(document, true);
          const actions = editor.actions(
            document,
            new MockRange(0, 0, 1, 0) as unknown as vscode.Range,
          );
          const shared = actions.find(
            (a) => a.command?.command === "saltboxLint.applySharedFix",
          );
          assert.ok(shared?.command?.arguments);
          return shared.command.arguments[3] as string;
        },
        async close() {
          editor.dispose();
          await editor.join().catch(() => undefined);
          host.dispose();
        },
      };
    };

    for (const operation of [
      "canonical",
      "lint-fixes",
      "fixAll",
      "shared",
    ] as const) {
      for (const change of [
        "stable",
        "template",
        "other YAML",
        "missing",
        "escape",
        "root",
        "marker",
        "version",
        "hash",
        "closed",
        "untrusted",
        "dependency",
        "document revision",
        "canceled",
        "final identity missing",
        "final identity template",
        "final identity other YAML",
        "final identity escape",
        "final identity administrative",
        "final identity directory",
        "promise handoff missing",
        "promise handoff other YAML",
      ] as const) {
        if (
          (operation === "shared" || operation === "fixAll") &&
          change === "canceled"
        )
          continue;
        retarget(original);
        await writeFile(join(root, ".saltbox-lint"), "");
        await writeFile(join(original, "main.yaml"), text);
        let enter!: () => void;
        let release!: (wire: string) => void;
        const reached = new Promise<void>((done) => {
          enter = done;
        });
        const c = await makeCase(() => {
          enter();
          return new Promise<string>((done) => {
            release = done;
          });
        });
        try {
          const cancellation = new AbortController();
          const token = {
            get isCancellationRequested() {
              return cancellation.signal.aborted;
            },
            onCancellationRequested(callback: (event: unknown) => unknown) {
              const canceled = () => {
                callback(undefined);
              };
              cancellation.signal.addEventListener("abort", canceled);
              return {
                dispose() {
                  cancellation.signal.removeEventListener("abort", canceled);
                },
              };
            },
          } as vscode.CancellationToken;

          let reportId: string | undefined;
          let pending: Promise<unknown>;
          if (operation === "shared") {
            reportId = await c.sharedReportId();
            pending = Promise.resolve();
          } else {
            if (change === "dependency") await c.editor.check(c.document, true);
            pending =
              operation === "fixAll"
                ? c.editor.fixAll(c.document.uri)
                : c.editor.format(c.document, operation, token);
            await reached;
          }

          if (change === "template") retarget(template);
          if (change === "other YAML") retarget(other);
          if (change === "missing") await rm(join(original, "main.yaml"));
          if (change === "escape") retarget(external);
          if (change === "root") {
            c.host.settings.set("root", "roles/other/defaults");
            c.editor.configureRoots();
            await c.editor.ready();
          }
          if (change === "marker") {
            await rm(join(root, ".saltbox-lint"), { force: true });
            c.editor.configureRoots();
            await c.editor.ready();
          }
          if (change === "version") c.state.version = 2;
          if (change === "hash") c.setBuffer(text + "# edit\n");
          if (change === "closed") c.state.isClosed = true;
          if (change === "untrusted") c.host.setTrusted(false);
          if (change === "dependency") {
            await writeFile(join(original, "main.yaml"), text + "# changed\n");
            c.editor.removeFile(mockUri(join(original, "main.yaml")));
            await c.editor.settleContext();
            await writeFile(join(original, "main.yaml"), text);
          }
          if (change === "document revision") c.editor.change(c.document);
          if (change === "canceled") cancellation.abort();
          if (change === "final identity missing")
            beforeIdentity = () => rmSync(join(original, "main.yaml"));
          if (change === "final identity template")
            afterIdentity = () => retarget(template);
          if (change === "final identity other YAML")
            afterIdentity = () => retarget(other);
          if (change === "final identity escape")
            afterIdentity = () => retarget(external);
          if (change === "final identity administrative")
            afterIdentity = () => retarget(administrative);
          if (change === "final identity directory")
            afterIdentity = () => {
              rmSync(join(original, "main.yaml"));
              syncFs.mkdirSync(join(original, "main.yaml"));
            };
          if (change === "promise handoff missing")
            afterIdentity = () => {
              afterImmediateSource = () => rmSync(join(original, "main.yaml"));
            };
          if (change === "promise handoff other YAML")
            afterIdentity = () => {
              afterImmediateSource = () => retarget(other);
            };

          if (operation === "shared")
            pending = c.editor.applyShared(
              c.document.uri,
              hash(text),
              "fix",
              reportId!,
            );
          else release(formatWire);

          const result = await pending;
          const count =
            operation === "canonical" || operation === "lint-fixes"
              ? (result as unknown[]).length
              : c.applied();
          if (count !== (change === "stable" ? 1 : 0))
            mismatches.push(`${operation}: ${change}, received ${count}`);
          if (
            change.startsWith("final identity") ||
            change.startsWith("promise handoff")
          )
            assert.equal(
              c.finalIdentities(),
              1,
              `${operation}: reached final identity`,
            );
          if (change.startsWith("promise handoff"))
            assert.equal(
              c.handoffs(),
              1,
              `${operation}: reached Promise handoff`,
            );
        } finally {
          release?.(formatWire);
          beforeIdentity = afterIdentity = afterImmediateSource = undefined;
          await c.close();
          if (change === "final identity directory")
            rmSync(join(original, "main.yaml"), {
              recursive: true,
              force: true,
            });
          await writeFile(join(root, ".saltbox-lint"), "");
          await writeFile(join(original, "main.yaml"), text);
        }
      }
    }

    // A command can also lose ownership after its formatting result was accepted.
    const finalChanges = [
      "template",
      "final identity missing",
      "final identity other YAML",
      "promise handoff missing",
      "promise handoff other YAML",
    ] as const;
    for (const { operation, change } of (["fixAll", "shared"] as const).flatMap(
      (operation) => finalChanges.map((change) => ({ operation, change })),
    )) {
      retarget(original);
      await writeFile(join(root, ".saltbox-lint"), "");
      await writeFile(join(original, "main.yaml"), text);
      let enter!: () => void;
      let release!: (wire: string) => void;
      const reached = new Promise<void>((done) => {
        enter = done;
      });
      const c = await makeCase(() => {
        enter();
        return new Promise<string>((done) => {
          release = done;
        });
      });
      try {
        let pending: Promise<unknown>;
        if (operation === "shared") {
          const reportId = await c.sharedReportId();
          beforeApplyPlan = () => {
            if (change === "template") retarget(template);
            if (change === "final identity missing")
              beforeIdentity = () => rmSync(join(original, "main.yaml"));
            if (change === "final identity other YAML")
              afterIdentity = () => retarget(other);
            if (change === "promise handoff missing")
              afterIdentity = () => {
                afterImmediateSource = () =>
                  rmSync(join(original, "main.yaml"));
              };
            if (change === "promise handoff other YAML")
              afterIdentity = () => {
                afterImmediateSource = () => retarget(other);
              };
          };
          pending = c.editor.applyShared(
            c.document.uri,
            hash(text),
            "fix",
            reportId,
          );
        } else {
          pending = c.editor.fixAll(c.document.uri);
          await reached;
          beforeApplyPlan = () => {
            if (change === "template") retarget(template);
            if (change === "final identity missing")
              beforeIdentity = () => rmSync(join(original, "main.yaml"));
            if (change === "final identity other YAML")
              afterIdentity = () => retarget(other);
            if (change === "promise handoff missing")
              afterIdentity = () => {
                afterImmediateSource = () =>
                  rmSync(join(original, "main.yaml"));
              };
            if (change === "promise handoff other YAML")
              afterIdentity = () => {
                afterImmediateSource = () => retarget(other);
              };
          };
          release(formatWire);
        }
        await pending;
        if (c.applied() !== 0)
          mismatches.push(
            `${operation}: ${change} at final application, received ${c.applied()}`,
          );
        if (
          change.startsWith("final identity") ||
          change.startsWith("promise handoff")
        )
          assert.equal(
            c.finalIdentities(),
            1,
            `${operation}: final application identity`,
          );
        if (change.startsWith("promise handoff"))
          assert.equal(
            c.handoffs(),
            1,
            `${operation}: final application handoff`,
          );
      } finally {
        release?.(formatWire);
        beforeApplyPlan = undefined;
        beforeIdentity = afterIdentity = afterImmediateSource = undefined;
        await c.close();
        await writeFile(join(original, "main.yaml"), text);
      }
    }
    assert.deepEqual(mismatches, [], "every changed source must refuse edits");
  } finally {
    beforeIdentity = afterIdentity = undefined;
    afterImmediateSource = undefined;
    await rm(root, { recursive: true, force: true });
    await rm(external, { recursive: true, force: true });
  }
});
