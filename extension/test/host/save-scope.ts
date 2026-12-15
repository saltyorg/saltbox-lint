import { hostTemporaryDirectory } from "../support/host-temporary.ts";
import { diagnosticCode } from "./diagnostic-code.ts";
import * as vscode from "vscode";
import assert from "node:assert/strict";
import { readFileSync, existsSync } from "node:fs";
import {
  lstat,
  readFile,
  realpath,
  rm,
  writeFile,
  rename,
  symlink,
} from "node:fs/promises";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { runProcess } from "../../src/process.ts";
import { EditorIntegration } from "../../src/editor.ts";
import { withTestResources } from "../support/test-resources.ts";
import { ownJoinedResource } from "../support/host-resources.ts";
import { componentUI } from "../support/component-ui.ts";
import { SubcaseFailures } from "../support/subcase-failures.ts";
import { diagnosticSourceFacts } from "../support/diagnostic-source-facts.ts";
import { reportStartupFailure } from "./startup-failure.ts";
import { holdClosedFileEvents } from "../support/closed-file-controls.ts";
import {
  failureReason,
  logFailureEvidence,
  withFailureEvidence,
} from "./failure-evidence.ts";

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const watcherEventKinds = new Map<PropertyKey, "create" | "change" | "delete">([
  ["onDidCreate", "create"],
  ["onDidChange", "change"],
  ["onDidDelete", "delete"],
]);
type WatchSource = { base: string; pattern: string };
// Bounded journals of the latest watcher subscriptions, deliveries and test
// marks, timed from the profile's start, for failure evidence.
function watchEvidence() {
  const started = performance.now();
  const ms = () => Math.round(performance.now() - started);
  const subscriptions: ({ ms: number; action: string } & WatchSource)[] = [];
  const deliveries: ({
    ms: number;
    kind: string;
    uri: string;
  } & WatchSource)[] = [];
  const marks: { ms: number; label: string; uri?: string }[] = [];
  const append = <T>(journal: T[], entry: T) => {
    if (journal.length === 128) journal.shift();
    journal.push(entry);
  };
  return {
    subscription(action: "create" | "dispose", source: WatchSource) {
      append(subscriptions, { ms: ms(), action, ...source });
    },
    delivery(kind: string, source: WatchSource, uri: vscode.Uri) {
      append(deliveries, { ms: ms(), kind, ...source, uri: uri.toString() });
    },
    mark(label: string, uri?: vscode.Uri) {
      append(marks, { ms: ms(), label, uri: uri?.toString() });
    },
    facts() {
      return {
        elapsedMs: ms(),
        marks: marks.slice(),
        watcherSubscriptions: subscriptions.slice(),
        watcherDeliveries: deliveries.slice(),
      };
    },
  };
}
const findings = (uri: vscode.Uri) =>
  vscode.languages
    .getDiagnostics(uri)
    .filter((d) => d.source === "saltbox-lint");
