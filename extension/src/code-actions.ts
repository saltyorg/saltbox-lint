import type * as vscode from "vscode";
import { range } from "./diagnostics.ts";
import type { CheckReport, EditorEdit } from "./protocol.ts";
import { runtimeVscode, type VscodeApi } from "./vscode-runtime.ts";

export interface DocumentActionResult {
  id: string;
  snapshot: { hash: string };
  report: CheckReport;
  diagnostics: vscode.Diagnostic[];
}

export function textEdits(
  edits: EditorEdit[],
  api: VscodeApi = runtimeVscode(),
): vscode.TextEdit[] {
  return edits.map((edit) => api.TextEdit.replace(range(edit, api), edit.text));
}

export function buildCodeActions(
  document: vscode.TextDocument,
  requested: vscode.Range,
  result: DocumentActionResult,
  writable: boolean,
  api: VscodeApi = runtimeVscode(),
): vscode.CodeAction[] {
  const actions: vscode.CodeAction[] = [];
  const explained = new Set<string>();
  for (const diagnostic of result.diagnostics) {
    if (!diagnostic.range.intersection(requested)) continue;
    const id =
      typeof diagnostic.code === "object"
        ? diagnostic.code.value
        : diagnostic.code;
    // Documentation links are assigned only for registry-backed rules.
    if (
      typeof diagnostic.code !== "object" ||
      typeof id !== "string" ||
      explained.has(id)
    )
      continue;
    explained.add(id);
    const help = new api.CodeAction(
      `Saltbox Lint: Explain ${id}`,
      api.CodeActionKind.QuickFix,
    );
    help.diagnostics = [diagnostic];
    help.command = {
      command: "saltboxLint.explainRule",
      title: help.title,
      arguments: [id],
    };
    actions.push(help);
  }
  if (!writable) return actions;
  const seen = new Set<string>();
  result.report.diagnostics.forEach((finding, index) => {
    if (
      !finding.fix_id ||
      seen.has(finding.fix_id) ||
      !result.diagnostics[index].range.intersection(requested)
    )
      return;
    seen.add(finding.fix_id);
    const fix = result.report.fixes.get(finding.fix_id)!;
    const action = new api.CodeAction(
      `Saltbox Lint: ${fix.message} (this file)`,
      api.CodeActionKind.QuickFix,
    );
    action.diagnostics = result.report.diagnostics.flatMap((other, i) =>
      other.fix_id === fix.id ? [result.diagnostics[i]] : [],
    );
    action.command = {
      command: "saltboxLint.applySharedFix",
      title: action.title,
      arguments: [document.uri, result.snapshot.hash, fix.id, result.id],
    };
    actions.push(action);
  });
  const all = new api.CodeAction(
    "Saltbox Lint: Fix All in Document",
    api.CodeActionKind.SourceFixAll.append("saltboxLint"),
  );
  all.command = {
    command: "saltboxLint.fixAll",
    title: all.title,
    arguments: [document.uri],
  };
  actions.push(all);
  return actions;
}
