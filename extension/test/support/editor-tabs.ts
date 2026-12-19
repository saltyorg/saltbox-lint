import type * as vscode from "vscode";
import { tabDocumentUris } from "../../src/editor.ts";
import { runtimeVscode, type VscodeApi } from "../../src/vscode-runtime.ts";
import { closeTabs } from "./close-tabs.ts";

export async function closeEditorTabs(
  signal: AbortSignal,
  ownedUris?: readonly vscode.Uri[],
  api: VscodeApi = runtimeVscode(),
  log: (line: string) => void = console.log,
): Promise<void> {
  const owned = ownedUris && new Set(ownedUris.map((uri) => uri.toString()));
  const tabs = () =>
    api.window.tabGroups.all.flatMap((group) =>
      group.tabs.filter(
        (tab) =>
          owned === undefined ||
          tabDocumentUris(tab, api).some((uri) => owned.has(uri.toString())),
      ),
    );
  const before = tabs().map((tab) => ({
    viewColumn: tab.group.viewColumn,
    uris: tabDocumentUris(tab, api).map((uri) => uri.toString()),
  }));
  let stage = "start";
  let expected: vscode.TextDocument | undefined;
  let reported = false;
  const observationFailures: unknown[] = [];
  const evidence = () => {
    if (reported) return;
    reported = true;
    try {
      const active = api.window.activeTextEditor?.document;
      console.error(
        "SALTBOX_EDITOR_TAB_CLEANUP " +
          JSON.stringify({
            stage,
            expected: expected && {
              uri: expected.uri.toString(),
              dirty: expected.isDirty,
              closed: expected.isClosed,
            },
            active: active && {
              uri: active.uri.toString(),
              dirty: active.isDirty,
              closed: active.isClosed,
              expectedObject: active === expected,
            },
            tabs: tabs()
              .slice(0, 32)
              .map((tab) => ({
                column: tab.group.viewColumn,
                activeGroup: tab.group.isActive,
                activeTab: tab.isActive,
                dirty: tab.isDirty,
                uris: tabDocumentUris(tab, api).map((uri) => uri.toString()),
              })),
          }),
      );
    } catch (error) {
      observationFailures.push(error);
    }
  };
  signal.addEventListener("abort", evidence, { once: true });
  try {
    await closeTabs<vscode.Tab, vscode.TextDocument>(
      {
        tabs,
        key: (tab) => {
          const input = tab.input;
          const value =
            input instanceof api.TabInputText
              ? ["text", input.uri.toString()]
              : input instanceof api.TabInputTextDiff
                ? [
                    "text-diff",
                    input.original.toString(),
                    input.modified.toString(),
                  ]
                : input instanceof api.TabInputNotebook
                  ? ["notebook", input.notebookType, input.uri.toString()]
                  : input instanceof api.TabInputNotebookDiff
                    ? [
                        "notebook-diff",
                        input.notebookType,
                        input.original.toString(),
                        input.modified.toString(),
                      ]
                    : input instanceof api.TabInputCustom
                      ? ["custom", input.viewType, input.uri.toString()]
                      : input instanceof api.TabInputWebview
                        ? ["webview", input.viewType, tab.label]
                        : input instanceof api.TabInputTerminal
                          ? ["terminal", tab.label]
                          : ["other", tab.label];
          return JSON.stringify([tab.group.viewColumn, ...value]);
        },
        dirtyDocuments: (tab) => {
          const dirty = tabDocumentUris(tab, api).flatMap((uri) => {
            const document = api.workspace.textDocuments.find(
              (source) => source.uri.toString() === uri.toString(),
            );
            return document?.isDirty ? [document] : [];
          });
          if (
            owned !== undefined &&
            dirty.some((document) => !owned.has(document.uri.toString()))
          )
            throw new Error(
              "Owned fixture tab contains another dirty resource",
            );
          return dirty;
        },
        activeDocumentTab: (document) => {
          stage = "await-activation";
          expected = document;
          const tab = api.window.tabGroups.all.find(
            (group) => group.isActive,
          )?.activeTab;
          return tab &&
            api.window.activeTextEditor?.document === document &&
            tabDocumentUris(tab, api).some(
              (uri) => uri.toString() === document.uri.toString(),
            )
            ? tab
            : undefined;
        },
        onChange: (listener) =>
          api.Disposable.from(
            api.window.tabGroups.onDidChangeTabs((event) =>
              listener({ closed: event.closed }),
            ),
            api.window.tabGroups.onDidChangeTabGroups((event) =>
              listener({ closed: event.closed.flatMap((group) => group.tabs) }),
            ),
            api.window.onDidChangeActiveTextEditor(() =>
              listener({ closed: [] }),
            ),
          ),
        showDocument: async (document, tab) => {
          stage = "show-document";
          expected = document;
          const editor = await api.window.showTextDocument(document, {
            viewColumn: tab.group.viewColumn,
            preview: false,
          });
          if (owned !== undefined && !owned.has(editor.document.uri.toString()))
            throw new Error("Tab activation returned an unowned resource");
          stage = "show-returned";
          expected = editor.document;
          return editor.document;
        },
        discardActive: async () => {
          stage = "discard-active";
          await api.commands.executeCommand(
            "workbench.action.revertAndCloseActiveEditor",
          );
          stage = "discard-returned";
        },
        closeClean: async (tab) => {
          stage = "close-clean";
          const closed = await api.window.tabGroups.close(tab, true);
          stage = "close-returned";
          return closed;
        },
      },
      signal,
    );
  } catch (error) {
    evidence();
    if (observationFailures.length)
      throw new AggregateError(
        [error, ...observationFailures],
        "Tab cleanup and failure observation failed",
        { cause: error },
      );
    throw error;
  } finally {
    signal.removeEventListener("abort", evidence);
  }
  if (owned !== undefined) {
    const after = tabs();
    if (after.length)
      throw new Error("Owned fixture tabs remain after closure");
    log(
      "SALTBOX_EDITOR_TABS " +
        JSON.stringify({
          scope: "owned-fixture",
          uris: [...owned].slice(0, 32).map((uri) => uri.slice(0, 2048)),
          before: before.slice(0, 32),
          after: [],
          joined: true,
        }),
    );
  }
}
