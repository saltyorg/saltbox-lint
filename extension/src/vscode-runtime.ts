import type * as vscode from "vscode";

export type VscodeApi = typeof vscode;

let cached: VscodeApi | undefined;

/**
 * Loads the VS Code host API lazily when no per-instance test adapter is
 * injected. Inside esbuild CommonJS bundles running in VS Code, native
 * `require("vscode")` resolves the host module. In standalone Node unit tests,
 * callers inject a per-instance `vscode` adapter so this is never called.
 */
export function runtimeVscode(): VscodeApi {
  if (!cached) {
    if (typeof require !== "function")
      throw new Error(
        "VS Code API is unavailable outside the extension host; inject a vscode adapter",
      );
    cached = require("vscode") as VscodeApi;
  }
  return cached;
}
