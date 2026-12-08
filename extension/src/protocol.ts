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
function valid(condition: unknown): asserts condition {
  if (!condition) throw new Error("Invalid Saltbox Lint response");
}
function object(value: unknown): asserts value is Record<string, unknown> {
  valid(value !== null && typeof value === "object" && !Array.isArray(value));
}
function integer(value: unknown, min = 0): asserts value is number {
  valid(Number.isSafeInteger(value) && (value as number) >= min);
}
function string(value: unknown, nonempty = true): asserts value is string {
  valid(typeof value === "string" && (!nonempty || value.length > 0));
}
export function sourcePath(value: unknown): asserts value is string {
  string(value);
  valid(
    !value.includes("\\") &&
      !value.includes("\0") &&
      !value.startsWith("/") &&
      !/^[A-Za-z]:/.test(value),
  );
  valid(
    value
      .split("/")
      .every((part) => part !== "" && part !== "." && part !== ".."),
  );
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
  );
  object(value.span);
  integer(value.span.start);
  integer(value.span.end);
  valid(value.span.end >= value.span.start);
}
function edits(value: unknown): asserts value is SourceEdit[] {
  valid(Array.isArray(value));
  let end = -1;
  let start = -1;
  for (const item of value) {
    location(item, false);
    object(item);
    string(item.text, false);
    valid(item.text.isWellFormed());
    valid(item.span.start >= end && item.span.start !== start);
    start = item.span.start;
    end = item.span.end;
  }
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
    valid(source.isWellFormed());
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
    valid(found && !this.interiorCRLF.has(found.byte));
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
    valid(start.byte <= end.byte);
    if (span) valid(span.start === start.byte && span.end === end.byte);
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
    valid(found);
    return found.byte;
  }
  span(span: Span): { start: Position; end: Position } {
    integer(span.start);
    integer(span.end);
    valid(span.start <= span.end);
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
  const value: unknown = JSON.parse(wire);
  object(value);
  valid(value.schema_version === 1);
  sourcePath(value.path);
  valid(value.path === path);
  valid(value.source_sha256 === hash(source));
  edits(value.edits);
  valid(
    value.status === "ready" ||
      value.status === "unchanged" ||
      value.status === "skipped",
  );
  if (value.status === "ready") valid(value.edits.length > 0);
  else valid(value.edits.length === 0);
  if (value.status === "skipped") string(value.reason);
  else valid(value.reason === undefined);
  const result = {
    status: value.status as "ready" | "unchanged" | "skipped",
    edits: new SnapshotIndex(source).edits(value.edits),
  };
  return value.status === "skipped"
    ? { ...result, reason: value.reason as string }
    : result;
}
function digest(value: unknown): asserts value is string {
  string(value);
  valid(/^[0-9a-f]{64}$/.test(value));
}
export function analysisRecord(
  value: unknown,
): asserts value is AnalysisRecord {
  object(value);
  valid(value.schema_version === 1 && value.complete === true);
  string(value.root);
  valid(
    !value.root.includes("\0") &&
      /^(?:\/|[A-Za-z]:[\\\/]|\\\\[^\\]+\\[^\\]+(?:\\|$))/.test(value.root),
  );
  digest(value.generation);
  valid(Array.isArray(value.sources) && value.sources.length <= 100000);
  const paths = new Set<string>();
  let count = 0;
  for (const source of value.sources) {
    object(source);
    sourcePath(source.path);
    digest(source.source_sha256);
    valid(!paths.has(source.path));
    paths.add(source.path);
    valid(Array.isArray(source.files) && Array.isArray(source.directories));
    valid(Array.isArray(source.identity) && Array.isArray(source.discovery));
    valid(source.identity.length === 0 || source.identity.length === 4);
    const markers = new Set<string>();
    for (const marker of source.identity) {
      object(marker);
      sourcePath(marker.path);
      valid(
        ["saltbox.yml", "saltbox.yaml", "sandbox.yml", "sandbox.yaml"].includes(
          marker.path,
        ) && !markers.has(marker.path),
      );
      markers.add(marker.path);
      valid(
        ["regular", "nonregular", "missing", "unavailable"].includes(
          marker.state as string,
        ) && marker.sha256 === undefined,
      );
    }
    const controls = new Set<string>();
    valid(source.discovery.length <= 10000);
    for (const control of source.discovery) {
      valid(++count <= 1000000);
      object(control);
      sourcePath(control.path);
      valid(!controls.has(control.path));
      controls.add(control.path);
      valid(
        ["read", "missing", "unavailable"].includes(control.state as string),
      );
      if (control.state === "read") digest(control.sha256);
      else valid(control.sha256 === undefined);
    }
    const files = new Map<string, DependencyFile>();
    for (const file of source.files) {
      valid(++count <= 1000000);
      object(file);
      sourcePath(file.path);
      valid(
        ["read", "missing", "unavailable"].includes(file.state as string) &&
          !files.has(file.path),
      );
      if (file.state === "read") digest(file.sha256);
      else valid(file.sha256 === undefined);
      files.set(file.path, file as unknown as DependencyFile);
    }
    valid(
      files.get(source.path)?.sha256 === source.source_sha256 &&
        files.get(source.path)?.state === "read",
    );
    const directories = new Set<string>();
    for (const directory of source.directories) {
      valid(++count <= 1000000);
      object(directory);
      sourcePath(directory.path);
      valid(
        directory.variables_only === undefined ||
          directory.variables_only === true,
      );
      valid(
        directory.metadata_only === undefined ||
          (directory.metadata_only === true &&
            directory.variables_only === undefined),
      );
      valid(
        ["directory", "missing", "non-directory"].includes(
          directory.state as string,
        ),
      );
      valid(!directories.has(directory.path));
      directories.add(directory.path);
      valid(Array.isArray(directory.members));
      const members = new Set<string>();
      for (const member of directory.members) {
        valid(++count <= 1000000);
        sourcePath(member);
        valid(
          member.startsWith(`${directory.path}/`) &&
            !members.has(member) &&
            files.get(member)?.state === "read" &&
            directoryAdmits(directory, member),
        );
        members.add(member);
      }
      for (const [file, entry] of files)
        if (
          entry.state === "read" &&
          file.startsWith(`${directory.path}/`) &&
          directoryAdmits(directory, file)
        )
          valid(members.has(file));
    }
  }
}
export function parseCheck(wire: string, requireAnalysis = false): CheckReport {
  const value: unknown = JSON.parse(wire);
  object(value);
  valid(value.schema_version === 2);
  valid(Array.isArray(value.diagnostics) && Array.isArray(value.fixes));
  const fixes = new Map<string, SharedFix>();
  for (const fix of value.fixes) {
    object(fix);
    string(fix.id);
    sourcePath(fix.path);
    string(fix.message);
    edits(fix.edits);
    valid(fix.edits.length > 0 && !fixes.has(fix.id));
    fixes.set(fix.id, fix as unknown as SharedFix);
  }
  for (const finding of value.diagnostics) {
    location(finding);
    object(finding);
    string(finding.rule_id);
    string(finding.message);
    valid(["error", "warning", "info"].includes(finding.severity as string));
    if (finding.expected !== undefined) string(finding.expected);
    if (finding.related !== undefined) {
      valid(Array.isArray(finding.related));
      for (const related of finding.related) {
        location(related);
        object(related);
        string(related.message);
      }
    }
    if (finding.fix_id !== undefined) {
      string(finding.fix_id);
      valid(fixes.get(finding.fix_id)?.path === finding.path);
    }
  }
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
    );
  }
  return {
    diagnostics: value.diagnostics as Finding[],
    fixes,
    ...(value.analysis === undefined
      ? {}
      : { analysis: value.analysis as AnalysisRecord }),
  };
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
