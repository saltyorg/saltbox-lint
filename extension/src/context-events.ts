import type * as vscode from "vscode";
import { lstat, readFile, realpath, stat } from "node:fs/promises";
import type { BigIntStats } from "node:fs";
import * as path from "node:path";
import type { Dependencies } from "./dependencies.ts";
import type { MarkedRoots } from "./roots.ts";
import { contentFingerprint, observationFingerprint } from "./observations.ts";
import type { SourceOwner } from "./snapshot-authority.ts";
import type { VscodeApi } from "./vscode-runtime.ts";

// Asynchronous observations of a changed context file. realpath from
// node:fs/promises resolves through the native implementation.
export interface ContextFileSystem {
  lstat(path: string, options: { bigint: true }): Promise<BigIntStats>;
  stat(path: string, options: { bigint: true }): Promise<BigIntStats>;
  realpath(path: string): Promise<string>;
  readFile(path: string): Promise<Uint8Array>;
}

export const defaultContextFiles: ContextFileSystem = {
  lstat: (filename, options) => lstat(filename, options),
  stat: (filename, options) => stat(filename, options),
  realpath: (filename) => realpath(filename),
  readFile: (filename) => readFile(filename),
};

export interface ContextTarget {
  folder: vscode.WorkspaceFolder;
  key: string;
  root: string;
  relative: string;
  known?: SourceOwner;
  kind: "read" | "metadata" | undefined;
  dependent: boolean;
}

// Whether a path.relative() result leaves its base directory.
export function escapes(relative: string): boolean {
  return (
    relative === ".." ||
    relative.startsWith(`..${path.sep}`) ||
    path.isAbsolute(relative)
  );
}

export function resolveContextTarget(
  folder: vscode.WorkspaceFolder,
  uri: vscode.Uri,
  roots: Pick<MarkedRoots, "get">,
  sourceOwners: ReadonlyMap<string, SourceOwner>,
  dependencies: Pick<Dependencies, "observationKind">,
  api: VscodeApi,
): ContextTarget | undefined {
  const key = folder.uri.toString();
  const root = roots.get(key);
  if (!root) return;
  const known = sourceOwners.get(uri.toString());
  let relative =
    known?.root === root
      ? known.path
      : path.relative(root, uri.fsPath).split(path.sep).join("/");
  if (
    relative === ".." ||
    relative.startsWith("../") ||
    path.isAbsolute(relative)
  ) {
    const configured = path.resolve(
      folder.uri.fsPath,
      api.workspace
        .getConfiguration("saltboxLint", folder.uri)
        .get<string>("root", "") || ".",
    );
    relative = path.relative(configured, uri.fsPath).split(path.sep).join("/");
  }
  if (
    !relative ||
    relative === ".." ||
    relative.startsWith("../") ||
    path.isAbsolute(relative)
  )
    return;
  return {
    folder,
    key,
    root,
    relative,
    known: known?.root === root ? known : undefined,
    kind: dependencies.observationKind(key, relative),
    dependent: false,
  };
}

// The most specific active root that contains a file owns its event, even
// when the innermost workspace folder is unmarked. Other active roots are
// notified only when their recorded analysis observes the path, and only
// for the sources they own; the owner's own requests are left in place.
export function resolveContextTargets(
  uri: vscode.Uri,
  roots: Pick<MarkedRoots, "folder" | "get">,
  sourceOwners: ReadonlyMap<string, SourceOwner>,
  dependencies: Pick<Dependencies, "observationKind" | "tracks">,
  api: VscodeApi,
): ContextTarget[] {
  const owner = roots.folder(uri);
  if (!owner) return [];
  const ownerKey = owner.uri.toString();
  // An unmarked folder's own addition or removal is a root refresh, not a
  // file event for an enclosing root.
  if (!roots.get(ownerKey) && uri.toString() === ownerKey) return [];
  const candidates: ContextTarget[] = [];
  for (const folder of api.workspace.workspaceFolders ?? []) {
    const target = resolveContextTarget(
      folder,
      uri,
      roots,
      sourceOwners,
      dependencies,
      api,
    );
    if (target) candidates.push(target);
  }
  const primary = roots.get(ownerKey)
    ? (candidates.find((target) => target.key === ownerKey) ??
      resolveContextTarget(owner, uri, roots, sourceOwners, dependencies, api))
    : candidates.sort((a, b) => b.root.length - a.root.length)[0];
  if (!primary) return [];
  return [
    primary,
    ...candidates
      .filter(
        (target) =>
          target.key !== primary.key &&
          dependencies.tracks(target.key, target.relative),
      )
      .map((target) => ({ ...target, dependent: true })),
  ];
}

export async function observeContextFingerprint(
  uri: vscode.Uri,
  { root, relative, known, kind }: ContextTarget,
  files: ContextFileSystem,
  nextUnstableRevision: () => number,
): Promise<string> {
  try {
    // Known aliases share the canonical dependency key and its observation.
    // A retargeted alias must still invalidate the old owner instead of
    // borrowing an unchanged fingerprint from its previous destination.
    const filename =
      known && (await files.realpath(uri.fsPath)) === known.filename
        ? known.filename
        : uri.fsPath;
    const fileStat = await files.lstat(filename, { bigint: true });
    const target = fileStat.isSymbolicLink()
      ? await files.stat(filename, { bigint: true })
      : undefined;
    let fingerprint = observationFingerprint(fileStat, target);
    const marker = /^(saltbox|sandbox)\.ya?ml$/.test(relative);
    if (
      (target ?? fileStat).isFile() &&
      kind !== "metadata" &&
      (!marker || kind === "read")
    ) {
      const actual = path.relative(root, await files.realpath(uri.fsPath));
      if (escapes(actual)) fingerprint += ":escaped";
      else
        fingerprint = contentFingerprint(
          fileStat,
          await files.readFile(filename),
          target,
        );
      const after = await files.lstat(filename, { bigint: true });
      const afterTarget = after.isSymbolicLink()
        ? await files.stat(filename, { bigint: true })
        : undefined;
      if (
        observationFingerprint(fileStat, target) !==
        observationFingerprint(after, afterTarget)
      )
        fingerprint += `:unstable:${nextUnstableRevision()}`;
    }
    if (
      filename !== uri.fsPath &&
      (await files.realpath(uri.fsPath)) !== filename
    )
      fingerprint += `:unstable:${nextUnstableRevision()}`;
    return fingerprint;
  } catch {
    return "unavailable";
  }
}
