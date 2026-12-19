import type * as vscode from "vscode";
import { runtimeVscode, type VscodeApi } from "../../src/vscode-runtime.ts";
import {
  createLiveBounded,
  replaceLiveDocument,
  type LiveBounded,
} from "../support/live-controls.ts";
import type { LiveControlEvidence } from "./live-control-evidence.ts";
import type { LiveOperationName } from "./live-control-vocabulary.ts";

export async function replaceLiveBuffer(
  document: vscode.TextDocument,
  text: string,
  name: LiveOperationName,
  evidence: LiveControlEvidence | undefined,
  bounded: LiveBounded = createLiveBounded(),
  api: VscodeApi = runtimeVscode(),
): Promise<void> {
  await replaceLiveDocument(document, text, name, evidence, {
    bounded,
    apply: (document, text) => {
      const edit = new api.WorkspaceEdit();
      edit.replace(
        document.uri,
        new api.Range(
          document.positionAt(0),
          document.positionAt(document.getText().length),
        ),
        text,
      );
      return api.workspace.applyEdit(edit);
    },
  });
}
