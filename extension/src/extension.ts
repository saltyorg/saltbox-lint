import type * as vscode from "vscode";
import * as path from "node:path";
import {
  EditorIntegration,
  tabDocumentUris,
  type EditorAdapters,
} from "./editor.ts";
import { rootMarker } from "./roots.ts";
import { updateProviders, type ProviderRegistration } from "./providers.ts";
import { runtimeVscode } from "./vscode-runtime.ts";

let activeEditor: EditorIntegration | undefined;
let deactivation: Promise<void> | undefined;

export function deactivate(): Promise<void> {
  const editor = activeEditor;
  if (!editor) return deactivation ?? Promise.resolve();
  activeEditor = undefined;
  // Publish the admitted owner before a disposal callback can reenter.
  const cleanup = Promise.resolve().then(async () => {
    let disposalFailed = false;
    let disposalFailure: unknown;
    try {
      editor.dispose();
    } catch (error) {
      disposalFailed = true;
      disposalFailure = error;
    }
    try {
      await editor.join();
    } catch (error) {
      if (disposalFailed)
        throw new AggregateError(
          [disposalFailure, error],
          "Extension disposal and joining failed",
          { cause: disposalFailure },
        );
      throw error;
    } finally {
      if (deactivation === cleanup) deactivation = undefined;
    }
    if (disposalFailed) throw disposalFailure;
  });
  deactivation = cleanup;
  return cleanup;
}

export function activate(
  context: vscode.ExtensionContext,
  adapters: Partial<EditorAdapters> = {},
): void {
  const api = adapters.vscode ?? runtimeVscode();
  if (!api.workspace.isTrusted) return;
  const editor = new EditorIntegration(
    context.asAbsolutePath(
      path.join(
        "bin",
        "saltbox-lint" + (process.platform === "win32" ? ".exe" : ""),
      ),
    ),
    { ...adapters, vscode: api },
  );
  activeEditor = editor;
  const providers = new Map<string, ProviderRegistration>();
  const refreshProviders = () =>
    updateProviders(editor, providers, { vscode: api });
  context.subscriptions.push(
    editor,
    editor.onDidChangeEligibility(refreshProviders),
    new api.Disposable(() => {
      for (const registration of providers.values())
        registration.disposable.dispose();
      providers.clear();
    }),
  );
  context.subscriptions.push(
    api.commands.registerCommand("saltboxLint.explainRule", (id?: string) =>
      editor.explainRule(id),
    ),
    api.commands.registerCommand("saltboxLint.showImpact", () =>
      editor.navigation.impact(),
    ),
    api.commands.registerCommand("saltboxLint.showStatus", () =>
      editor.showStatus(),
    ),
    api.commands.registerCommand("saltboxLint.checkDocument", () => {
      const document = api.window.activeTextEditor?.document;
      return document && editor.check(document, true);
    }),
    api.commands.registerCommand("saltboxLint.checkWorkspace", () =>
      editor.checkWorkspace(),
    ),
    api.commands.registerCommand("saltboxLint.fixAll", (uri?: vscode.Uri) =>
      editor.fixAll(uri),
    ),
    api.commands.registerCommand(
      "saltboxLint.applySharedFix",
      (uri: vscode.Uri, hash: string, id: string, reportId: string) =>
        editor.applyShared(uri, hash, id, reportId),
    ),
    api.window.tabGroups.onDidChangeTabs((event) => {
      for (const tab of event.closed)
        for (const uri of tabDocumentUris(tab, api)) {
          const document = api.workspace.textDocuments.find(
            (doc) => doc.uri.toString() === uri.toString(),
          );
          if (document) editor.close(document);
        }
      for (const tab of event.opened)
        for (const uri of tabDocumentUris(tab, api)) {
          const document = api.workspace.textDocuments.find(
            (doc) => doc.uri.toString() === uri.toString(),
          );
          if (document) editor.open(document);
        }
    }),
    api.workspace.onDidOpenTextDocument((document) => editor.open(document)),
    api.workspace.onDidSaveTextDocument((document) => editor.saved(document)),
    api.workspace.onDidChangeTextDocument((event) => {
      if (event.contentChanges.length) editor.change(event.document);
    }),
    api.workspace.onDidCloseTextDocument((document) => editor.close(document)),
    api.workspace.onDidRenameFiles((event) =>
      editor.refresh(
        event.files
          .filter((file) =>
            [file.oldUri, file.newUri].every(
              (uri) => path.basename(uri.fsPath) !== rootMarker,
            ),
          )
          .flatMap((file) => [file.oldUri, file.newUri]),
      ),
    ),
    api.workspace.onDidChangeWorkspaceFolders((event) => {
      editor.configureRoots();
      editor.refresh(
        [...event.added, ...event.removed].map((folder) => folder.uri),
      );
    }),
    api.workspace.onDidChangeConfiguration((event) => {
      const affected = (api.workspace.workspaceFolders ?? []).filter((folder) =>
        event.affectsConfiguration("saltboxLint.root", folder.uri),
      );
      if (affected.length) editor.configureRoots();
    }),
  );
  for (const document of api.workspace.textDocuments)
    editor.checkBackground(document);
}
