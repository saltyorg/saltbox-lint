import type * as vscode from "vscode";
import * as path from "node:path";
import { createHash, randomUUID } from "node:crypto";
import { isUtf8 } from "node:buffer";
import { readFile, lstat } from "node:fs/promises";
import { openSync, readSync, closeSync, fstatSync } from "node:fs";
import {
  identify,
  identifyNow,
  resolveSource,
  templatePath,
  unavailableSource,
} from "./identity.ts";
import { SnapshotIndex, hash, type Position } from "./protocol.ts";
import { range } from "./diagnostics.ts";
import {
  sourceCurrent,
  sourceCurrentNow,
  fileFingerprint,
  observationFingerprint,
  type ObservedSource,
  type OriginFileAdapters,
} from "./observations.ts";
import type {
  QueryLocation,
  QueryOperation,
  QueryReport,
} from "./navigation-protocol.ts";
import { runtimeVscode, type VscodeApi } from "./vscode-runtime.ts";

export interface NavigationAnswer {
  report: QueryReport;
  locations: Map<QueryLocation, vscode.Location>;
  sourceIndex: SnapshotIndex;
  targetsCurrent: () => Promise<boolean>;
  targetsCurrentNow: () => boolean;
}
export interface NavigationAdapters {
  readFile: typeof readFile;
  vscode: VscodeApi;
  files: OriginFileAdapters;
}

// Source bytes and original coordinates are checked together. Dirty dependency
// buffers cannot supply a saved declaration location; the primary overlay can.
export function queryRange(
  location: QueryLocation,
  source: string,
  index: SnapshotIndex,
  api: VscodeApi = runtimeVscode(),
): vscode.Range {
  const mapped = index.span(location.span);
  const start = index.position({
    line: location.line,
    column: location.column,
  });
  if (
    start.line !== mapped.start.line ||
    start.character !== mapped.start.character ||
    Buffer.from(source)
      .subarray(location.span.start, location.span.end)
      .toString("utf8") !== location.text
  )
    throw new Error("Query location does not match its captured source");
  return range(mapped, api);
}

