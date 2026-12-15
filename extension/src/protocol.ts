import { createHash } from "node:crypto";
import { directoryAdmits } from "./variable-sources.ts";

export interface Position {
  line: number;
  character: number;
}
interface Point {
  line: number;
  column: number;
}
export interface SourceRange {
  start: Point;
  end: Point;
}
interface Span {
  start: number;
  end: number;
}
export interface SourceEdit {
  range: SourceRange;
  span: Span;
  text: string;
}
export interface EditorEdit {
  start: Position;
  end: Position;
  text: string;
}
export interface Location {
  path: string;
  range: SourceRange;
  span: Span;
}
export interface Finding extends Location {
  rule_id: string;
  severity: "error" | "warning" | "info";
  message: string;
  expected?: string;
  related?: (Location & { message: string })[];
  fix_id?: string;
}
export interface SharedFix {
  id: string;
  path: string;
  message: string;
  edits: SourceEdit[];
}
export interface DependencyFile {
  path: string;
  sha256?: string;
  state: "read" | "missing" | "unavailable" | "regular" | "nonregular";
}
export interface SourceDependencies {
  path: string;
  source_sha256: string;
  files: DependencyFile[];
  identity: DependencyFile[];
  discovery: DependencyFile[];
  directories: {
    path: string;
    state: "directory" | "missing" | "non-directory";
    members: string[];
    variables_only?: true;
    // Observes only role metadata files below the directory.
    metadata_only?: true;
  }[];
}
export interface AnalysisRecord {
  schema_version: 1;
  root: string;
  generation: string;
  complete: true;
  sources: SourceDependencies[];
}
export interface CheckReport {
  analysis?: AnalysisRecord;
  diagnostics: Finding[];
  fixes: Map<string, SharedFix>;
}
export function hash(source: string | Uint8Array): string {
  return createHash("sha256").update(source).digest("hex");
}
const pathExcerpt = 160;
/**
 * A CLI response that breaks the editor protocol. The message names the
 * failed check, where it failed and the response's size and digest. It
 * quotes no findings, edits or source text, only source paths that passed
 * validation, each bounded, so users and logs can keep it.
 */
