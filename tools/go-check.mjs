// Local and native checks share the current project source boundary.
import { cpSync, mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { ownedCommand } from "../extension/scripts/owned-command.mjs";

import {
  sourceFiles,
  packages,
  maintainedModules,
  packageOptions,
  selectPackages,
} from "./go-source.mjs";

const root = process.cwd();
const interruption = new AbortController();
const forwardSignal = (signal) => interruption.abort(new Error(signal));
// Keep signals handled while a synchronous source snapshot is being copied.
// Once the child starts, forward interruption and join it before cleanup.
process.on("SIGINT", forwardSignal);
process.on("SIGTERM", forwardSignal);

function run(command, args, cwd = root) {
  return ownedCommand(command, args, {
    phase: "project Go check",
    cwd,
    stdio: "inherit",
    signal: interruption.signal,
    returnExitCode: true,
  });
}

async function tidy(files) {
  // tidy discovers directories itself and has no package-list argument.
  // Copy current bytes, including embeds and local module replacements, rather
  // than checking an index/commit snapshot or rewriting installed dependencies.
  const snapshot = mkdtempSync(join(tmpdir(), "saltbox-lint-go-tidy-"));
  try {
    for (const file of files) {
      const target = join(snapshot, file);
      mkdirSync(dirname(target), { recursive: true });
      cpSync(file, target);
    }
    let result = await run("go", ["mod", "tidy", "-diff"], snapshot);
    for (const module of maintainedModules(files)) {
      if (result) break;
      result = await run(
        "go",
        ["mod", "tidy", "-diff"],
        join(snapshot, module.directory),
      );
    }
    return result;
  } finally {
    rmSync(snapshot, { recursive: true, force: true });
  }
}

try {
  const { options, rest } = packageOptions(process.argv.slice(2));
  const [command, ...args] = rest;
  if (!command)
    throw new Error(
      "Usage: node tools/go-check.mjs tidy | [--only=PACKAGES | --except=PACKAGES] COMMAND ARGS...",
    );
  if (command === "tidy" && (options.only.length || options.except.length))
    throw new Error("tidy checks whole modules and takes no package options");
  const files = await sourceFiles(interruption.signal);
  let result =
    command === "tidy"
      ? await tidy(files)
      : await run(command, [
          ...args,
          ...selectPackages(
            await packages(files, interruption.signal),
            options,
          ),
        ]);
  // Maintained modules run with the unfiltered or --except share, so a split
  // still runs each of their packages once.
  if (command !== "tidy" && !options.only.length) {
    for (const module of maintainedModules(files)) {
      if (result) break;
      result = await run(
        command,
        [...args, ...module.packages],
        join(root, module.directory),
      );
    }
  }
  process.exitCode = result;
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  process.removeListener("SIGINT", forwardSignal);
  process.removeListener("SIGTERM", forwardSignal);
}
