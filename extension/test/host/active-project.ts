import { hostTemporaryDirectory } from "../support/host-temporary.ts";
import { diagnosticCode } from "./diagnostic-code.ts";
import type * as vscode from "vscode";
import { runtimeVscode, type VscodeApi } from "../../src/vscode-runtime.ts";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { rm, writeFile, symlink, readFile, realpath } from "node:fs/promises";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { EditorIntegration, tabDocumentUris } from "../../src/editor.ts";
import { runProcess } from "../../src/process.ts";
import { withTestResources } from "../support/test-resources.ts";
import { ownJoinedResource } from "../support/host-resources.ts";
import { componentUI } from "../support/component-ui.ts";
import { SubcaseFailures } from "../support/subcase-failures.ts";
import { diagnosticSourceFacts } from "../support/diagnostic-source-facts.ts";
import { verifyInstalledProduct } from "./host-preflight.ts";
import {
  reportStartupFailure,
  startupFailureReport,
} from "./startup-failure.ts";
import { waitForCondition } from "../support/wait-for.ts";

export interface ActiveProjectAdapters {
  vscode: VscodeApi;
  env: Readonly<NodeJS.ProcessEnv>;
  now: () => number;
  controllerPath: string;
  tabUris: (tab: vscode.Tab) => readonly vscode.Uri[];
  reportFailure: (error: unknown, capture: () => unknown) => never;
  captureFailure: typeof startupFailureReport;
}

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