export class ProtocolError extends Error {
  readonly check: string;
  readonly location: string[] = [];
  response?: { bytes: number; sha256: string };
  constructor(check: string) {
    super("");
    this.name = "ProtocolError";
    this.check = check;
    this.describe();
  }
  /** Records an enclosing field; the outermost is recorded last. */
  at(segment: string): void {
    this.location.unshift(segment);
    this.describe();
  }
  /** Identifies the whole response without quoting it. */
  identify(wire: string): void {
    this.response = { bytes: Buffer.byteLength(wire), sha256: hash(wire) };
    this.describe();
  }
  private describe(): void {
    const where = this.location.length
      ? ` at ${this.location.join(" > ")}`
      : "";
    const response = this.response
      ? ` (response ${this.response.bytes} bytes, sha256 ${this.response.sha256.slice(0, 16)})`
      : "";
    this.message = `Invalid Saltbox Lint response: ${this.check}${where}${response}`;
  }
}
function valid(condition: unknown, check: string): asserts condition {
  if (!condition) throw new ProtocolError(check);
}
/** Names an element by index, and by its source path once that is valid. */
function segment(field: string, index: number, path?: unknown): string {
  if (!isSourcePath(path)) return `${field}[${index}]`;
  return `${field}[${index}] ${bounded(path)}`;
}
/** A path excerpt that keeps the message to one bounded line. */
function bounded(path: string): string {
  // Control, format (bidi and zero-width), separator and lone surrogate
  // code points become U+FFFD; the cut is by code point.
  const points = [...path.replace(/[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/gu, "�")];
  return points.length > pathExcerpt
    ? `${points.slice(0, pathExcerpt).join("")}...`
    : points.join("");
}
function within<T>(location: () => string, read: () => T): T {
  try {
    return read();
  } catch (error) {
    if (error instanceof ProtocolError) error.at(location());
    throw error;
  }
}
/** Parses one CLI response and identifies it in any protocol failure. */
function response<T>(wire: string, parse: (value: unknown) => T): T {
  try {
    let value: unknown;
    try {
      value = JSON.parse(wire);
    } catch {
      // V8's SyntaxError quotes part of the response, so it is not kept.
      throw new ProtocolError("response is not JSON");
    }
    return parse(value);
  } catch (error) {
    if (error instanceof ProtocolError) error.identify(wire);
    throw error;
  }
}
function object(value: unknown): asserts value is Record<string, unknown> {
  valid(
    value !== null && typeof value === "object" && !Array.isArray(value),
    "expected an object",
  );
}
function integer(value: unknown, min = 0): asserts value is number {
  valid(
    Number.isSafeInteger(value) && (value as number) >= min,
    `expected an integer of at least ${min}`,
  );
}
function string(value: unknown, nonempty = true): asserts value is string {
  valid(
    typeof value === "string" && (!nonempty || value.length > 0),
    nonempty ? "expected a non-empty string" : "expected a string",
  );
}
function isSourcePath(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    !value.includes("\\") &&
    !value.includes("\0") &&
    !value.startsWith("/") &&
    !/^[A-Za-z]:/.test(value) &&
    value
      .split("/")
      .every((part) => part !== "" && part !== "." && part !== "..")
  );
}
export function sourcePath(value: unknown): asserts value is string {
  valid(isSourcePath(value), "expected a root-relative source path");
}
function point(value: unknown): asserts value is Point {
  object(value);
  integer(value.line, 1);
  integer(value.column, 1);
}
function location(value: unknown, withPath = true): asserts value is Location {
  object(value);
  if (withPath) sourcePath(value.path);
  object(value.range);
  point(value.range.start);
  point(value.range.end);
  const { start, end } = value.range;
  valid(
    end.line > start.line ||
      (end.line === start.line && end.column >= start.column),
    "range ends before it starts",
  );
  object(value.span);
  integer(value.span.start);
  integer(value.span.end);
  valid(value.span.end >= value.span.start, "span ends before it starts");
}
function edits(value: unknown): asserts value is SourceEdit[] {
  valid(Array.isArray(value), "expected an edit list");
  let end = -1;
  let start = -1;
  for (const [index, item] of value.entries())
    within(
      () => segment("edits", index),
      () => {
        location(item, false);
        object(item);
        string(item.text, false);
        valid(item.text.isWellFormed(), "edit text is not well-formed");
        valid(
          item.span.start >= end && item.span.start !== start,
          "edits overlap or are out of order",
        );
        start = item.span.start;
        end = item.span.end;
      },
    );
}

const utf8BOM = "﻿";
/** True when saved bytes begin with a UTF-8 byte order mark. */
export function hasUTF8BOM(bytes: Uint8Array): boolean {
  return bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf;
}
/**
 * Decode saved bytes as VS Code presents their document model: exactly one
 * leading UTF-8 BOM is encoding metadata and is absent from the text.
 */
export function editorText(bytes: Uint8Array): string {
  return Buffer.from(
    bytes.buffer,
    bytes.byteOffset + (hasUTF8BOM(bytes) ? 3 : 0),
    bytes.byteLength - (hasUTF8BOM(bytes) ? 3 : 0),
  ).toString("utf8");
}

