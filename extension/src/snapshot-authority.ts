import type * as vscode from "vscode";
import { stat } from "node:fs/promises";
import { realpathSync, statSync } from "node:fs";
import { identify, templatePath, type Identity } from "./identity.ts";
import {
  logicalSourceCurrent,
  sourceOriginCurrentNow,
  type LogicalSource,
  type OriginFileAdapters,
} from "./observations.ts";
import { hash, type SnapshotIndex } from "./protocol.ts";
import type { WritableGuard, WritableStage } from "./writable-trace.ts";

export type { WritableGuard, WritableStage } from "./writable-trace.ts";

// Supplied only by the ownership test for its existing invocation. Normal
// extension callbacks leave this absent; no observation channel is installed.
export type WritableStageCollector = (
  stage: WritableStage,
  guard?: WritableGuard,
) => void;

export function writableStage(
  collect: WritableStageCollector | undefined,
  stage: WritableStage,
  guard?: WritableGuard,
): void {
  try {
    collect?.(stage, guard);
  } catch {
    // Test evidence must not replace a product result or error.
  }
}

export interface SourceOwner extends Identity {
  physical?: boolean;
  logical?: LogicalSource;
}

export interface Snapshot extends Identity {
  logical?: LogicalSource;
  sourceFilename: string;
  markerFingerprint: string;
  uri: vscode.Uri;
  version: number;
  text: string;
  hash: string;
  folder: string;
  rootRevision: number;
  documentRevision: number;
  dependencyRevision: number;
  index: SnapshotIndex;
}

export interface SnapshotAuthorityState {
  eligible(document: vscode.TextDocument): boolean;
  writable(document: vscode.TextDocument): boolean;
  rootFor(folder: string): string | undefined;
  refreshRoot(folder: string): Promise<void>;
  rootRevision(folder: string): number;
  documentRevision(document: vscode.TextDocument): number;
  dependencyRevision(folder: string, sourcePath: string): number;
  statFile?: typeof stat;
  files?: OriginFileAdapters;
}

export function isSnapshotCurrent(
  state: SnapshotAuthorityState,
  document: vscode.TextDocument,
  snapshot: Snapshot,
): boolean {
  return (
    state.eligible(document) &&
    state.rootFor(snapshot.folder) === snapshot.root &&
    snapshot.rootRevision === state.rootRevision(snapshot.folder) &&
    snapshot.documentRevision === state.documentRevision(document) &&
    snapshot.dependencyRevision ===
      state.dependencyRevision(snapshot.folder, snapshot.path) &&
    document.version === snapshot.version &&
    hash(document.getText()) === snapshot.hash
  );
}

export function verifyWritableSnapshotNow(
  state: SnapshotAuthorityState,
  document: vscode.TextDocument,
  snapshot: Snapshot,
): boolean {
  try {
    const files = state.files;
    // Awaited observations do not grant writes. Check the original URI and
    // physical presence again at the return or application boundary.
    return (
      isSnapshotCurrent(state, document, snapshot) &&
      state.writable(document) &&
      !templatePath(snapshot.filename) &&
      !templatePath(snapshot.path) &&
      sourceOriginCurrentNow(snapshot, files) &&
      (files?.realpathSyncNative ?? realpathSync.native)(snapshot.root) ===
        snapshot.root &&
      (!!snapshot.logical ||
        (files?.statSync
          ? files.statSync(snapshot.sourceFilename, { bigint: true })
          : statSync(snapshot.sourceFilename)
        ).isFile())
    );
  } catch {
    return false;
  }
}

export async function verifyWritableSnapshot(
  state: SnapshotAuthorityState,
  document: vscode.TextDocument,
  snapshot: Snapshot,
): Promise<boolean> {
  if (
    !isSnapshotCurrent(state, document, snapshot) ||
    !state.writable(document)
  )
    return false;
  await state.refreshRoot(snapshot.folder);
  const files = state.files;
  try {
    // Filesystem notifications may still be queued. Resolve the original
    // spelling again rather than granting writes from its remembered owner.
    const source = snapshot.logical
      ? undefined
      : await (
          state.statFile ??
          (files?.stat
            ? (filename: string) => files.stat!(filename, { bigint: true })
            : stat)
        )(snapshot.sourceFilename);
    const identity = await identify(
      snapshot.root,
      snapshot.sourceFilename,
      files,
    );
    return (
      (snapshot.logical
        ? await logicalSourceCurrent(snapshot.logical, files)
        : source!.isFile()) &&
      isSnapshotCurrent(state, document, snapshot) &&
      state.rootFor(snapshot.folder) === snapshot.root &&
      identity.filename === snapshot.filename &&
      identity.path === snapshot.path &&
      !templatePath(identity.filename) &&
      !templatePath(identity.path) &&
      verifyWritableSnapshotNow(state, document, snapshot)
    );
  } catch {
    // A missing, escaping or inaccessible source cannot authorize an edit.
    return false;
  }
}