export async function runActiveProject(
  parentSignal?: AbortSignal,
  adapters: Partial<ActiveProjectAdapters> = {},
): Promise<void> {
  const api = adapters.vscode ?? runtimeVscode();
  const env = adapters.env ?? process.env;
  const now = adapters.now ?? Date.now;
  const tabUris = adapters.tabUris ?? ((tab) => tabDocumentUris(tab, api));
  const reportFailure = adapters.reportFailure ?? reportStartupFailure;
  const captureFailure = adapters.captureFailure ?? startupFailureReport;
  const findings = (uri: vscode.Uri) =>
    api.languages
      .getDiagnostics(uri)
      .filter((d) => d.source === "saltbox-lint");
  const waitFor = (predicate: () => boolean, message: string) =>
    waitForCondition(predicate, message, {
      timeoutMs: 10000,
      intervalMs: 25,
      vscode: api,
      now,
    });
  async function replace(document: vscode.TextDocument, text: string) {
    const edit = new api.WorkspaceEdit();
    edit.replace(
      document.uri,
      new api.Range(
        document.positionAt(0),
        document.positionAt(document.getText().length),
      ),
      text,
    );
    assert.equal(await api.workspace.applyEdit(edit), true);
  }
  const show = async (document: vscode.TextDocument) =>
    api.window.showTextDocument(
      document.isClosed
        ? await api.workspace.openTextDocument(document.uri)
        : document,
      { preview: false },
    );
  return withTestResources(
    { cleanupTimeoutMs: 5000, operationSignal: parentSignal },
    async (resources) => {
      const roots = api.workspace.workspaceFolders!;
      const config = api.workspace.getConfiguration("saltboxLint");
      const temporary = await hostTemporaryDirectory(
        "saltbox-active-project-",
        env,
      );
      resources.defer("remove active-project fixtures", () =>
        rm(temporary, { recursive: true, force: true }),
      );
      const log = join(temporary, "process.log");
      const fixtureEnv: NodeJS.ProcessEnv = {};
      const filesystem = { readFile, realpath };
      const component = env.SALTBOX_TEST_SAVE_SCOPE === "1";
      if (component) fixtureEnv.SALTBOX_TEST_PROCESS_LOG = log;
      const invocations = () =>
        existsSync(log)
          ? readFileSync(log, "utf8").trim().split("\n").filter(Boolean)
          : [];
      const startupGate = join(temporary, "startup");
      if (component) {
        await writeFile(startupGate, "");
        fixtureEnv.SALTBOX_TEST_PROCESS_GATE = startupGate;
      }
      const editor = component
        ? ownJoinedResource(
            resources,
            "active-project adapter",
            new EditorIntegration(env.SALTBOX_TEST_FIXTURE_PATH!, {
              ...componentUI(resources),
              vscode: api,
              runProcess: (request, signal, observer) =>
                runProcess({ ...request, env: fixtureEnv }, signal, observer),
              readFile: ((...args: Parameters<typeof readFile>) =>
                filesystem.readFile(...args)) as typeof readFile,
            }),
          )
        : undefined;
      const subscriptions: vscode.Disposable[] = [];
      resources.defer("active-project subscriptions", () =>
        subscriptions.forEach((subscription) => subscription.dispose()),
      );
      if (editor)
        subscriptions.push(
          api.workspace.onDidOpenTextDocument((document) =>
            editor.open(document),
          ),
          api.workspace.onDidChangeTextDocument((event) => {
            if (event.contentChanges.length) editor.change(event.document);
          }),
          api.workspace.onDidSaveTextDocument((document) =>
            editor.saved(document),
          ),
          api.workspace.onDidCloseTextDocument((document) =>
            editor.close(document),
          ),
          api.window.tabGroups.onDidChangeTabs((event) => {
            for (const [tabs, operation] of [
              [event.closed, "close"],
              [event.opened, "open"],
            ] as const)
              for (const tab of tabs)
                for (const uri of tabUris(tab)) {
                  const document = api.workspace.textDocuments.find(
                    (doc) => doc.uri.toString() === uri.toString(),
                  );
                  if (document) editor[operation](document);
                }
          }),
          api.workspace.onDidChangeConfiguration((event) => {
            if (event.affectsConfiguration("saltboxLint.root"))
              editor.configureRoots();
          }),
          api.workspace.onDidChangeWorkspaceFolders(() =>
            editor.configureRoots(),
          ),
        );
      else {
        const product = api.extensions.getExtension("saltyorg.saltbox-lint")!;
        assert.ok(product);
        if (env.SALTBOX_TEST_VSIX) {
          assert.equal(
            verifyInstalledProduct(env, {
              id: product.id,
              extensionPath: product.extensionPath,
              version: (product.packageJSON as { version?: unknown }).version,
            }),
            "loaded",
            "active-project test must load the installed product",
          );
          console.log(
            `PASS installed active-project product ${product.id} ${product.packageJSON.version} ${product.extensionPath}`,
          );
        }
        await product.activate();
      }
      const check = async (document: vscode.TextDocument) => {
        if (editor) await editor.check(document, true);
        else {
          await show(document);
          await api.commands.executeCommand("saltboxLint.checkDocument");
        }
      };
      const workspaceCheck = () =>
        editor
          ? editor.checkWorkspace()
          : api.commands.executeCommand("saltboxLint.checkWorkspace");
      const actions = async (document: vscode.TextDocument) => {
        const range = new api.Range(0, 0, document.lineCount, 0);
        const result = editor
          ? editor.actions(document, range)
          : await api.commands.executeCommand<vscode.CodeAction[]>(
              "vscode.executeCodeActionProvider",
              document.uri,
              range,
            );
        return result.filter((action) =>
          action.command?.command.startsWith("saltboxLint."),
        );
      };
      const run = async (name: string, test: () => Promise<void>) => {
        try {
          await test();
          console.log(`PASS ${name}`);
        } catch (error) {
          failures.record(name, error);
          console.error(`FAIL ${name}`, error);
        }
      };
      const uris = roots.map((root) =>
        api.Uri.joinPath(root.uri, "roles/example/defaults/main.yml"),
      );
      const savedUris = await Promise.all(
        uris.map(async (uri) => api.Uri.file(await realpath(uri.fsPath))),
      );
      const closed = api.Uri.joinPath(
        roots[0].uri,
        "roles/example/defaults/closed.yml",
      );
      const related = api.Uri.joinPath(
        roots[0].uri,
        "roles/example/defaults/related.yml",
      );
      const savedClosed = api.Uri.file(await realpath(closed.fsPath));
      const savedOverviewSecond = api.Uri.file(
        await realpath(
          api.Uri.joinPath(roots[1].uri, "roles/example/defaults/saved.yml")
            .fsPath,
        ),
      );
      const other = api.languages.createDiagnosticCollection(
        "active-project-control",
      );
      resources.defer("control diagnostics", () => other.dispose());
      const failures = new SubcaseFailures();
      try {
        if (editor) {
          await waitFor(
            () => existsSync(startupGate + ".ready"),
            "initial full scan is held before publishing",
          );
          assert.notEqual(
            api.window.activeTextEditor?.document.uri.scheme,
            "file",
          );
          assert.ok(invocations()[0].endsWith(" ."));
          assert.equal(findings(savedUris[0]).length, 0);
          delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
          editor.refresh([
            api.Uri.joinPath(roots[0].uri, "roles/example/defaults/saved.yml"),
          ]);
          await rm(startupGate);
        }
        try {
          await waitFor(
            () => savedUris.every((uri) => findings(uri).length > 0),
            "startup without file context shows both cached projects",
          );
        } catch (error) {
          reportFailure(error, () => ({
            ...captureFailure(
              api,
              roots,
              uris,
              tabUris,
              adapters.controllerPath ??
                (typeof __filename === "string" ? __filename : ""),
              component ? env.SALTBOX_TEST_FIXTURE_PATH : undefined,
            ),
            sourceFacts: diagnosticSourceFacts(api, roots, uris),
          }));
        }
        assert.equal(
          config.inspect<boolean>("activeProjectOnly")?.defaultValue,
          true,
        );
        assert.equal(
          config.inspect<boolean>("activeProjectOnly")?.workspaceValue,
          undefined,
        );
        console.log(
          "PASS actual default-on startup overview before a file is selected",
        );
        if (editor) {
          await rm(startupGate + ".ready");
          await writeFile(startupGate, "");
          fixtureEnv.SALTBOX_TEST_PROCESS_GATE = startupGate;
          editor.refresh([roots[0].uri]);
          await waitFor(
            () => existsSync(startupGate + ".ready"),
            "refreshed full scan is held before publishing",
          );
          assert.equal(findings(savedUris[0]).length, 0);
          delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
          // This file's fingerprint is unchanged from the first selected check.
          // Even an echo that needs no selected check must retain full coverage.
          editor.refresh([
            api.Uri.joinPath(roots[0].uri, "roles/example/defaults/saved.yml"),
          ]);
          await rm(startupGate);
          await waitFor(
            () => savedUris.every((uri) => findings(uri).length > 0),
            "unchanged file event cannot strand refreshed full coverage",
          );
          console.log(
            "PASS selected events preserve initial and refreshed full scans",
          );
          const originalRead = filesystem.readFile;
          const filename = await filesystem.realpath(uris[0].fsPath);
          let failedReads = 0;
          filesystem.readFile = function (
            this: unknown,
            ...args: Parameters<typeof originalRead>
          ) {
            if (String(args[0]) === filename) {
              failedReads++;
              return Promise.reject(new Error("test full-scan read failure"));
            }
            return Reflect.apply(originalRead, this, args);
          } as typeof originalRead;
          try {
            editor.refresh([roots[0].uri]);
            await waitFor(
              () => failedReads > 0,
              "full scan reaches failed source read",
            );
            const count = invocations().length;
            await pause(250);
            assert.equal(
              failedReads,
              1,
              "failed full scan must not retry itself",
            );
            assert.equal(
              invocations().length,
              count,
              "failed scan must stay idle",
            );
            assert.equal(findings(savedUris[0]).length, 0);
          } finally {
            filesystem.readFile = originalRead;
          }
          editor.refresh([
            api.Uri.joinPath(roots[0].uri, "roles/example/defaults/saved.yml"),
          ]);
          await waitFor(
            () => savedUris.every((uri) => findings(uri).length > 0),
            "later event restores full coverage after a failed scan",
          );
          console.log(
            "PASS failed full scans retain coverage intent without retries",
          );
        }
        const first = await api.workspace.openTextDocument(uris[0]);
        const second = await api.workspace.openTextDocument(uris[1]);
        const readme = await api.workspace.openTextDocument(
          api.Uri.joinPath(roots[0].uri, "README.md"),
        );
        const relatedDocument = await api.workspace.openTextDocument(related);
        await show(readme);
        await show(second);
        await show(relatedDocument);
        await show(first);
        await check(first);
        await check(second);
        await check(relatedDocument);
        await show(first);
        await pause(400);
        const control = new api.Diagnostic(
          new api.Range(0, 0, 0, 1),
          "other extension",
        );
        control.source = "active-project-control";
        other.set(second.uri, [control]);
        await run(
          "active project and same-project Markdown switch reuse cached diagnostics",
          async () => {
            await waitFor(
              () =>
                findings(first.uri).length > 0 &&
                findings(second.uri).length === 0,
              "default filter hides second project",
            );
            const before = findings(first.uri);
            const beforeActions = await actions(first);
            const count = invocations().length;
            await show(readme);
            await waitFor(
              () => findings(first.uri).length > 0,
              "Markdown selects its project",
            );
            await show(second);
            await waitFor(
              () =>
                findings(first.uri).length === 0 &&
                findings(second.uri).length > 0,
              "second project selected",
            );
            await show(first);
            await waitFor(
              () =>
                findings(first.uri).length > 0 &&
                findings(second.uri).length === 0,
              "first cached project restored",
            );
            assert.deepEqual(findings(first.uri), before);
            assert.deepEqual(
              await actions(first),
              beforeActions,
              "display switching preserves current report authority",
            );
            await config.update(
              "activeProjectOnly",
              false,
              api.ConfigurationTarget.Workspace,
            );
            await waitFor(
              () => uris.every((uri) => findings(uri).length > 0),
              "disabled filter restores all projects",
            );
            await config.update(
              "activeProjectOnly",
              undefined,
              api.ConfigurationTarget.Workspace,
            );
            await waitFor(
              () => findings(second.uri).length === 0,
              "default filter reapplied",
            );
            await pause(250);
            if (component)
              assert.equal(
                invocations().length,
                count,
                "editor and display-setting switches must not invoke CLI",
              );
            assert.ok(
              api.languages
                .getDiagnostics(second.uri)
                .some((d) => d.source === "active-project-control"),
            );
          },
        );
        await run(
          "non-file editor and undefined editor retain last project",
          async () => {
            await show(second);
            await waitFor(
              () => findings(second.uri).length > 0,
              "second selected before panel focus",
            );
            await api.commands.executeCommand(
              "workbench.action.closeOtherEditors",
            );
            const scratch = await api.workspace.openTextDocument({
              content: "scratch",
            });
            await show(scratch);
            assert.ok(findings(second.uri).length > 0);
            assert.equal(findings(first.uri).length, 0);
            await api.commands.executeCommand(
              "workbench.action.closeActiveEditor",
            );
            await api.commands.executeCommand(
              "workbench.action.closeActiveEditor",
            );
            await waitFor(
              () => !api.window.activeTextEditor,
              "all editors closed",
            );
            // Closed-buffer findings are revoked; untouched saved findings still establish scope.
            await workspaceCheck();
            await waitFor(
              () =>
                findings(savedOverviewSecond).length > 0 &&
                findings(savedClosed).length === 0,
              "undefined editor retains second project after a saved scan",
            );
          },
        );
        // Reopening through a new document after close also exercises cached lifetime boundaries.
        const a = await api.workspace.openTextDocument(uris[0]);
        const b = await api.workspace.openTextDocument(uris[1]);
        await show(a);
        await check(a);
        await show(b);
        await check(b);
        await run(
          "hidden edits revoke old fixes while retaining diagnostic text",
          async () => {
            await show(a);
            const before = findings(a.uri);
            const stale = (await actions(a)).find(
              (action) =>
                action.command?.command === "saltboxLint.applySharedFix",
            )!.command!;
            await show(b);
            await replace(a, "value: 1\n");
            await show(a);
            await waitFor(
              () => findings(a.uri).length > 0,
              "retained dirty findings restored",
            );
            assert.deepEqual(findings(a.uri), before);
            assert.deepEqual(await actions(a), []);
            if (editor) {
              const [uri, hash, id, report] = stale.arguments!;
              await editor.applyShared(uri, hash, id, report);
            } else
              await api.commands.executeCommand(
                stale.command,
                ...(stale.arguments ?? []),
              );
            assert.equal(a.getText(), "value: 1\n");
          },
        );
        await run(
          "related locations invalidated while hidden stay invalidated",
          async () => {
            const doc = await api.workspace.openTextDocument(related);
            await show(doc);
            await check(doc);
            assert.ok(
              findings(doc.uri).some((d) => d.relatedInformation?.length),
            );
            await show(b);
            await replace(doc, doc.getText() + "# unsaved\n");
            await show(doc);
            await waitFor(
              () => findings(doc.uri).length > 0,
              "hidden related diagnostic restored",
            );
            assert.ok(
              findings(doc.uri).every((d) => !d.relatedInformation?.length),
              "hidden document cache must strip stale related locations",
            );
          },
        );
        await run(
          "hidden saved related locations and closed tabs cannot resurrect stale cache",
          async () => {
            await show(b);
            const relatedClosed = api.Uri.joinPath(
              roots[0].uri,
              "roles/example/defaults/related-closed.yml",
            );
            const savedRelatedClosed = api.Uri.file(
              await realpath(relatedClosed.fsPath),
            );
            await replace(b, b.getText() + "# unsaved\n");
            await show(readme);
            await waitFor(
              () => findings(savedRelatedClosed).length > 0,
              "saved related findings restored",
            );
            assert.ok(
              findings(savedRelatedClosed).every(
                (d) => !d.relatedInformation?.length,
              ),
              "hidden saved cache must strip stale related locations",
            );
            const doc = await api.workspace.openTextDocument(closed);
            await show(doc);
            await check(doc);
            assert.ok(findings(doc.uri).length > 0);
            await api.commands.executeCommand(
              "workbench.action.closeActiveEditor",
            );
            await waitFor(
              () => findings(doc.uri).length === 0,
              "closed tab is cleared",
            );
            await show(b);
            await show(readme);
            await pause(100);
            assert.equal(
              findings(doc.uri).length,
              0,
              "display repaint must not restore a closed tab's saved cache",
            );
          },
        );
        if (editor)
          await run(
            "late hidden save and closed-file results update cache without publishing",
            async () => {
              const late = await api.workspace.openTextDocument(
                api.Uri.joinPath(roots[0].uri, "late.yml"),
              );
              await show(late);
              await check(late);
              const gate = join(temporary, "pending");
              await replace(late, 'value: "{{ changed\n }}"\n');
              const beforeSave = invocations().length;
              await writeFile(gate, "");
              fixtureEnv.SALTBOX_TEST_PROCESS_GATE = gate;
              try {
                assert.equal(await late.save(), true);
                await waitFor(
                  () => existsSync(gate + ".ready"),
                  "real saved CLI result is pending",
                );
                await show(b);
                delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
                await rm(gate);
                await waitFor(
                  () =>
                    editor.actions(late, new api.Range(0, 0, late.lineCount, 0))
                      .length > 0,
                  "late hidden result accepted",
                );
                assert.equal(
                  invocations().length,
                  beforeSave + 1,
                  "the isolated save must check only its primary",
                );
                assert.equal(findings(late.uri).length, 0);
                const count = invocations().length;
                await show(late);
                await waitFor(
                  () =>
                    findings(late.uri).some(
                      (d) => diagnosticCode(d) === "jinja-layout",
                    ),
                  "late cached result restored",
                );
                await pause(150);
                assert.equal(
                  invocations().length,
                  count,
                  "restoring cached findings must not invoke CLI",
                );
              } finally {
                delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
                await rm(gate, { force: true });
              }
              const closed = api.Uri.joinPath(roots[0].uri, "hidden-new.yml");
              await show(b);
              await api.workspace.fs.writeFile(
                closed,
                Buffer.from('value: "{{ new\n }}"\n'),
              );
              const savedNew = api.Uri.file(await realpath(closed.fsPath));
              await pause(600);
              assert.equal(findings(savedNew).length, 0);
              await show(readme);
              await waitFor(
                () => findings(savedNew).length > 0,
                "new hidden closed-file result cached",
              );
              await show(b);
              await api.workspace.fs.delete(closed);
              await pause(600);
              await show(readme);
              assert.equal(
                findings(savedNew).length,
                0,
                "hidden deletion revokes saved cache",
              );
            },
          );
        if (editor)
          await run(
            "saved rendering cannot commit related locations invalidated while hidden",
            async () => {
              const originalRead = filesystem.readFile;
              const rendered = api.Uri.joinPath(
                roots[0].uri,
                "roles/example/defaults/a-related.yml",
              );
              const sentinel = api.Uri.joinPath(
                roots[0].uri,
                "roles/example/defaults/z-gate.yml",
              );
              const renderedFilename = await filesystem.realpath(
                rendered.fsPath,
              );
              const savedRendered = api.Uri.file(renderedFilename);
              const sentinelFilename = await filesystem.realpath(
                sentinel.fsPath,
              );
              let renderedReads = 0;
              let held = false;
              let release!: () => void;
              const gate = new Promise<void>((resolve) => {
                release = resolve;
              });
              // Delay one actual disk read after the earlier entry and its related source
              // were rendered. All bytes still come from the real filesystem and CLI.
              filesystem.readFile = (async (
                ...args: Parameters<typeof originalRead>
              ) => {
                const result = await originalRead(...args);
                if (String(args[0]) === renderedFilename) renderedReads++;
                if (String(args[0]) === sentinelFilename && !held) {
                  held = true;
                  await gate;
                }
                return result;
              }) as typeof originalRead;
              await show(b);
              const scan = resources.operation("held hidden scan", () =>
                editor.checkWorkspace(),
              );
              try {
                await waitFor(
                  () => held,
                  "saved scan held after earlier related rendering",
                );
                assert.ok(
                  renderedReads >= 2,
                  "primary and related bytes were already read",
                );
                await replace(
                  b,
                  b.getText() + "# changed during saved rendering\n",
                );
                release();
                await scan;
                assert.equal(
                  findings(savedRendered).length,
                  0,
                  "late hidden scan stays hidden",
                );
                await show(readme);
                await waitFor(
                  () => findings(savedRendered).length > 0,
                  "rendered cached findings restored",
                );
                assert.ok(
                  findings(savedRendered).every(
                    (d) => !d.relatedInformation?.length,
                  ),
                  "in-flight saved cache must strip invalidated related locations",
                );
              } finally {
                filesystem.readFile = originalRead;
                release();
                await scan;
              }
            },
          );
        await run(
          "external roots, aliases and known unmarked owners use existing project ownership",
          async () => {
            const parent = api.Uri.joinPath(roots[0].uri, "..");
            assert.equal(
              spawnSync("git", ["init", "-q", parent.fsPath]).status,
              0,
            );
            await api.workspace.fs.writeFile(
              api.Uri.joinPath(parent, ".saltbox-lint"),
              new Uint8Array(),
            );
            const externalDirectory = api.Uri.joinPath(parent, "external");
            await api.workspace.fs.createDirectory(externalDirectory);
            const external = api.Uri.joinPath(externalDirectory, "README.md");
            await api.workspace.fs.writeFile(
              external,
              Buffer.from("external project context\n"),
            );
            const rootConfig = api.workspace.getConfiguration(
              "saltboxLint",
              roots[0].uri,
            );
            await rootConfig.update(
              "root",
              "..",
              api.ConfigurationTarget.WorkspaceFolder,
            );
            const externalDoc = await api.workspace.openTextDocument(
              api.Uri.file(await realpath(external.fsPath)),
            );
            assert.equal(
              api.workspace.getWorkspaceFolder(externalDoc.uri),
              undefined,
              "canonical external context has no known workspace owner",
            );
            console.log(
              "SALTBOX_OWNERLESS_CONTEXT " +
                JSON.stringify({
                  publicSourceURI: external.toString().slice(0, 2048),
                  actualModelURI: externalDoc.uri.toString().slice(0, 2048),
                  nativeOwner: (await realpath(externalDoc.uri.fsPath)).slice(
                    0,
                    2048,
                  ),
                  contract:
                    "ownerless canonical file selects containing source root",
                }),
            );
            await show(externalDoc);
            await waitFor(
              () =>
                findings(related).length > 0 && findings(b.uri).length === 0,
              "ownerless external Markdown selects containing source root",
            );
            const alias = api.Uri.joinPath(roots[0].uri, "external-alias");
            await symlink(
              externalDirectory.fsPath,
              alias.fsPath,
              process.platform === "win32" ? "junction" : "dir",
            );
            await show(
              await api.workspace.openTextDocument(
                api.Uri.joinPath(alias, "README.md"),
              ),
            );
            assert.ok(findings(related).length > 0);
            // VS Code does not guarantee watcher delivery: its file watcher
            // process can crash and restart, dropping events in the gap. These
            // ownership checks acknowledge each marker change through the
            // documented manual refresh; the markers profile owns the
            // watcher-only marker transitions.
            await api.workspace.fs.delete(
              api.Uri.joinPath(roots[1].uri, ".saltbox-lint"),
            );
            const unmarked = await api.workspace.openTextDocument(
              api.Uri.joinPath(roots[1].uri, "README.md"),
            );
            await show(unmarked);
            await check(unmarked);
            await waitFor(
              () =>
                api.languages
                  .getDiagnostics()
                  .every(([, ds]) =>
                    ds.every((d) => d.source !== "saltbox-lint"),
                  ),
              "known unmarked workspace owner overrides encompassing marked source root",
            );
            await show(externalDoc);
            await waitFor(
              () => findings(related).length > 0,
              "external owner restored",
            );
            await api.workspace.fs.delete(
              api.Uri.joinPath(parent, ".saltbox-lint"),
            );
            // The active external file has no workspace folder, so a document
            // check cannot refresh its owner. Both roots are now unmarked, so
            // the workspace command only refreshes their markers.
            await workspaceCheck();
            await waitFor(
              () => findings(related).length === 0,
              "external root opt-out clears cached findings",
            );
            await show(unmarked);
            await show(externalDoc);
            await config.update(
              "activeProjectOnly",
              false,
              api.ConfigurationTarget.Workspace,
            );
            assert.equal(
              findings(related).length,
              0,
              "display toggle cannot restore opted-out cache",
            );
            await config.update(
              "activeProjectOnly",
              undefined,
              api.ConfigurationTarget.Workspace,
            );
            await api.workspace.fs.writeFile(
              api.Uri.joinPath(roots[1].uri, ".saltbox-lint"),
              new Uint8Array(),
            );
            await show(b);
            await check(b);
            await waitFor(
              () => findings(b.uri).length > 0,
              "re-enabled project has fresh findings",
            );
            assert.equal(api.workspace.updateWorkspaceFolders(1, 1), true);
            await waitFor(
              () =>
                api.workspace.workspaceFolders?.length === 1 &&
                findings(b.uri).length === 0,
              "removed active project cannot retain findings",
            );
            await show(externalDoc);
            await show(b);
            assert.equal(findings(b.uri).length, 0);
          },
        );
      } catch (error) {
        failures.record("active-project cohort body/setup", error);
      } finally {
        delete fixtureEnv.SALTBOX_TEST_PROCESS_GATE;
        delete fixtureEnv.SALTBOX_TEST_PROCESS_LOG;
      }
      failures.throwIfAny("active-project regressions");
    },
  );
}