/** One pass builds byte/code-point/UTF16 boundaries for all consumers of a snapshot. */
export class SnapshotIndex {
  private readonly lines: { byte: number; character: number }[][] = [[]];
  private readonly interiorCRLF = new Set<number>();
  readonly byteLength: number;
  /**
   * `savedBytes` marks text decoded from saved file bytes. The CLI counts a
   * leading UTF-8 BOM as one column and three bytes, while the editor model
   * omits it, so it maps to the first editor character.
   */
  constructor(source: string, options: { savedBytes?: boolean } = {}) {
    valid(source.isWellFormed(), "source text is not well-formed");
    let byte = 0;
    let character = 0;
    let line = this.lines[0];
    line.push({ byte, character });
    let offset = 0;
    if (options.savedBytes && source.startsWith(utf8BOM)) {
      byte = Buffer.byteLength(utf8BOM);
      offset = utf8BOM.length;
      line.push({ byte, character });
    }
    for (; offset < source.length;) {
      const rune = String.fromCodePoint(source.codePointAt(offset)!);
      byte += Buffer.byteLength(rune);
      offset += rune.length;
      if (rune === "\n") {
        character = 0;
        line = [];
        this.lines.push(line);
      } else if (rune === "\r" && source[offset] === "\n") {
        this.interiorCRLF.add(byte);
      } else character += rune.length;
      line.push({ byte, character });
    }
    this.byteLength = byte;
  }
  private boundary(position: Point) {
    point(position);
    const found = this.lines[position.line - 1]?.[position.column - 1];
    valid(
      found && !this.interiorCRLF.has(found.byte),
      "position is not a character boundary of the checked source",
    );
    return found;
  }
  position(position: Point): Position {
    return {
      line: position.line - 1,
      character: this.boundary(position).character,
    };
  }
  range(range: SourceRange, span?: Span): { start: Position; end: Position } {
    const start = this.boundary(range.start);
    const end = this.boundary(range.end);
    valid(start.byte <= end.byte, "range ends before it starts");
    if (span)
      valid(
        span.start === start.byte && span.end === end.byte,
        "span differs from its range in the checked source",
      );
    return { start: this.position(range.start), end: this.position(range.end) };
  }
  byteOffset(position: Position): number {
    integer(position.line);
    integer(position.character);
    const found = this.lines[position.line]?.find(
      (point) =>
        point.character === position.character &&
        !this.interiorCRLF.has(point.byte),
    );
    valid(found, "position is not a character boundary of the checked source");
    return found.byte;
  }
  span(span: Span): { start: Position; end: Position } {
    integer(span.start);
    integer(span.end);
    valid(span.start <= span.end, "span ends before it starts");
    const locate = (byte: number): Position => {
      for (let line = 0; line < this.lines.length; line++) {
        const found = this.lines[line].find((point) => point.byte === byte);
        if (found && !this.interiorCRLF.has(byte))
          return { line, character: found.character };
      }
      throw new Error("Invalid Saltbox Lint byte boundary");
    };
    return { start: locate(span.start), end: locate(span.end) };
  }
  edits(editsToMap: SourceEdit[]): EditorEdit[] {
    edits(editsToMap);
    let previous: EditorEdit | undefined;
    const compare = (a: Position, b: Position) =>
      a.line - b.line || a.character - b.character;
    return editsToMap.map((edit) => {
      const mapped = { ...this.range(edit.range, edit.span), text: edit.text };
      if (previous)
        valid(
          compare(mapped.start, previous.end) >= 0 &&
            compare(mapped.start, previous.start) > 0,
          "edits overlap or are out of order",
        );
      previous = mapped;
      return mapped;
    });
  }
}
export function parseFormat(
  wire: string,
  path: string,
  source: string,
): {
  status: "ready" | "unchanged" | "skipped";
  edits: EditorEdit[];
  reason?: string;
} {
  return response(wire, (value) => {
    object(value);
    valid(value.schema_version === 1, "unsupported format schema version");
    sourcePath(value.path);
    valid(value.path === path, "format path differs from the request");
    valid(
      value.source_sha256 === hash(source),
      "format source digest differs from the request",
    );
    edits(value.edits);
    valid(
      value.status === "ready" ||
        value.status === "unchanged" ||
        value.status === "skipped",
      "unknown format status",
    );
    if (value.status === "ready")
      valid(value.edits.length > 0, "ready format has no edits");
    else valid(value.edits.length === 0, "unready format has edits");
    if (value.status === "skipped") string(value.reason);
    else
      valid(value.reason === undefined, "only a skipped format has a reason");
    const result = {
      status: value.status as "ready" | "unchanged" | "skipped",
      edits: new SnapshotIndex(source).edits(value.edits),
    };
    return value.status === "skipped"
      ? { ...result, reason: value.reason as string }
      : result;
  });
}
function digest(value: unknown): asserts value is string {
  string(value);
  valid(/^[0-9a-f]{64}$/.test(value), "expected a SHA-256 digest");
}
export function analysisRecord(
  value: unknown,
): asserts value is AnalysisRecord {
  within(
    () => "analysis",
    () => analysis(value),
  );
}
function analysis(value: unknown): asserts value is AnalysisRecord {
  object(value);
  valid(
    value.schema_version === 1 && value.complete === true,
    "unsupported analysis schema version or incomplete analysis",
  );
  string(value.root);
  valid(
    !value.root.includes("\0") &&
      /^(?:\/|[A-Za-z]:[\\\/]|\\\\[^\\]+\\[^\\]+(?:\\|$))/.test(value.root),
    "analysis root is not an absolute path",
  );
  digest(value.generation);
  valid(
    Array.isArray(value.sources) && value.sources.length <= 100000,
    "expected at most 100000 analysis sources",
  );
  const paths = new Set<string>();
  const counter = { count: 0 };
  for (const [index, source] of value.sources.entries())
    within(
      () => segment("sources", index, source?.path),
      () => analysisSource(source, paths, counter),
    );
}
function counted(counter: { count: number }): void {
  valid(
    ++counter.count <= 1000000,
    "expected at most 1000000 analysis entries",
  );
}
function analysisSource(
  source: unknown,
  paths: Set<string>,
  counter: { count: number },
): void {
  object(source);
  sourcePath(source.path);
  digest(source.source_sha256);
  valid(!paths.has(source.path), "duplicate analysis source");
  paths.add(source.path);
  valid(
    Array.isArray(source.files) && Array.isArray(source.directories),
    "expected file and directory lists",
  );
  valid(
    Array.isArray(source.identity) && Array.isArray(source.discovery),
    "expected identity and discovery lists",
  );
  valid(
    source.identity.length === 0 || source.identity.length === 4,
    "expected all four project markers or none",
  );
  const markers = new Set<string>();
  for (const [index, marker] of source.identity.entries())
    within(
      () => segment("identity", index, marker?.path),
      () => {
        object(marker);
        sourcePath(marker.path);
        valid(
          [
            "saltbox.yml",
            "saltbox.yaml",
            "sandbox.yml",
            "sandbox.yaml",
          ].includes(marker.path) && !markers.has(marker.path),
          "unknown or duplicate project marker",
        );
        markers.add(marker.path);
        valid(
          ["regular", "nonregular", "missing", "unavailable"].includes(
            marker.state as string,
          ) && marker.sha256 === undefined,
          "invalid project marker state",
        );
      },
    );
  const controls = new Set<string>();
  valid(
    source.discovery.length <= 10000,
    "expected at most 10000 discovery controls",
  );
  for (const [index, control] of source.discovery.entries())
    within(
      () => segment("discovery", index, control?.path),
      () => {
        counted(counter);
        object(control);
        sourcePath(control.path);
        valid(!controls.has(control.path), "duplicate discovery control");
        controls.add(control.path);
        valid(
          ["read", "missing", "unavailable"].includes(control.state as string),
          "invalid discovery control state",
        );
        if (control.state === "read") digest(control.sha256);
        else valid(control.sha256 === undefined, "unread control has a digest");
      },
    );
  const files = new Map<string, DependencyFile>();
  for (const [index, file] of source.files.entries())
    within(
      () => segment("files", index, file?.path),
      () => {
        counted(counter);
        object(file);
        sourcePath(file.path);
        valid(
          ["read", "missing", "unavailable"].includes(file.state as string),
          "invalid file state",
        );
        valid(!files.has(file.path), "duplicate file");
        if (file.state === "read") digest(file.sha256);
        else valid(file.sha256 === undefined, "unread file has a digest");
        files.set(file.path, file as unknown as DependencyFile);
      },
    );
  valid(
    files.get(source.path)?.sha256 === source.source_sha256 &&
      files.get(source.path)?.state === "read",
    "source is not recorded as a read of its own bytes",
  );
  const directories = new Set<string>();
  for (const [index, directory] of source.directories.entries())
    within(
      () => segment("directories", index, directory?.path),
      () => {
        counted(counter);
        object(directory);
        sourcePath(directory.path);
        valid(
          directory.variables_only === undefined ||
            directory.variables_only === true,
          "invalid variables_only flag",
        );
        valid(
          directory.metadata_only === undefined ||
            (directory.metadata_only === true &&
              directory.variables_only === undefined),
          "invalid metadata_only flag",
        );
        valid(
          ["directory", "missing", "non-directory"].includes(
            directory.state as string,
          ),
          "invalid directory state",
        );
        valid(!directories.has(directory.path), "duplicate directory");
        directories.add(directory.path);
        valid(Array.isArray(directory.members), "expected a member list");
        const members = new Set<string>();
        for (const [index, member] of directory.members.entries())
          within(
            () => segment("members", index, member),
            () => {
              counted(counter);
              sourcePath(member);
              valid(
                member.startsWith(`${directory.path}/`) &&
                  directoryAdmits(directory, member),
                "member is outside the directory's observation",
              );
              valid(!members.has(member), "duplicate member");
              valid(
                files.get(member)?.state === "read",
                "member is not a recorded read",
              );
              members.add(member);
            },
          );
        for (const [file, entry] of files)
          if (
            entry.state === "read" &&
            file.startsWith(`${directory.path}/`) &&
            directoryAdmits(directory, file)
          )
            within(
              () => `read ${bounded(file)}`,
              () =>
                valid(
                  members.has(file),
                  "read file is missing from its directory's members",
                ),
            );
      },
    );
}
export function parseCheck(wire: string, requireAnalysis = false): CheckReport {
  return response(wire, (value) => {
    object(value);
    valid(value.schema_version === 2, "unsupported check schema version");
    valid(
      Array.isArray(value.diagnostics) && Array.isArray(value.fixes),
      "expected diagnostic and fix lists",
    );
    const fixes = new Map<string, SharedFix>();
    for (const [index, fix] of value.fixes.entries())
      within(
        () => segment("fixes", index, fix?.path),
        () => {
          object(fix);
          string(fix.id);
          sourcePath(fix.path);
          string(fix.message);
          edits(fix.edits);
          valid(fix.edits.length > 0, "fix has no edits");
          valid(!fixes.has(fix.id), "duplicate fix id");
          fixes.set(fix.id, fix as unknown as SharedFix);
        },
      );
    for (const [index, finding] of value.diagnostics.entries())
      within(
        () => segment("diagnostics", index, finding?.path),
        () => {
          location(finding);
          object(finding);
          string(finding.rule_id);
          string(finding.message);
          valid(
            ["error", "warning", "info"].includes(finding.severity as string),
            "unknown severity",
          );
          if (finding.expected !== undefined) string(finding.expected);
          if (finding.related !== undefined) {
            valid(Array.isArray(finding.related), "expected a related list");
            for (const [index, related] of finding.related.entries())
              within(
                () => segment("related", index, related?.path),
                () => {
                  location(related);
                  object(related);
                  string(related.message);
                },
              );
          }
          if (finding.fix_id !== undefined) {
            string(finding.fix_id);
            valid(
              fixes.get(finding.fix_id)?.path === finding.path,
              "finding's fix belongs to another source",
            );
          }
        },
      );
    if (requireAnalysis || value.analysis !== undefined)
      analysisRecord(value.analysis);
    if (value.analysis !== undefined) {
      const sources = new Set(
        (value.analysis as AnalysisRecord).sources.map((source) => source.path),
      );
      valid(
        value.diagnostics.every((finding: Finding) =>
          sources.has(finding.path),
        ) && [...fixes.values()].every((fix) => sources.has(fix.path)),
        "a finding or fix has no analysis source",
      );
    }
    return {
      diagnostics: value.diagnostics as Finding[],
      fixes,
      ...(value.analysis === undefined
        ? {}
        : { analysis: value.analysis as AnalysisRecord }),
    };
  });
}

export interface RuleMetadata {
  id: string;
  summary: string;
  explanation: string;
  source_kinds: string[];
  scope: string;
  good_example: string;
  bad_example: string;
  fixable: boolean;
}
export function parseRegistry(wire: string): RuleMetadata[] {
  const value = JSON.parse(wire);
  if (value.schema_version !== 1 || !Array.isArray(value.rules))
    throw new Error("Unsupported rule registry");
  let previous = "";
  for (const rule of value.rules) {
    if (
      !rule ||
      !/^[a-z][a-z0-9-]*$/.test(rule.id) ||
      rule.id <= previous ||
      ["summary", "explanation", "scope", "good_example", "bad_example"].some(
        (key) => typeof rule[key] !== "string" || !rule[key],
      ) ||
      !Array.isArray(rule.source_kinds) ||
      !rule.source_kinds.length ||
      rule.source_kinds.some((kind: unknown) => typeof kind !== "string") ||
      typeof rule.fixable !== "boolean"
    )
      throw new Error("Invalid rule metadata");
    previous = rule.id;
  }
  return value.rules;
}
