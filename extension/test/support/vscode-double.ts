import { isAbsolute, relative, sep } from "node:path";
import type * as vscode from "vscode";
import type { VscodeApi } from "../../src/vscode-runtime.ts";

export class MockDisposable implements vscode.Disposable {
  private readonly release: () => void;
  constructor(release = () => {}) {
    this.release = release;
  }
  dispose(): void {
    this.release();
  }
  static from(...items: { dispose(): unknown }[]): MockDisposable {
    return new MockDisposable(() => {
      for (const item of items) item.dispose();
    });
  }
}

export class MockEmitter<T> implements vscode.Disposable {
  private readonly listeners = new Set<(value: T) => unknown>();
  readonly event = (listener: (value: T) => unknown): MockDisposable => {
    this.listeners.add(listener);
    return new MockDisposable(() => this.listeners.delete(listener));
  };
  fire(value: T): void {
    for (const listener of this.listeners) listener(value);
  }
  dispose(): void {
    this.listeners.clear();
  }
}

export class MockUri {
  readonly fsPath: string;
  readonly scheme: string;
  readonly path: string;
  constructor(fsPath: string, scheme = "file") {
    this.fsPath = fsPath;
    this.scheme = scheme;
    this.path = fsPath.replaceAll("\\", "/");
  }
  toString(): string {
    return `${this.scheme}://${this.fsPath}`;
  }
  static file(filename: string): MockUri {
    return new MockUri(filename);
  }
  static parse(value: string): MockUri {
    return new MockUri(value.replace(/^file:\/\//, ""));
  }
  static from(value: { scheme: string; path: string }): MockUri {
    return new MockUri(value.path, value.scheme);
  }
}

export function mockUri(filename: string): vscode.Uri {
  return MockUri.file(filename) as unknown as vscode.Uri;
}

export class MockPosition {
  readonly line: number;
  readonly character: number;
  constructor(line: number, character: number) {
    this.line = line;
    this.character = character;
  }
}

export class MockRange {
  readonly start: MockPosition;
  readonly end: MockPosition;
  constructor(
    a: number | MockPosition,
    b: number | MockPosition,
    c?: number,
    d?: number,
  ) {
    this.start = typeof a === "number" ? new MockPosition(a, b as number) : a;
    this.end = typeof b === "number" ? new MockPosition(c!, d!) : b;
  }
  intersection(other: MockRange): MockRange | undefined {
    const start =
      this.start.line > other.start.line ||
      (this.start.line === other.start.line &&
        this.start.character >= other.start.character)
        ? this.start
        : other.start;
    const end =
      this.end.line < other.end.line ||
      (this.end.line === other.end.line &&
        this.end.character <= other.end.character)
        ? this.end
        : other.end;
    if (
      start.line > end.line ||
      (start.line === end.line && start.character > end.character)
    )
      return undefined;
    return new MockRange(start, end);
  }
}

export class MockLocation {
  readonly uri: vscode.Uri;
  readonly range: MockRange;
  constructor(uri: vscode.Uri, range: MockRange) {
    this.uri = uri;
    this.range = range;
  }
}

export class MockDiagnostic {
  readonly range: MockRange;
  readonly message: string;
  readonly severity: number;
  source?: string;
  code?: unknown;
  relatedInformation?: unknown[];
  constructor(range: MockRange, message: string, severity: number) {
    this.range = range;
    this.message = message;
    this.severity = severity;
  }
}

export class MockDiagnosticRelatedInformation {
  readonly location: MockLocation;
  readonly message: string;
  constructor(location: MockLocation, message: string) {
    this.location = location;
    this.message = message;
  }
}

export class MockMarkdownString {
  value = "";
  isTrusted?: boolean;
  supportHtml?: boolean;
  appendText(text: string): this {
    this.value += text;
    return this;
  }
  appendMarkdown(text: string): this {
    this.value += text;
    return this;
  }
}

export class MockHover {
  readonly contents: MockMarkdownString;
  readonly range?: MockRange;
  constructor(contents: MockMarkdownString, range?: MockRange) {
    this.contents = contents;
    this.range = range;
  }
}

export class MockCompletionItem {
  readonly label: string;
  readonly kind?: number;
  detail?: string;
  documentation?: string;
  textEdit?: vscode.TextEdit;
  constructor(label: string, kind?: number) {
    this.label = label;
    this.kind = kind;
  }
}

export class MockWorkspaceEdit {
  readonly entries = new Map<vscode.Uri, vscode.TextEdit[]>();
  set(uri: vscode.Uri, edits: vscode.TextEdit[]): void {
    this.entries.set(uri, edits);
  }
}

export class MockCodeAction {
  readonly title: string;
  readonly kind?: unknown;
  diagnostics?: vscode.Diagnostic[];
  command?: vscode.Command;
  constructor(title: string, kind?: unknown) {
    this.title = title;
    this.kind = kind;
  }
}

export class MockRelativePattern {
  readonly baseUri: vscode.Uri;
  readonly pattern: string;
  constructor(baseUri: vscode.Uri, pattern: string) {
    this.baseUri = baseUri;
    this.pattern = pattern;
  }
}

export interface VscodeHostDoubleOptions {
  folders?: vscode.WorkspaceFolder[];
  documents?: vscode.TextDocument[];
  trusted?: boolean;
  settings?: Record<string, unknown>;
  onApplyEdit?: (edit: MockWorkspaceEdit) => Promise<boolean> | boolean;
  onShowErrorMessage?: (message: string) => Promise<unknown> | void;
  onWatcherCreated?: (pattern: MockRelativePattern) => {
    dispose?(): void;
    onDidCreate?: (listener: (uri: vscode.Uri) => void) => vscode.Disposable;
    onDidChange?: (listener: (uri: vscode.Uri) => void) => vscode.Disposable;
    onDidDelete?: (listener: (uri: vscode.Uri) => void) => vscode.Disposable;
  };
  onSetDiagnostics?: (
    uri: vscode.Uri,
    entries: readonly vscode.Diagnostic[],
  ) => void;
  onDeleteDiagnostics?: (uri: vscode.Uri) => void;
}

export function createVscodeHostDouble(options: VscodeHostDoubleOptions = {}) {
  let folders = options.folders ?? [];
  const documents = options.documents ?? [];
  let trusted = options.trusted ?? true;
  const settings = new Map<string, unknown>(
    Object.entries(options.settings ?? {}),
  );
  const diagnostics = new Map<string, readonly vscode.Diagnostic[]>();
  const outputLines: string[] = [];
  const errorNotices: string[] = [];
  const activeChanged = new MockEmitter<vscode.TextEditor | undefined>();
  const configChanged = new MockEmitter<vscode.ConfigurationChangeEvent>();
  const windowStateChanged = new MockEmitter<vscode.WindowState>();
  const fileWatchers: {
    pattern: MockRelativePattern;
    created: MockEmitter<vscode.Uri>;
    changed: MockEmitter<vscode.Uri>;
    deleted: MockEmitter<vscode.Uri>;
    disposed: boolean;
  }[] = [];

  const noop = () => new MockDisposable();
  const findFolder = (uri: vscode.Uri) =>
    folders
      .filter((candidate) => {
        const rel = relative(candidate.uri.fsPath, uri.fsPath);
        return rel !== ".." && !rel.startsWith(`..${sep}`) && !isAbsolute(rel);
      })
      .sort((a, b) => b.uri.fsPath.length - a.uri.fsPath.length)[0];

  const api = {
    Uri: MockUri,
    Position: MockPosition,
    Range: MockRange,
    Location: MockLocation,
    Diagnostic: MockDiagnostic,
    DiagnosticRelatedInformation: MockDiagnosticRelatedInformation,
    DiagnosticSeverity: { Error: 0, Warning: 1, Information: 2, Hint: 3 },
    MarkdownString: MockMarkdownString,
    Hover: MockHover,
    CompletionItem: MockCompletionItem,
    CompletionItemKind: { Variable: 5 },
    WorkspaceEdit: MockWorkspaceEdit,
    CodeAction: MockCodeAction,
    CodeActionKind: { QuickFix: {}, SourceFixAll: { append: () => ({}) } },
    TextEdit: {
      replace: (range: MockRange, newText: string) => ({ range, newText }),
    },
    Disposable: MockDisposable,
    EventEmitter: MockEmitter,
    RelativePattern: MockRelativePattern,
    StatusBarAlignment: { Left: 1 },
    ViewColumn: { Beside: 2 },
    TabInputText: class {
      readonly uri: vscode.Uri;
      constructor(uri: vscode.Uri) {
        this.uri = uri;
      }
    },
    TabInputTextDiff: class {
      readonly original: vscode.Uri;
      readonly modified: vscode.Uri;
      constructor(original: vscode.Uri, modified: vscode.Uri) {
        this.original = original;
        this.modified = modified;
      }
    },
    workspace: {
      get isTrusted() {
        return trusted;
      },
      set isTrusted(value: boolean) {
        trusted = value;
      },
      get workspaceFolders() {
        return folders;
      },
      set workspaceFolders(value: vscode.WorkspaceFolder[]) {
        folders = value;
      },
      textDocuments: documents,
      getWorkspaceFolder: findFolder,
      getConfiguration: () => ({
        get: (key: string, fallback: unknown) =>
          settings.has(key) ? settings.get(key) : fallback,
      }),
      createFileSystemWatcher: (pattern: MockRelativePattern) => {
        const custom = options.onWatcherCreated?.(pattern);
        const created = new MockEmitter<vscode.Uri>();
        const changed = new MockEmitter<vscode.Uri>();
        const deleted = new MockEmitter<vscode.Uri>();
        const record = {
          pattern,
          created,
          changed,
          deleted,
          disposed: false,
        };
        fileWatchers.push(record);
        return {
          dispose() {
            record.disposed = true;
            created.dispose();
            changed.dispose();
            deleted.dispose();
            custom?.dispose?.();
          },
          onDidCreate: custom?.onDidCreate ?? created.event,
          onDidChange: custom?.onDidChange ?? changed.event,
          onDidDelete: custom?.onDidDelete ?? deleted.event,
        };
      },
      registerTextDocumentContentProvider: noop,
      openTextDocument: async (uri: vscode.Uri) => ({ uri }),
      onDidChangeConfiguration: configChanged.event,
      applyEdit: async (edit: MockWorkspaceEdit) =>
        options.onApplyEdit ? Boolean(await options.onApplyEdit(edit)) : true,
    },
    languages: {
      registerHoverProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerHoverProvider"],
      registerCodeActionsProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerCodeActionsProvider"],
      registerDefinitionProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerDefinitionProvider"],
      registerReferenceProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerReferenceProvider"],
      registerCompletionItemProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerCompletionItemProvider"],
      registerDocumentFormattingEditProvider: ((..._args: unknown[]) =>
        new MockDisposable()) as unknown as VscodeApi["languages"]["registerDocumentFormattingEditProvider"],
      createDiagnosticCollection: () => ({
        set(uri: vscode.Uri, entries: readonly vscode.Diagnostic[]) {
          diagnostics.set(uri.toString(), entries);
          options.onSetDiagnostics?.(uri, entries);
        },
        delete(uri: vscode.Uri) {
          diagnostics.delete(uri.toString());
          options.onDeleteDiagnostics?.(uri);
        },
        clear() {
          diagnostics.clear();
        },
        dispose() {
          diagnostics.clear();
        },
        forEach() {},
      }),
    },
    window: {
      tabGroups: { all: [] as vscode.TabGroup[] },
      activeTextEditor: undefined as vscode.TextEditor | undefined,
      onDidChangeActiveTextEditor: activeChanged.event,
      state: { focused: true, active: true },
      onDidChangeWindowState: windowStateChanged.event,
      createStatusBarItem: () => ({
        text: "",
        command: "",
        show() {},
        hide() {},
        dispose() {},
      }),
      createOutputChannel: () => ({
        appendLine: (line: string) => outputLines.push(line),
        dispose() {},
      }),
      showErrorMessage: async (message: string) => {
        errorNotices.push(message);
        await options.onShowErrorMessage?.(message);
      },
      showTextDocument: async () => undefined,
      setStatusBarMessage: () => new MockDisposable(),
    },
    commands: {
      executeCommand: async () => undefined,
    },
  };

  return {
    api: api as unknown as VscodeApi,
    raw: api,
    diagnostics,
    outputLines,
    errorNotices,
    fileWatchers,
    settings,
    setTrusted(value: boolean) {
      trusted = value;
    },
    setFolders(next: vscode.WorkspaceFolder[]) {
      folders = next;
    },
    fireConfiguration(section: string) {
      configChanged.fire({
        affectsConfiguration: (name: string) =>
          name === section || section.startsWith(`${name}.`),
      });
    },
    dispose() {
      activeChanged.dispose();
      configChanged.dispose();
      windowStateChanged.dispose();
    },
  };
}
