// @ts-check
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";

/**
 * @typedef {{
 *   version: string,
 *   scripts?: unknown,
 *   devDependencies?: unknown,
 *   packageManager?: unknown,
 *   engines: { vscode: string, node?: string },
 *   files?: string[],
 *   [key: string]: unknown,
 * }} ExtensionManifest
 */

/**
 * @typedef {{
 *   licenses: Record<string, string>,
 *   [key: string]: unknown,
 * }} SourceNotice
 */

export const root = fileURLToPath(new URL("../../", import.meta.url));
export const extension = fileURLToPath(new URL("../", import.meta.url));
/** @type {ExtensionManifest} */
export const manifest = JSON.parse(
  readFileSync(new URL("../package.json", import.meta.url), "utf8"),
);
/** @type {Record<string, [string, string]>} */
export const targets = JSON.parse(
  readFileSync(new URL("./targets.json", import.meta.url), "utf8"),
);
export const sourceName = `saltbox-lint_${manifest.version}_source.tar.gz`;
export const oniguruma = {
  version: "6.9.10",
  url: "https://github.com/kkos/oniguruma/releases/download/v6.9.10/onig-6.9.10.tar.gz",
  sha256: "2a5cfc5ae259e4e97f86b68dfffc152cdaffe94e2060b770cb827238d769fc05",
};
/**
 * @param {string | NodeJS.ArrayBufferView} bytes
 * @returns {string}
 */
export function sha256(bytes) {
  return createHash("sha256").update(bytes).digest("hex");
}
/**
 * @param {string} command
 * @param {readonly string[]} args
 * @param {Partial<import("node:child_process").SpawnSyncOptionsWithStringEncoding>} [options]
 * @returns {string}
 */
export function run(command, args, options = {}) {
  const result = spawnSync(command, args, {
    cwd: root,
    encoding: "utf8",
    maxBuffer: 32 * 1024 * 1024,
    shell: false,
    ...options,
  });
  if (result.error) throw result.error;
  if (result.status !== 0)
    throw new Error(
      `${command} exited ${result.status}\n${result.stdout ?? ""}${result.stderr ?? ""}`,
    );
  return result.stdout ?? "";
}