export async function validateNavigation(
  report: QueryReport,
  text: string,
  index: SnapshotIndex,
  uri: vscode.Uri,
  overlayPaths: ReadonlySet<string> = new Set(),
  aliases: ReadonlyMap<string, ObservedSource> = new Map(),
  observations: ReadonlyMap<string, ObservedSource> = new Map(),
  adapters: Partial<NavigationAdapters> = {},
): Promise<NavigationAnswer | undefined> {
  const api = adapters.vscode ?? runtimeVscode();
  const files = adapters.files;
  const readSource = adapters.readFile ?? files?.readFile ?? readFile;
  const readLstat = files?.lstat ?? lstat;
  const snapshots = new Map<
    string,
    { text: string; index: SnapshotIndex; uri: vscode.Uri }
  >();
  snapshots.set(report.path, { text, index, uri });
  const usedTargets = new Map<
    string,
    { observation: ObservedSource; digest: string; overlay: boolean }
  >();
  const buffersCurrent = async () => {
    for (const document of api.workspace.textDocuments) {
      if (document.isClosed || document.uri.scheme !== "file") continue;
      let identity;
      try {
        identity = await identify(report.root, document.uri.fsPath, files);
      } catch {
        continue;
      }
      for (const { observation, digest, overlay } of usedTargets.values())
        if (
          identity.filename === observation.filename &&
          ((!overlay && document.isDirty) ||
            hash(document.getText()) !== digest)
        )
          return false;
    }
    return true;
  };
  const identitiesCurrent = async () => {
    for (const [target, { observation, digest }] of usedTargets)
      if (
        !(await sourceCurrent(report.root, target, observation, digest, files))
      )
        return false;
    return true;
  };
  const targetsCurrent = async () => {
    if (!(await identitiesCurrent()) || !(await buffersCurrent())) return false;
    for (const { observation, digest, overlay } of usedTargets.values()) {
      if (overlay) continue;
      try {
        const bytes = await readSource(observation.filename);
        if (!isUtf8(bytes) || hash(bytes) !== digest) return false;
      } catch (error) {
        if (unavailableSource(error)) return false;
        throw error;
      }
    }
    // A later read may yield while an earlier mapped target changes. Recheck
    // every retained owner/fingerprint and current buffer after all reads.
    return (await identitiesCurrent()) && (await buffersCurrent());
  };
  const targetsCurrentNow = () => {
    // Each saved owner is read at most its already captured byte length plus
    // one EOF probe, using a 64 KiB scratch buffer. A growing/replaced source
    // refuses the answer rather than expanding this synchronous read budget.
    const scratch = Buffer.alloc(64 * 1024);
    for (const [target, { observation, digest, overlay }] of usedTargets) {
      if (!sourceCurrentNow(report.root, target, observation, digest, files))
        return false;
      if (overlay) continue;
      let descriptor: number | undefined;
      try {
        const size = Buffer.byteLength(snapshots.get(target)!.text);
        descriptor = openSync(observation.filename, "r");
        const before = fstatSync(descriptor, { bigint: true });
        if (!before.isFile() || before.size !== BigInt(size)) return false;
        const capturedHash = createHash("sha256");
        let remaining = size;
        while (remaining) {
          const length = readSync(
            descriptor,
            scratch,
            0,
            Math.min(remaining, scratch.length),
            null,
          );
          if (!length) return false;
          capturedHash.update(scratch.subarray(0, length));
          remaining -= length;
        }
        if (
          readSync(descriptor, scratch, 0, 1, null) ||
          capturedHash.digest("hex") !== digest ||
          fileFingerprint(fstatSync(descriptor, { bigint: true })) !==
            fileFingerprint(before)
        )
          return false;
      } catch (error) {
        if (unavailableSource(error)) return false;
        throw error;
      } finally {
        if (descriptor !== undefined) closeSync(descriptor);
      }
    }
    // No asynchronous owner or buffer probe may follow this cohort check.
    for (const [target, { observation, digest }] of usedTargets)
      if (!sourceCurrentNow(report.root, target, observation, digest, files))
        return false;
    for (const document of api.workspace.textDocuments) {
      if (document.isClosed || document.uri.scheme !== "file") continue;
      let identity;
      try {
        identity = identifyNow(report.root, document.uri.fsPath, files);
      } catch {
        continue;
      }
      for (const { observation, digest, overlay } of usedTargets.values())
        if (
          identity.filename === observation.filename &&
          ((!overlay && document.isDirty) ||
            hash(document.getText()) !== digest)
        )
          return false;
    }
    return true;
  };
  for (const [target, digest] of Object.entries(report.target_hashes)) {
    if (target !== report.path && overlayPaths.has(target)) {
      // These aliases passed the shared observation's owner/digest checks.
      // Retain that ownership for both this mapping and final acceptance.
      if (digest !== hash(text)) return;
      try {
        const alias = aliases.get(target);
        if (
          !alias ||
          !(await sourceCurrent(report.root, target, alias, digest, files))
        )
          return;
        if (
          (
            await identify(
              report.root,
              path.join(report.root, ...target.split("/")),
              files,
            )
          ).path !== report.path
        )
          return;
        usedTargets.set(target, { observation: alias, digest, overlay: true });
      } catch {
        return;
      }
      snapshots.set(target, { text, index, uri });
      continue;
    }
    let filename: string;
    let observation: ObservedSource;
    try {
      const alias = aliases.get(target);
      if (alias) {
        if (!(await sourceCurrent(report.root, target, alias, digest, files)))
          return;
        filename = alias.filename;
        observation = alias;
      } else {
        filename = await resolveSource(report.root, target, files);
        observation = observations.get(target) ?? {
          filename,
          fingerprint:
            observationFingerprint(
              await readLstat(filename, { bigint: true }),
            ) +
            ":" +
            digest,
          rootFingerprint: fileFingerprint(
            await readLstat(report.root, { bigint: true }),
          ),
        };
      }
      if (
        !(await sourceCurrent(report.root, target, observation, digest, files))
      )
        return;
      usedTargets.set(target, {
        observation,
        digest,
        overlay: target === report.path,
      });
    } catch (error) {
      // A removed or retargeted source no longer belongs to this observation.
      if (
        unavailableSource(error) ||
        (error instanceof Error && error.message === "Source identity changed")
      )
        return;
      throw error;
    }
    if (target === report.path) {
      if (digest !== hash(text)) return;
      continue;
    }
    const targetURI = api.Uri.file(
      aliases.has(target)
        ? path.join(report.root, ...target.split("/"))
        : filename,
    );
    const buffers = api.workspace.textDocuments.filter(
      (doc) =>
        !doc.isClosed &&
        doc.uri.scheme === "file" &&
        (doc.uri.toString() === targetURI.toString() ||
          path.resolve(doc.uri.fsPath) === filename),
    );
    let bytes: Buffer;
    try {
      bytes = await readSource(filename);
    } catch (error) {
      const code = (error as NodeJS.ErrnoException).code;
      if (code === "ENOENT" || code === "ENOTDIR") return;
      throw error;
    }
    if (
      !isUtf8(bytes) ||
      hash(bytes) !== digest ||
      buffers.some((doc) => doc.isDirty || hash(doc.getText()) !== digest)
    )
      return;
    // Aliases are checked by canonical identity in addition to their lexical URI.
    for (const document of api.workspace.textDocuments) {
      if (
        document.isClosed ||
        document.uri.scheme !== "file" ||
        !document.isDirty
      )
        continue;
      let canonical: string;
      try {
        canonical = (await identify(report.root, document.uri.fsPath, files))
          .filename;
      } catch {
        continue;
      }
      if (canonical === filename) return;
    }
    const source = bytes.toString("utf8");
    snapshots.set(target, {
      text: source,
      index: new SnapshotIndex(source),
      uri: targetURI,
    });
  }
  const locations = new Map<QueryLocation, vscode.Location>();
  for (const location of [
    ...report.locations,
    ...report.declarations.flatMap((declaration) => [
      declaration.key,
      declaration.value,
      ...declaration.comments,
    ]),
  ]) {
    const snapshot = snapshots.get(location.path);
    if (!snapshot) throw new Error("Unobserved query target");
    locations.set(
      location,
      new api.Location(
        snapshot.uri,
        queryRange(location, snapshot.text, snapshot.index, api),
      ),
    );
  }
  if (report.origin) queryRange(report.origin, text, index, api);
  for (const completion of report.completions) {
    queryRange(completion.location, text, index, api);
    const bytes = Buffer.from(text);
    if (
      ![34, 39].includes(bytes[completion.location.span.start - 1]) ||
      bytes[completion.location.span.start - 1] !==
        bytes[completion.location.span.end] ||
      /['"\\\r\n]/.test(completion.location.text)
    )
      throw new Error("Completion span does not preserve literal quoting");
  }
  if (!(await targetsCurrent())) return;
  return {
    report,
    locations,
    sourceIndex: index,
    targetsCurrent,
    targetsCurrentNow,
  };
}
export class Navigation implements vscode.Disposable {
  private readonly scheme = `saltbox-lint-impact-${randomUUID()}`;
  private readonly views = new Map<string, string>();
  private referenceStatus?: vscode.Disposable;
  private readonly registration: vscode.Disposable;
  private readonly query: (
    document: vscode.TextDocument,
    position: Position,
    operation: QueryOperation,
    token?: vscode.CancellationToken,
    manual?: boolean,
  ) => Promise<NavigationAnswer | undefined>;
  private readonly api: VscodeApi;
  constructor(
    query: (
      document: vscode.TextDocument,
      position: Position,
      operation: QueryOperation,
      token?: vscode.CancellationToken,
      manual?: boolean,
    ) => Promise<NavigationAnswer | undefined>,
    api: VscodeApi = runtimeVscode(),
  ) {
    this.query = query;
    this.api = api;
    this.registration = this.api.workspace.registerTextDocumentContentProvider(
      this.scheme,
      {
        provideTextDocumentContent: (uri) =>
          this.views.get(uri.toString()) ?? "Impact view expired.",
      },
    );
  }
  async definition(
    document: vscode.TextDocument,
    position: vscode.Position,
    token: vscode.CancellationToken,
  ): Promise<vscode.Location[]> {
    const answer = await this.query(document, position, "definition", token);
    return (
      answer?.report.locations
        .filter((location) => location.kind === "declaration")
        .map((location) => answer.locations.get(location)!) ?? []
    );
  }
  async completion(
    document: vscode.TextDocument,
    position: vscode.Position,
    token: vscode.CancellationToken,
  ): Promise<vscode.CompletionItem[]> {
    if (templatePath(document.uri.path)) return [];
    const answer = await this.query(document, position, "completion", token);
    return (
      answer?.report.completions.map((completion) => {
        const item = new this.api.CompletionItem(
          completion.label,
          this.api.CompletionItemKind.Variable,
        );
        item.detail = completion.detail;
        item.documentation =
          "Static source declaration candidate. Ansible runtime precedence is not evaluated.";
        item.textEdit = this.api.TextEdit.replace(
          queryRange(
            completion.location,
            document.getText(),
            answer.sourceIndex,
            this.api,
          ),
          completion.text,
        );
        return item;
      }) ?? []
    );
  }
  async hover(
    document: vscode.TextDocument,
    position: vscode.Position,
    token: vscode.CancellationToken,
  ): Promise<vscode.Hover | undefined> {
    const answer = await this.query(document, position, "hover", token);
    if (!answer?.report.origin) return;
    const markdown = new this.api.MarkdownString();
    markdown.isTrusted = false;
    markdown.supportHtml = false;
    markdown.appendText(
      `Source declarations (${answer.report.state}). Runtime values and precedence are not evaluated.\n\n`,
    );
    for (const declaration of answer.report.declarations) {
      markdown.appendText(
        `${declaration.name}\n${declaration.key.path}:${declaration.key.line}\n`,
      );
      for (const comment of declaration.comments)
        markdown.appendText(`${comment.text}\n`);
      markdown.appendText(
        `Literal source representation: ${declaration.value.text}\n\n`,
      );
    }
    if (!answer.report.declarations.length)
      markdown.appendText(
        `No declaration location available. ${answer.report.reasons.join(", ")}`,
      );
    return new this.api.Hover(
      markdown,
      queryRange(
        answer.report.origin,
        document.getText(),
        answer.sourceIndex,
        this.api,
      ),
    );
  }
  async references(
    document: vscode.TextDocument,
    position: vscode.Position,
    context: vscode.ReferenceContext,
    token: vscode.CancellationToken,
  ): Promise<vscode.Location[]> {
    const answer = await this.query(document, position, "references", token);
    if (answer) {
      this.referenceStatus?.dispose();
      this.referenceStatus = this.api.window.setStatusBarMessage(
        "Saltbox Lint: static reference search is incomplete. Show Static Role Lookup Impact for coverage reasons.",
        10000,
      );
    }
    return (
      answer?.report.locations
        .filter(
          (location) => context.includeDeclaration || location.kind === "read",
        )
        .map((location) => answer.locations.get(location)!) ?? []
    );
  }
  async impact(): Promise<QueryReport | undefined> {
    const editor = this.api.window.activeTextEditor;
    if (!editor) return;
    const answer = await this.query(
      editor.document,
      editor.selection.active,
      "references",
      undefined,
      true,
    );
    if (!answer) return;
    const content = [
      "Saltbox Lint static impact",
      "",
      `Source: ${answer.report.path}`,
      `State: ${answer.report.state}`,
      `Snapshot SHA-256: ${answer.report.source_sha256}`,
      "Read-only snapshot. Request a fresh view after changes.",
      "Coverage: incomplete",
      ...answer.report.coverage.reasons.map((reason) => `  ${reason}`),
      "",
      "Statically recognized reads and declaration candidates",
      ...answer.report.locations.map(
        (location) =>
          `${location.kind}: ${location.path}:${location.line}:${location.column}`,
      ),
    ].join("\n");
    const uri = this.api.Uri.from({
      scheme: this.scheme,
      path: `/impact-${Date.now()}.txt`,
    });
    // Views contain no declaration values. Retain a bounded read-only history.
    if (this.views.size >= 16)
      this.views.delete(this.views.keys().next().value!);
    this.views.set(uri.toString(), content);
    await this.api.window.showTextDocument(
      await this.api.workspace.openTextDocument(uri),
    );
    return answer.report;
  }
  dispose(): void {
    this.registration.dispose();
    this.referenceStatus?.dispose();
    this.views.clear();
  }
}
