import { ruleURL } from "./help.ts";
import type * as vscode from "vscode";
import { readFile } from "node:fs/promises";
import { identify, resolveSource } from "./identity.ts";
import { SnapshotIndex } from "./protocol.ts";
import type { Finding } from "./protocol.ts";
import { runtimeVscode, type VscodeApi } from "./vscode-runtime.ts";

export interface DiagnosticAdapters {
  readFile: typeof readFile;
  vscode: VscodeApi;
}

export function range(
  value: {
    start: { line: number; character: number };
    end: { line: number; character: number };
  },
  api: VscodeApi = runtimeVscode(),
): vscode.Range {
  return new api.Range(
    value.start.line,
    value.start.character,
    value.end.line,
    value.end.character,
  );
}

export async function renderDiagnostics(
  findings: Finding[],
  index: SnapshotIndex,
  root: string,
  documentedRules: ReadonlySet<string> = new Set(),
  adapters: Partial<DiagnosticAdapters> = {},
): Promise<vscode.Diagnostic[]> {
  const api = adapters.vscode ?? runtimeVscode();
  const relatedIndexes = new Map<
    string,
    Promise<{ uri: vscode.Uri; index: SnapshotIndex } | undefined>
  >();
  const loadRelated = (relative: string) => {
    let work = relatedIndexes.get(relative);
    if (!work) {
      work = (async () => {
        const filename = await resolveSource(root, relative);
        for (const doc of api.workspace.textDocuments) {
          if (!doc.isDirty || doc.uri.scheme !== "file") continue;
          try {
            if ((await identify(root, doc.uri.fsPath)).filename === filename)
              return;
          } catch {
            /* A buffer outside this root cannot own this location. */
          }
        }
        return {
          uri: api.Uri.file(filename),
          index: new SnapshotIndex(
            await (adapters.readFile ?? readFile)(filename, "utf8"),
            { savedBytes: true },
          ),
        };
      })().catch(() => undefined);
      relatedIndexes.set(relative, work);
    }
    return work;
  };
  const result: vscode.Diagnostic[] = [];
  for (const finding of findings) {
    const diagnostic = new api.Diagnostic(
      range(index.range(finding.range, finding.span), api),
      finding.message +
        (finding.expected ? `\nExpected: ${finding.expected}` : ""),
      {
        error: api.DiagnosticSeverity.Error,
        warning: api.DiagnosticSeverity.Warning,
        info: api.DiagnosticSeverity.Information,
      }[finding.severity],
    );
    diagnostic.source = "saltbox-lint";
    diagnostic.code = documentedRules.has(finding.rule_id)
      ? { value: finding.rule_id, target: ruleURL(finding.rule_id, api) }
      : finding.rule_id;
    const related: vscode.DiagnosticRelatedInformation[] = [];
    for (const location of finding.related ?? []) {
      const source = await loadRelated(location.path);
      if (!source) continue;
      try {
        related.push(
          new api.DiagnosticRelatedInformation(
            new api.Location(
              source.uri,
              range(source.index.range(location.range, location.span), api),
            ),
            location.message,
          ),
        );
      } catch {
        /* Saved related source no longer matches report coordinates. */
      }
    }
    if (related.length) diagnostic.relatedInformation = related;
    result.push(diagnostic);
  }
  return result;
}