async function waitFor(predicate: () => boolean, message: string) {
  const deadline = Date.now() + 10000;
  while (!predicate() && Date.now() < deadline) await pause(25);
  assert.ok(predicate(), message);
}
async function replace(document: vscode.TextDocument, text: string) {
  const edit = new vscode.WorkspaceEdit();
  edit.replace(
    document.uri,
    new vscode.Range(
      document.positionAt(0),
      document.positionAt(document.getText().length),
    ),
    text,
  );
  assert.equal(await vscode.workspace.applyEdit(edit), true);
}
export async function runSaveScope(parentSignal?: AbortSignal): Promise<void> {
  return withTestResources(
    { cleanupTimeoutMs: 5000, operationSignal: parentSignal },
    async (resources) => {
      const roots = vscode.workspace.workspaceFolders!;
      const otherUri = vscode.Uri.joinPath(roots[0].uri, "other.yml");
      // Fixture creation belongs to the launcher, before VS Code starts watching.
      // A completed workspace.fs write can still deliver a delayed create event.
      assert.equal(
        Buffer.from(await vscode.workspace.fs.readFile(otherUri)).toString(
          "utf8",
        ),
        'value: "{{ other\n }}"\n',
        "save-scope fixture must exist before the extension host starts",
      );
      const temporary = await hostTemporaryDirectory("saltbox-save-scope-");
      resources.defer("save-scope fixtures", () =>
        rm(temporary, { recursive: true, force: true }),
      );
      const log = join(temporary, "process.log");
      const fixtureEnv: NodeJS.ProcessEnv = { SALTBOX_TEST_PROCESS_LOG: log };
      const invocations = () =>
        existsSync(log)
          ? readFileSync(log, "utf8").trim().split("\n").filter(Boolean)
          : [];
      const workspace = vscode.workspace;
      const createWatcher = workspace.createFileSystemWatcher;
      let held: ReturnType<typeof holdClosedFileEvents> | undefined;
      // Test-local fault injection for the external-root safeguard steps: while
      // set, deliveries it matches never reach the product, as if VS Code's
      // watcher had missed them. Every other step leaves it unset.
      let dropDelivery: ((uri: vscode.Uri) => boolean) | undefined;
      // Failure evidence only. The latest product watcher subscriptions and
      // editor deliveries, beside the subcase's own writes, show whether an
      // awaited event reached the product. Every callback still runs as before.
      const watchJournal = watchEvidence();
      const intercept: typeof createWatcher = (...args) => {
        const watcher = createWatcher(...args);
        const [pattern] = args;
        const source = {
          base: typeof pattern === "string" ? "" : pattern.baseUri.toString(),
          pattern: typeof pattern === "string" ? pattern : pattern.pattern,
        };
        watchJournal.subscription("create", source);
        return new Proxy(watcher, {
          get(target, key) {
            const value: unknown = Reflect.get(target, key);
            const kind = watcherEventKinds.get(key);
            if (kind) {
              const event = value as vscode.Event<vscode.Uri>;
              return (
                listener: (uri: vscode.Uri) => unknown,
                thisArg?: unknown,
                disposables?: vscode.Disposable[],
              ) =>
                event.call(
                  target,
                  (uri) => {
                    watchJournal.delivery(kind, source, uri);
                    if (dropDelivery?.(uri)) {
                      watchJournal.mark("dropped delivery", uri);
                      return;
                    }
                    const callback = () => listener.call(thisArg, uri);
                    if (kind === "delete" || !held?.hold(uri, callback))
                      callback();
                  },
                  undefined,
                  disposables,
                );
            }
            if (key === "dispose")
              return () => {
                watchJournal.subscription("dispose", source);
                target.dispose();
              };
            return typeof value === "function"
              ? (value.bind(target) as unknown)
              : value;
          },
        });
      };
      // The component's only focus source. It changes only when a safeguard
      // step fires it, so real window focus never re-checks external roots in
      // this profile and every other step observes watcher delivery alone.
      const focus = new vscode.EventEmitter<{ focused: boolean }>();
      resources.defer("save-scope focus source", () => focus.dispose());
      const focusState = { focused: true };
      const regainFocus = () => {
        for (const focused of [false, true]) {
          focusState.focused = focused;
          focus.fire({ focused });
        }
      };
      // Paths the component's context observations lstat or read, so a step
      // can prove which files a safeguard sweep observed.
      const contextJournal: string[] = [];
      const editor = ownJoinedResource(
        resources,
        "save-scope adapter",
        new EditorIntegration(process.env.SALTBOX_TEST_FIXTURE_PATH!, {
          ...componentUI(resources),
          roots: { createFileSystemWatcher: intercept },
          windowFocus: {
            state: focusState,
            onDidChangeWindowState: focus.event,
          },
          contextFiles: {
            lstat: (path, options) => {
              contextJournal.push(path);
              return lstat(path, options);
            },
            readFile: (path) => {
              contextJournal.push(path);
              return readFile(path);
            },
          },
          runProcess: (request, signal, observer) =>
            runProcess({ ...request, env: fixtureEnv }, signal, observer),
        }),
      );
      let saves = 0;
      const subscriptions = [
        vscode.workspace.onDidChangeTextDocument((event) => {
          if (event.contentChanges.length) editor.change(event.document);
        }),
        vscode.workspace.onDidSaveTextDocument((document) => {
          saves++;
          editor.saved(document);
        }),
      ];
      resources.defer("save-scope subscriptions", () =>
        subscriptions.forEach((subscription) => subscription.dispose()),
      );
      const run = async (name: string, test: () => Promise<void>) => {
        if (
          process.env.SALTBOX_REVIEW_CASE &&
          !name.startsWith(process.env.SALTBOX_REVIEW_CASE)
        )
          return;
        try {
          await withFailureEvidence(
            test,
            async (error) => ({
              schemaVersion: 1,
              subcase: name,
              originalError: failureReason(error),
              // Invocations since the subcase last reset its process log.
              invocations: invocations().slice(-64),
              ...watchJournal.facts(),
            }),
            (evidence) =>
              logFailureEvidence("SALTBOX_SAVE_SCOPE_FAILURE", evidence),
          );
          console.log(`PASS ${name}`);
        } catch (error) {
          failures.record(name, error);
          console.error(`FAIL ${name}`, error);
        }
      };
      const failures = new SubcaseFailures();
      try {
        const startupSources = await Promise.all(
          roots.map(async (root) =>
            vscode.Uri.file(
              await realpath(
                vscode.Uri.joinPath(root.uri, "roles/example/defaults/main.yml")
                  .fsPath,
              ),
            ),
          ),
        );
        try {
          await waitFor(
            () =>
              startupSources.every((uri) =>
                findings(uri).some(
                  (finding) => diagnosticCode(finding) === "jinja-layout",
                ),
              ),
            "startup should publish saved findings for each marked root",
          );
        } catch (error) {
          reportStartupFailure(error, () => ({
            sourceFacts: diagnosticSourceFacts(
              vscode,
              roots,
              roots.map((root) =>
                vscode.Uri.joinPath(
                  root.uri,
                  "roles/example/defaults/main.yml",
                ),
              ),
            ),
          }));
        }
        await run("one startup saved scan per marked root", async () => {
          assert.equal(
            invocations().filter((line) => line.endsWith(" .")).length,
            2,
          );
        });
        const document = await vscode.workspace.openTextDocument(
          vscode.Uri.joinPath(roots[0].uri, "roles/example/defaults/main.yml"),
        );
        const canonicalFilename = await realpath(document.uri.fsPath);
        const other = await vscode.workspace.openTextDocument(otherUri);
        await vscode.window.showTextDocument(document, { preview: false });
        await vscode.window.showTextDocument(other, { preview: false });
        await editor.check(document, true);
        await editor.check(other, true);
        const original = document.getText();
        await run(
          "typing retains displayed findings but revokes stale actions",
          async () => {
            const before = findings(document.uri);
            assert.ok(before.length > 0);
            const actions = editor.actions(
              document,
              new vscode.Range(0, 0, document.lineCount, 0),
            );
            const saved = actions.find(
              (action) =>
                action.command?.command === "saltboxLint.applySharedFix",
            )!.command!;
            const count = invocations().length;
            await replace(document, "value: 1\n");
            await pause(250);
            assert.equal(
              invocations().length,
              count,
              "typing must not launch a check",
            );
            assert.deepEqual(
              findings(document.uri),
              before,
              "typing must retain last displayed diagnostics",
            );
            assert.deepEqual(
              editor.actions(
                document,
                new vscode.Range(0, 0, document.lineCount, 0),
              ),
              [],
            );
            const [uri, hash, id, reportId] = saved.arguments!;
            await editor.applyShared(uri, hash, id, reportId);
            assert.equal(document.getText(), "value: 1\n");
          },
        );
        await replace(document, original);
        await editor.check(document, true);
        await editor.check(other, true);
        await pause(300);
        await writeFile(log, "");
        await run(
          "saving A checks only A and preserves B diagnostics and actions",
          async () => {
            const before = findings(other.uri);
            const actions = editor.actions(
              other,
              new vscode.Range(0, 0, other.lineCount, 0),
            );
            await replace(document, "value: 1\n");
            assert.equal(await document.save(), true);
            await waitFor(
              () => invocations().length > 0,
              "saved document checked",
            );
            await pause(400);
            assert.deepEqual(
              findings(other.uri),
              before,
              "saving A must preserve B diagnostics",
            );
            assert.deepEqual(
              editor.actions(other, new vscode.Range(0, 0, other.lineCount, 0)),
              actions,
              "saving A must preserve B report and action authority",
            );
            assert.equal(
              invocations().length,
              1,
              `save/watcher echoes must produce one check: ${JSON.stringify(invocations())}`,
            );
            assert.ok(invocations()[0].includes(canonicalFilename));
            assert.ok(!invocations()[0].endsWith(" ."));
            await waitFor(
              () =>
                !findings(document.uri).some(
                  (d) => diagnosticCode(d) === "jinja-layout",
                ),
              "saved clean expression replaces old Jinja findings",
            );
            const beforeWorkspace = editor.actions(
              other,
              new vscode.Range(0, 0, other.lineCount, 0),
            );
            await editor.checkWorkspace();
            assert.notDeepEqual(
              editor.actions(other, new vscode.Range(0, 0, other.lineCount, 0)),
              beforeWorkspace,
              "manual workspace check must refresh unchanged clean open reports",
            );
          },
        );
        await run(
          "pending and failed save checks retain last displayed diagnostics",
          async () => {
            await replace(document, original);
            await editor.check(document, true);
            const before = findings(document.uri);
            const gate = join(temporary, "pending");
            await writeFile(gate, "");
            fixtureEnv.SALTBOX_TEST_PROCESS_GATE = gate;
            try {
              await replace(document, "value: 2\n");
              assert.equal(await document.save(), true);
              await waitFor(
                () => existsSync(gate + ".ready"),
                "real CLI response is held pending",
              );
              assert.deepEqual(
                findings(document.uri),
                before,
                "pending save must retain old findings",
              );
              assert.deepEqual(
                editor.actions(
                  document,
                  new vscode.Range(0, 0, document.lineCount, 0),
                ),
                [],
              );
              await rm(gate);
              await waitFor(
                () =>
                  !findings(document.uri).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "completed save replaces findings",
              );
            } finally {
              delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
              await rm(gate, { force: true });
            }
            await replace(document, original);
            await editor.check(document, true);
            const last = findings(document.uri);
            fixtureEnv.SALTBOX_TEST_PROCESS_FAIL = "1";
            try {
              await replace(document, "value: 3\n");
              await editor.check(document);
              assert.deepEqual(
                findings(document.uri),
                last,
                "failed recheck retains last known diagnostics",
              );
              assert.deepEqual(
                editor.actions(
                  document,
                  new vscode.Range(0, 0, document.lineCount, 0),
                ),
                [],
              );
            } finally {
              delete fixtureEnv.SALTBOX_TEST_PROCESS_FAIL;
            }
          },
        );
        await run(
          "explicit saves recheck unchanged bytes while watcher echoes do not",
          async () => {
            await replace(document, original);
            await editor.check(document, true);
            assert.ok(
              findings(document.uri).some(
                (d) => diagnosticCode(d) === "jinja-layout",
              ),
              "setup fixture must publish Jinja findings",
            );
            await replace(document, "value: 1\n");
            assert.equal(await document.save(), true);
            await waitFor(
              () =>
                !findings(document.uri).some(
                  (d) => diagnosticCode(d) === "jinja-layout",
                ),
              "initial save must publish clean diagnostics",
            );
            await writeFile(log, "");
            editor.saved(document);
            await waitFor(
              () => invocations().length === 1,
              "explicit save notification forces one check",
            );
            editor.refresh([document.uri]);
            editor.refresh([document.uri]);
            await pause(350);
            assert.equal(
              invocations().length,
              1,
              "watcher echoes must not duplicate explicit save",
            );
          },
        );
        await run(
          "typing after save does not check the newer unsaved buffer",
          async () => {
            await replace(document, original);
            await editor.check(document, true);
            const before = findings(document.uri);
            await writeFile(log, "");
            await replace(document, "value: 1\n");
            assert.equal(await document.save(), true);
            await replace(document, 'value: "{{ newer\n }}"\n');
            await pause(400);
            assert.equal(
              invocations().length,
              0,
              "deferred save must not check newer unsaved text",
            );
            assert.deepEqual(findings(document.uri), before);
            assert.deepEqual(
              editor.actions(
                document,
                new vscode.Range(0, 0, document.lineCount, 0),
              ),
              [],
            );
            await editor.check(document, true);
            assert.equal(
              invocations().length,
              1,
              "explicit manual check may inspect unsaved text",
            );
          },
        );
        await run(
          "closed-file change bursts use selected paths without opening models",
          async () => {
            const first = vscode.Uri.joinPath(roots[0].uri, "closed-one.yml");
            const second = vscode.Uri.joinPath(roots[0].uri, "closed-two.yml");
            await writeFile(log, "");
            held = holdClosedFileEvents([first, second]);
            try {
              await Promise.all(
                [first, second].map((uri) =>
                  vscode.workspace.fs.writeFile(
                    uri,
                    Buffer.from('value: "{{ closed\n }}"\n'),
                  ),
                ),
              );
              await waitFor(
                () => held!.ready(),
                "both actual closed-file watcher notifications captured",
              );
              assert.equal(
                invocations().length,
                0,
                "held events cannot launch checks",
              );
            } finally {
              const release = held!;
              held = undefined;
              release.release();
            }
            const savedFirst = vscode.Uri.file(await realpath(first.fsPath));
            const savedSecond = vscode.Uri.file(await realpath(second.fsPath));
            await waitFor(
              () =>
                findings(savedFirst).length > 0 &&
                findings(savedSecond).length > 0,
              "closed changed files diagnosed",
            );
            assert.equal(
              invocations().length,
              1,
              JSON.stringify(invocations()),
            );
            assert.ok(
              invocations()[0].includes("closed-one.yml") &&
                invocations()[0].includes("closed-two.yml"),
            );
            assert.ok(!invocations()[0].endsWith(" ."));
            assert.equal(
              vscode.workspace.textDocuments.some((doc) =>
                [
                  first.toString(),
                  second.toString(),
                  savedFirst.toString(),
                  savedSecond.toString(),
                ].includes(doc.uri.toString()),
              ),
              false,
            );
            const retained = findings(savedSecond);
            await vscode.workspace.fs.writeFile(
              first,
              Buffer.from("value: 1\n"),
            );
            await waitFor(
              () => findings(savedFirst).length === 0,
              "closed fixed file diagnostics replaced",
            );
            assert.deepEqual(findings(savedSecond), retained);
            await vscode.workspace.fs.delete(second);
            await waitFor(
              () => findings(savedSecond).length === 0,
              "deleted closed file clears diagnostics",
            );
          },
        );
        await run(
          "new file events do not lose an active selected batch",
          async () => {
            const first = vscode.Uri.joinPath(roots[0].uri, "batch-first.yml");
            const second = vscode.Uri.joinPath(
              roots[0].uri,
              "batch-second.yml",
            );
            await vscode.workspace.fs.writeFile(
              first,
              Buffer.from('value: "{{ first\n }}"\n'),
            );
            const savedFirst = vscode.Uri.file(await realpath(first.fsPath));
            await waitFor(
              () => findings(savedFirst).length > 0,
              "first batch fixture diagnosed",
            );
            const gate = join(temporary, "batch");
            await writeFile(gate, "");
            fixtureEnv.SALTBOX_TEST_PROCESS_GATE = gate;
            try {
              await vscode.workspace.fs.writeFile(
                first,
                Buffer.from("value: 1\n"),
              );
              await waitFor(
                () => existsSync(gate + ".ready"),
                "selected first-file result held",
              );
              await vscode.workspace.fs.writeFile(
                second,
                Buffer.from('value: "{{ second\n }}"\n'),
              );
              const savedSecond = vscode.Uri.file(
                await realpath(second.fsPath),
              );
              delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
              await rm(gate);
              await waitFor(
                () =>
                  findings(savedFirst).length === 0 &&
                  findings(savedSecond).length > 0,
                "both selected batches eventually publish",
              );
            } finally {
              delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
              await rm(gate, { force: true });
            }
          },
        );
        await run(
          "atomic delete/create save echoes keep displayed diagnostics",
          async () => {
            await replace(document, original);
            assert.equal(await document.save(), true);
            await waitFor(
              () =>
                findings(document.uri).some(
                  (d) => diagnosticCode(d) === "jinja-layout",
                ) &&
                editor.actions(
                  document,
                  new vscode.Range(0, 0, document.lineCount, 0),
                ).length > 0,
              "atomic-save fixture has current diagnosed snapshot",
            );
            const before = findings(document.uri);
            await vscode.workspace.fs.delete(document.uri);
            await vscode.workspace.fs.writeFile(
              document.uri,
              Buffer.from(original),
            );
            // Replay a delayed delete notification after its replacement exists.
            editor.removeFile(document.uri);
            assert.deepEqual(
              findings(document.uri),
              before,
              "transient delete echo must not hide diagnostics",
            );
            await pause(250);
            assert.deepEqual(findings(document.uri), before);
          },
        );
        await run(
          "late workspace scans cannot restore changed or deleted findings",
          async () => {
            const uri = vscode.Uri.joinPath(roots[0].uri, "late.yml");
            await vscode.workspace.fs.writeFile(
              uri,
              Buffer.from('value: "{{ late\n }}"\n'),
            );
            const saved = vscode.Uri.file(await realpath(uri.fsPath));
            await waitFor(
              () => findings(saved).length > 0,
              "late-scan fixture diagnosed",
            );
            const gate = join(temporary, "late-scan");
            await writeFile(gate, "");
            fixtureEnv.SALTBOX_TEST_PROCESS_GATE = gate;
            const scan = resources.operation("held saved scan", () =>
              editor.checkWorkspace(),
            );
            try {
              await waitFor(
                () => existsSync(gate + ".ready"),
                "old full scan captured before deletion",
              );
              await vscode.workspace.fs.delete(uri);
              await waitFor(
                () => findings(saved).length === 0,
                "deletion clears only deleted source",
              );
              await rm(gate);
              await scan;
              assert.deepEqual(findings(saved), []);
              assert.ok(
                findings(other.uri).length > 0,
                "unaffected diagnostics survive canceled full scan",
              );
            } finally {
              delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
              await rm(gate, { force: true });
              await scan;
            }
          },
        );
        await run(
          "external mixed-case YAML events refresh only affected diagnostics",
          async () => {
            const upper = vscode.Uri.joinPath(
              roots[0].uri,
              "external-event.YML",
            );
            const mixed = vscode.Uri.joinPath(
              roots[0].uri,
              "external-event.YaMl",
            );
            const unrelated = findings(other.uri);
            assert.ok(unrelated.length > 0);
            try {
              await writeFile(upper.fsPath, 'value: "{{ external\n }}"\n');
              const savedUpper = vscode.Uri.file(await realpath(upper.fsPath));
              await waitFor(
                () =>
                  findings(savedUpper).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "external uppercase YAML creation refreshes diagnostics",
              );
              assert.deepEqual(findings(other.uri), unrelated);

              await writeFile(upper.fsPath, "value: 1\n");
              await waitFor(
                () => findings(savedUpper).length === 0,
                "external uppercase YAML change clears diagnostics",
              );
              assert.deepEqual(findings(other.uri), unrelated);

              await writeFile(upper.fsPath, 'value: "{{ external\n }}"\n');
              await waitFor(
                () =>
                  findings(savedUpper).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "external uppercase YAML change restores diagnostics",
              );
              await rename(upper.fsPath, mixed.fsPath);
              const savedMixed = vscode.Uri.file(await realpath(mixed.fsPath));
              await waitFor(
                () =>
                  findings(savedUpper).length === 0 &&
                  findings(savedMixed).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "external mixed-case YAML rename moves diagnostics",
              );
              assert.deepEqual(findings(other.uri), unrelated);

              await rm(mixed.fsPath);
              await waitFor(
                () => findings(savedMixed).length === 0,
                "external mixed-case YAML deletion clears diagnostics",
              );
              assert.deepEqual(findings(other.uri), unrelated);
            } finally {
              await rm(upper.fsPath, { force: true });
              await rm(mixed.fsPath, { force: true });
            }
          },
        );
        await run(
          "external source roots watch closed siblings and deduplicate overlapping watches",
          async () => {
            const parent = vscode.Uri.joinPath(roots[0].uri, "..");
            const marker = vscode.Uri.joinPath(parent, ".saltbox-lint");
            const sibling = vscode.Uri.joinPath(
              parent,
              "roles/external/defaults/main.yml",
            );
            await vscode.workspace.fs.createDirectory(
              vscode.Uri.joinPath(parent, "roles/external/defaults"),
            );
            const config = vscode.workspace.getConfiguration(
              "saltboxLint",
              roots[0].uri,
            );
            assert.equal(
              spawnSync("git", ["init", "-q", parent.fsPath]).status,
              0,
            );
            await vscode.workspace.fs.writeFile(marker, new Uint8Array());
            await vscode.workspace.fs.writeFile(
              sibling,
              Buffer.from('value: "{{ sibling\n }}"\n'),
            );
            const savedSibling = vscode.Uri.file(
              await realpath(sibling.fsPath),
            );
            await config.update(
              "root",
              "..",
              vscode.ConfigurationTarget.WorkspaceFolder,
            );
            watchJournal.mark("configure external parent root");
            editor.configureRoots();
            try {
              assert.equal(
                vscode.workspace.getWorkspaceFolder(sibling),
                undefined,
              );

              await waitFor(
                () => findings(savedSibling).length > 0,
                "startup diagnoses a closed file outside workspace folders",
              );
              await waitFor(
                () =>
                  [document, other].every(
                    (doc) =>
                      editor.actions(
                        doc,
                        new vscode.Range(0, 0, doc.lineCount, 0),
                      ).length > 0,
                  ),
                "startup open-document reports are current before counting file changes",
              );
              await writeFile(log, "");
              // Watcher delivery alone must refresh this closed sibling. The
              // external-root safeguard re-checks it only on a focus gain or a
              // save inside the root. The component's focus source fires only
              // in the safeguard steps below, and this step writes through
              // workspace.fs, which saves no document; the save count proves
              // that no save reached the product meanwhile.
              const savesBefore = saves;
              watchJournal.mark("external sibling write", savedSibling);
              await vscode.workspace.fs.writeFile(
                sibling,
                Buffer.from("value: 1\n"),
              );
              await waitFor(
                () =>
                  !findings(savedSibling).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "external sibling write refreshes its diagnostics",
              );
              assert.equal(saves, savesBefore, "no save during watcher step");
              assert.equal(
                invocations().length,
                1,
                JSON.stringify(invocations()),
              );
              assert.ok(
                invocations()[0].includes("roles/external/defaults/main.yml"),
              );
              assert.ok(!invocations()[0].endsWith(" ."));
              watchJournal.mark("external sibling rewrite", savedSibling);
              await vscode.workspace.fs.writeFile(
                sibling,
                Buffer.from('value: "{{ sibling\n }}"\n'),
              );
              await waitFor(
                () =>
                  findings(savedSibling).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "external sibling is diagnosed again",
              );
              const jinja = () =>
                findings(savedSibling).some(
                  (d) => diagnosticCode(d) === "jinja-layout",
                );
              const siblingChecks = () =>
                invocations().filter((line) =>
                  line.includes("roles/external/defaults/main.yml"),
                );
              // Each safeguard step writes the sibling while its deliveries
              // are dropped, proves that no check followed, then fires one
              // trigger. Only the safeguard can refresh the sibling.
              const dropSiblingWrite = async (label: string, text: string) => {
                await editor.join();
                await writeFile(log, "");
                dropDelivery = (uri) =>
                  uri.path.endsWith("/roles/external/defaults/main.yml");
                watchJournal.mark(label, savedSibling);
                await vscode.workspace.fs.writeFile(sibling, Buffer.from(text));
                await editor.join();
                assert.deepEqual(invocations(), [], `${label}: no check`);
              };
              try {
                await dropSiblingWrite(
                  "safeguard: dropped sibling write before focus",
                  "value: 1\n",
                );
                assert.ok(jinja(), "a dropped write leaves stale findings");
                regainFocus();
                await waitFor(
                  () => !jinja(),
                  "safeguard: a focus gain refreshes a stale external sibling",
                );
                await editor.join();
                assert.equal(
                  invocations().length,
                  1,
                  "focus re-checks only the changed external sibling: " +
                    JSON.stringify(invocations()),
                );
                assert.equal(siblingChecks().length, 1);
                assert.ok(!invocations()[0].endsWith(" ."));

                await dropSiblingWrite(
                  "safeguard: dropped sibling write before save",
                  'value: "{{ sibling\n }}"\n',
                );
                assert.ok(!jinja(), "a dropped write leaves stale results");
                // Save a workspace document that lies inside the external root.
                const savedText = other.getText();
                watchJournal.mark("safeguard: save inside the root", other.uri);
                await replace(other, savedText + "# saved\n");
                assert.equal(await other.save(), true);
                await waitFor(
                  jinja,
                  "safeguard: a save inside the root refreshes a stale external sibling",
                );
                await editor.join();
                assert.equal(
                  siblingChecks().length,
                  1,
                  JSON.stringify(invocations()),
                );
                assert.ok(!invocations().some((line) => line.endsWith(" .")));
                await replace(other, savedText);
                assert.equal(await other.save(), true);
                await editor.join();

                await writeFile(log, "");
                watchJournal.mark("safeguard: unchanged focus gain");
                regainFocus();
                await editor.join();
                assert.deepEqual(
                  invocations(),
                  [],
                  "a focus gain over unchanged files runs no check",
                );
                assert.ok(jinja());
              } finally {
                dropDelivery = undefined;
              }
              watchJournal.mark("external sibling delete", savedSibling);
              await vscode.workspace.fs.delete(sibling);
              await waitFor(
                () => findings(savedSibling).length === 0,
                "external sibling deletion clears diagnostics",
              );
              assert.equal(
                vscode.workspace.textDocuments.some(
                  (doc) => doc.uri.toString() === sibling.toString(),
                ),
                false,
              );
              const overlap = vscode.Uri.joinPath(roots[1].uri, "overlap.yml");
              await writeFile(log, "");
              watchJournal.mark("nested overlap write", overlap);
              await vscode.workspace.fs.writeFile(
                overlap,
                Buffer.from('value: "{{ overlap\n }}"\n'),
              );
              const savedOverlap = vscode.Uri.file(
                await realpath(overlap.fsPath),
              );
              await waitFor(
                () => findings(savedOverlap).length > 0,
                "known nested marked owner receives its changed-file result",
              );
              await pause(250);
              assert.equal(
                invocations().length,
                1,
                "overlapping source-root watcher echoes must coalesce",
              );
              watchJournal.mark(
                "external sibling alias-content write",
                savedSibling,
              );
              await vscode.workspace.fs.writeFile(
                sibling,
                Buffer.from('value: "{{ alias\n }}"\n'),
              );
              await waitFor(
                () =>
                  findings(savedSibling).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "recreated sibling publishes findings before alias ownership",
              );
              const aliasDirectory = vscode.Uri.joinPath(
                roots[0].uri,
                "external-link",
              );
              await symlink(
                vscode.Uri.joinPath(parent, "roles/external").fsPath,
                aliasDirectory.fsPath,
                process.platform === "win32" ? "junction" : "dir",
              );
              const aliasDocument = await vscode.workspace.openTextDocument(
                vscode.Uri.joinPath(aliasDirectory, "defaults/main.yml"),
              );
              await vscode.window.showTextDocument(aliasDocument, {
                preview: false,
              });
              await editor.check(aliasDocument, true);
              await pause(300);
              await writeFile(log, "");
              await replace(aliasDocument, "value: 1\n");
              assert.equal(await aliasDocument.save(), true);
              await waitFor(
                () =>
                  !findings(aliasDocument.uri).some(
                    (d) => diagnosticCode(d) === "jinja-layout",
                  ),
                "saved alias receives fresh diagnostics",
              );
              await pause(250);
              assert.equal(
                invocations().length,
                1,
                "canonical watcher and saved alias must share one check: " +
                  JSON.stringify(invocations()),
              );
              // Safeguard through a real directory alias: the open alias
              // buffer owns the external sibling, whose native path lies
              // outside the workspace folders. A focus gain neither observes
              // nor re-checks it by either spelling.
              const aliasIdentity = {
                public: aliasDocument.uri.fsPath,
                native: await realpath(aliasDocument.uri.fsPath),
              };
              console.log(
                "SALTBOX_SAFEGUARD_ALIAS " + JSON.stringify(aliasIdentity),
              );
              assert.notEqual(aliasIdentity.public, aliasIdentity.native);
              // Native identities compare as realpath results. A Uri's
              // fsPath renders a Windows drive letter in lower case, so it
              // is not a native spelling.
              assert.equal(
                aliasIdentity.native,
                await realpath(sibling.fsPath),
                "the alias resolves to the external sibling",
              );
              assert.equal(
                vscode.workspace.getWorkspaceFolder(sibling),
                undefined,
              );
              await editor.join();
              await writeFile(log, "");
              contextJournal.length = 0;
              watchJournal.mark("safeguard: focus gain with an open alias");
              regainFocus();
              await editor.join();
              // Any spelling of the sibling counts: drive-letter case, 8.3
              // short names or the alias all resolve to its native path.
              const aliasObservations: string[] = [];
              for (const path of contextJournal)
                if (
                  path === aliasIdentity.public ||
                  (await realpath(path).catch(() => path)) ===
                    aliasIdentity.native
                )
                  aliasObservations.push(path);
              assert.deepEqual(
                aliasObservations,
                [],
                "the sweep observes no file of an open alias buffer",
              );
              assert.deepEqual(invocations(), []);
              watchJournal.mark("parent marker delete", marker);
              await vscode.workspace.fs.delete(marker);
              await waitFor(
                () =>
                  editor
                    .providerDocuments()
                    .every(
                      (doc) =>
                        vscode.workspace
                          .getWorkspaceFolder(doc.uri)
                          ?.uri.toString() !== roots[0].uri.toString(),
                    ),
                "parent root opt-out is observed",
              );
              await pause(150);
              await writeFile(log, "");
              watchJournal.mark(
                "disabled external sibling write",
                savedSibling,
              );
              await vscode.workspace.fs.writeFile(
                sibling,
                Buffer.from('value: "{{ disabled\n }}"\n'),
              );
              await pause(350);
              assert.deepEqual(findings(savedSibling), []);
              assert.equal(
                invocations().length,
                0,
                "disabled external root must stop watching and checking siblings",
              );
              watchJournal.mark("safeguard: focus gain after opt-out");
              regainFocus();
              await editor.join();
              assert.deepEqual(findings(savedSibling), []);
              assert.deepEqual(
                invocations(),
                [],
                "a focus gain must not re-check an opted-out root",
              );
            } finally {
              await config.update(
                "root",
                undefined,
                vscode.ConfigurationTarget.WorkspaceFolder,
              );
              editor.configureRoots();
              await rm(marker.fsPath, { force: true });
              await rm(sibling.fsPath, { force: true });
            }
          },
        );
      } catch (error) {
        failures.record("save-scope cohort body/setup", error);
      } finally {
        held = undefined;
        delete fixtureEnv.SALTBOX_TEST_PROCESS_LOG;
      }
      failures.throwIfAny("save-scope regressions");
    },
  );
}
