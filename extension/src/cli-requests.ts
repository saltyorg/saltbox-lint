import { templatePath } from "./identity.ts";
import type { QueryOperation } from "./navigation-protocol.ts";
import type { ProcessRequest } from "./process.ts";

export interface SourceCheckTarget {
  root: string;
  path: string;
  filename: string;
  sourceFilename: string;
  text: string;
}

export function checkSnapshotRequest(
  executable: string,
  snapshot: SourceCheckTarget,
  savedYaml: boolean,
  inputBytes?: Buffer,
): ProcessRequest {
  return {
    executable,
    cwd: snapshot.root,
    args: savedYaml
      ? [
          "check",
          "--root",
          snapshot.root,
          "--format",
          "json",
          "--include-analysis",
          "--",
          snapshot.path,
        ]
      : [
          "check",
          "--root",
          snapshot.root,
          "--stdin-filename",
          snapshot.filename,
          ...(templatePath(snapshot.sourceFilename)
            ? ["--stdin-source-filename", snapshot.sourceFilename]
            : []),
          "--format",
          "json",
          "--include-analysis",
          "-",
        ],
    input: savedYaml ? undefined : (inputBytes ?? snapshot.text),
    successCodes: [0, 1],
  };
}

export function checkSavedRequest(
  executable: string,
  root: string,
  selectedPaths?: Iterable<string>,
): ProcessRequest {
  return {
    executable,
    cwd: root,
    args: [
      "check",
      "--root",
      root,
      "--format",
      "json",
      "--include-analysis",
      "--",
      ...(selectedPaths ? selectedPaths : ["."]),
    ],
    successCodes: [0, 1],
  };
}

export function queryRequest(
  executable: string,
  snapshot: SourceCheckTarget,
  operation: QueryOperation,
  offset: number,
): ProcessRequest {
  return {
    executable,
    cwd: snapshot.root,
    args: [
      "query",
      "--root",
      snapshot.root,
      "--stdin-filename",
      snapshot.filename,
      ...(templatePath(snapshot.sourceFilename)
        ? ["--stdin-source-filename", snapshot.sourceFilename]
        : []),
      "--operation",
      operation,
      "--offset",
      String(offset),
      "-",
    ],
    input: snapshot.text,
    maxBytes: 16 * 1024 * 1024,
  };
}

export function formatRequest(
  executable: string,
  snapshot: Pick<SourceCheckTarget, "root" | "filename" | "text">,
  mode: "canonical" | "lint-fixes",
): ProcessRequest {
  return {
    executable,
    cwd: snapshot.root,
    args: [
      "format",
      "--root",
      snapshot.root,
      "--stdin-filename",
      snapshot.filename,
      "--mode",
      mode,
      "-",
    ],
    input: snapshot.text,
  };
}
