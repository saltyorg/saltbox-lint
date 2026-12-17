// @ts-check
import { spawnSync } from "node:child_process";
import { root } from "./release-inputs.mjs";

/** @param {string} executable @param {string} version @param {string} target */
export function smokeBinary(executable, version, target) {
  const prebuilt = process.env.SALTBOX_SMOKE_BINARY;
  const command = prebuilt || "go";
  const args = prebuilt
    ? [executable, version, target]
    : ["run", "./tools/smokebinary", executable, version, target];
  const result = spawnSync(command, args, {
    cwd: root,
    stdio: "inherit",
    shell: false,
    windowsHide: true,
    timeout: 120_000,
  });
  if (result.error) throw result.error;
  if (result.status !== 0)
    throw new Error(`smokebinary exited ${result.status ?? result.signal}`);
}
