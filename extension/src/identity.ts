import { realpath } from "node:fs/promises";
import { realpathSync } from "node:fs";
import * as path from "node:path";
import { sourcePath } from "./protocol.ts";
// A regular file with this name opts a configured source root in.
export const rootMarker = ".saltbox-lint";
export interface Identity {
  root: string;
  filename: string;
  path: string;
}
// Identity refusal is distinct from an unexpected filesystem or CLI failure.
export class SourceIdentityError extends Error {}
export function unavailableSource(error: unknown): boolean {
  const code = (error as NodeJS.ErrnoException | undefined)?.code;
  return (
    error instanceof SourceIdentityError ||
    code === "ENOENT" ||
    code === "ENOTDIR"
  );
}
export async function canonicalRoot(
  folder: string,
  override: string,
): Promise<string> {
  return realpath(path.resolve(folder, override || "."));
}
export interface IdentityAdapters {
  path?: Pick<
    typeof path,
    "dirname" | "basename" | "join" | "relative" | "sep"
  >;
  realpath?: (filename: string) => Promise<string>;
  realpathSyncNative?: (filename: string) => string;
}
export async function identify(
  root: string,
  filename: string,
  adapters: IdentityAdapters = {},
): Promise<Identity> {
  const pathOps = adapters.path ?? path;
  const resolveReal = adapters.realpath ?? realpath;
  let canonical: string;
  try {
    canonical = await resolveReal(filename);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    canonical = pathOps.join(
      await resolveReal(pathOps.dirname(filename)),
      pathOps.basename(filename),
    );
  }
  return sourceIdentity(root, canonical, pathOps);
}
export function identifyNow(
  root: string,
  filename: string,
  adapters: IdentityAdapters = {},
): Identity {
  const pathOps = adapters.path ?? path;
  const resolveReal = adapters.realpathSyncNative ?? realpathSync.native;
  let canonical: string;
  try {
    // Match promises.realpath's native spelling, including Windows drive case.
    canonical = resolveReal(filename);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    canonical = pathOps.join(
      resolveReal(pathOps.dirname(filename)),
      pathOps.basename(filename),
    );
  }
  return sourceIdentity(root, canonical, pathOps);
}
function sourceIdentity(
  root: string,
  canonical: string,
  pathOps: Pick<typeof path, "relative" | "sep"> = path,
): Identity {
  const relative = pathOps
    .relative(root, canonical)
    .split(pathOps.sep)
    .join("/");
  try {
    sourcePath(relative);
  } catch {
    throw new SourceIdentityError(
      "Source is outside the configured source root",
    );
  }
  return { root, filename: canonical, path: relative };
}
export async function resolveSource(
  root: string,
  relative: string,
  adapters: IdentityAdapters = {},
): Promise<string> {
  sourcePath(relative);
  const identity = await identify(
    root,
    path.resolve(root, ...relative.split("/")),
    adapters,
  );
  if (identity.path !== relative) throw new Error("Source identity changed");
  return identity.filename;
}

export function templatePath(filename: string): boolean {
  // Classify native Windows filenames without changing their disk identity.
  filename = filename.replaceAll("\\", "/");
  return (
    /(?:^|\/)(?:resources\/)?roles\/[^/]+\/templates\//.test(filename) ||
    /(?:^|\/)resources\/templates\//.test(filename) ||
    filename.endsWith(".j2")
  );
}
