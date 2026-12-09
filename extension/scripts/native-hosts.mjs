// @ts-check
import { downloadAndUnzipVSCode } from "@vscode/test-electron";
import { randomUUID } from "node:crypto";
import { linkSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { manifest } from "./release-inputs.mjs";
import { extensionDirectory, runHostProfile } from "./host-launcher.mjs";
import { hostModes, hostVersions } from "./host-matrix.mjs";

export { hostModes, hostVersions } from "./host-matrix.mjs";

/** @typedef {"not_run" | "running" | "passed" | "failed"} ProfileStatus */
/** @typedef {{version: string, mode: string, status: ProfileStatus}} ProfileResult */
/** @typedef {{stage: "download" | "profile", version: string, mode?: string}} MatrixFailure */
/** @typedef {{schemaVersion: 1, target: string, commit: string, runId: string, attempt: string, versions: readonly string[], modes: readonly string[], profiles: ProfileResult[], status: "running" | "passed" | "failed", failure?: MatrixFailure}} HostResults */
/** @typedef {{write: typeof writeFileSync, link: typeof linkSync, rename: typeof renameSync, remove: typeof rmSync}} ResultsIO */

const resultsIO = Object.freeze({
  write: writeFileSync,
  link: linkSync,
  rename: renameSync,
  remove: rmSync,
});

// Infrastructure retry for the pinned editor download only. The SDK retries
// its archive transfer but not its version lookup, and a GitHub runner without
// IPv6 fails that lookup outright when one IPv4 SYN is late (Node abandons the
// attempt after its 250 ms happy-eyeballs timeout). Editor profiles are never
// retried; a profile failure is terminal.
export const downloadRetryDelaysMs = Object.freeze([10000, 30000]);

/** @param {number} milliseconds @returns {Promise<void>} */
function wait(milliseconds) {
  return new Promise((resolveWait) => setTimeout(resolveWait, milliseconds));
}

/** @param {unknown} error @returns {string} */
function describeFailure(error) {
  if (error instanceof AggregateError && error.errors.length)
    return error.errors.map(describeFailure).join("; ");
  if (error instanceof Error) return error.message || String(error);
  return String(error);
}

/**
 * @param {string} version
 * @param {{download: (version: string) => Promise<string>, retryDelay: (milliseconds: number) => Promise<void>, warn: (message: string) => void}} dependencies
 * @returns {Promise<string>}
 */
async function downloadEditor(version, { download, retryDelay, warn }) {
  const attempts = downloadRetryDelaysMs.length + 1;
  /** @type {unknown[]} */
  const failures = [];
  for (const delay of [...downloadRetryDelaysMs, undefined]) {
    try {
      return await download(version);
    } catch (error) {
      failures.push(error);
      if (delay === undefined) break;
      warn(
        `VS Code ${version} download attempt ${failures.length} of ${attempts} failed; ` +
          `retrying the download in ${delay / 1000} s: ${describeFailure(error)}`,
      );
      await retryDelay(delay);
    }
  }
  throw new AggregateError(
    failures,
    `VS Code ${version} download failed after ${attempts} attempts`,
    { cause: failures[0] },
  );
}

/** @param {string | undefined} filename @param {ResultsIO} io */
function resultRecorder(filename, io) {
  let published = false;
  /** @param {HostResults} result */
  return (result) => {
    if (filename === undefined) return;
    const temporary = `${filename}.${randomUUID()}.tmp`;
    let created = false;
    let failed = false;
    /** @type {unknown} */
    let failure;
    try {
      // Exclusive creation and publication preserve another writer's file.
      created = true;
      try {
        io.write(temporary, JSON.stringify(result) + "\n", {
          encoding: "utf8",
          flag: "wx",
        });
      } catch (error) {
        // EEXIST from exclusive creation belongs to another writer.
        if (
          error instanceof Error &&
          "code" in error &&
          error.code === "EEXIST"
        )
          created = false;
        throw error;
      }
      if (published) io.rename(temporary, filename);
      else io.link(temporary, filename);
      published = true;
    } catch (error) {
      failed = true;
      failure = error;
    }
    if (created) {
      try {
        io.remove(temporary, { force: true });
      } catch (error) {
        failure = failed
          ? new AggregateError(
              [failure, error],
              "Editor result reporting and temporary cleanup failed",
              { cause: failure },
            )
          : error;
        failed = true;
      }
    }
    if (failed) throw failure;
  };
}

/**
 * @param {NodeJS.ProcessEnv} env
 * @param {{version: string, mode: string, executable: string, vsix?: string}} profile
 */
export function profileEnvironment(env, { version, mode, executable, vsix }) {
  return {
    ...env,
    VSCODE_EXECUTABLE_PATH: executable,
    SALTBOX_TEST_EXPECTED_VSCODE_VERSION: version,
    SALTBOX_TEST_HOST_MODE: mode,
    SALTBOX_TEST_VSIX: vsix,
    SALTBOX_TEST_REGRESSIONS: mode === "regressions" ? "1" : "0",
    SALTBOX_TEST_MARKERS: mode === "markers" ? "1" : "0",
    SALTBOX_TEST_PROFILE: "0",
    SALTBOX_TEST_QUALIFICATION: "0",
    SALTBOX_TEST_DEPENDENCIES: mode === "dependencies" ? "1" : "0",
    SALTBOX_TEST_QUEUE: mode === "queue" ? "1" : "0",
    SALTBOX_TEST_SAVE_SCOPE: [
      "save-scope",
      "dependencies",
      "queue",
      "active-project-cache",
    ].includes(mode)
      ? "1"
      : "0",
    SALTBOX_TEST_ACTIVE_PROJECT: mode.startsWith("active-project") ? "1" : "0",
    SALTBOX_TEST_UNTRUSTED: mode === "untrusted" ? "1" : "0",
    SALTBOX_TEST_DISABLED: [
      "disabled",
      "live-performance",
      "save-scope",
      "dependencies",
      "queue",
      "active-project-cache",
    ].includes(mode)
      ? "1"
      : "0",
  };
}

/**
 * @param {{env?: NodeJS.ProcessEnv, directory?: string, platform?: string, arch?: string, packageVersion?: string, versions?: readonly string[], modes?: readonly string[], resultsFile?: string}} [configuration]
 * @param {import('./host-types.js').HostProfileDependencies & {download?: (version: string) => Promise<string>, retryDelay?: (milliseconds: number) => Promise<void>, warn?: (message: string) => void, profile?: typeof runHostProfile, resultsIO?: ResultsIO}} [dependencies]
 */
export async function runNativeHosts(
  {
    env = process.env,
    directory = extensionDirectory,
    platform = process.platform,
    arch = process.arch,
    packageVersion = manifest.version,
    versions = hostVersions,
    modes = hostModes,
    resultsFile,
  } = {},
  {
    download = downloadAndUnzipVSCode,
    retryDelay = wait,
    warn = (message) => console.error(message),
    profile = runHostProfile,
    resultsIO: io = resultsIO,
    ...dependencies
  } = {},
) {
  const target = `${platform}-${arch}`;
  const vsix = resolve(
    directory,
    `../dist/saltbox-lint-${packageVersion}-${target}.vsix`,
  );
  /** @type {HostResults} */
  const result = {
    schemaVersion: 1,
    target,
    commit: env.GITHUB_SHA ?? "",
    runId: env.GITHUB_RUN_ID ?? "",
    attempt: env.GITHUB_RUN_ATTEMPT ?? "",
    status: "running",
    versions: [...versions],
    modes: [...modes],
    profiles: versions.flatMap((version) =>
      modes.map((mode) => ({ version, mode, status: "not_run" })),
    ),
  };
  const record = resultRecorder(resultsFile, io);
  /** @param {unknown} primary @param {MatrixFailure} failure @returns {never} */
  const recordFailure = (primary, failure) => {
    result.status = "failed";
    result.failure = failure;
    try {
      record(result);
    } catch (reporting) {
      throw new AggregateError(
        [primary, reporting],
        "Editor acceptance and result reporting failed",
        { cause: primary },
      );
    }
    throw primary;
  };
  record(result);
  let index = 0;
  for (const version of versions) {
    let executable;
    try {
      executable = await downloadEditor(version, {
        download,
        retryDelay,
        warn,
      });
    } catch (error) {
      recordFailure(error, { stage: "download", version });
    }
    for (const mode of modes) {
      const entry = result.profiles[index++];
      entry.status = "running";
      record(result);
      try {
        await profile(
          {
            directory,
            env: profileEnvironment(env, { version, mode, executable, vsix }),
          },
          dependencies,
        );
      } catch (error) {
        entry.status = "failed";
        recordFailure(error, { stage: "profile", version, mode });
      }
      entry.status = "passed";
      record(result);
    }
  }
  result.status = "passed";
  record(result);
}

/**
 * Reproduce cold diagnostics in fresh, joined profiles. A failed sample is
 * terminal; later samples must never replace its verdict or evidence.
 * @param {{resultsFile: string, samples?: number} & Parameters<typeof runNativeHosts>[0]} configuration
 * @param {Parameters<typeof runNativeHosts>[1]} [dependencies]
 */
export async function runColdDiagnostics(
  { samples = 20, resultsFile, ...configuration },
  dependencies,
) {
  if (!Number.isSafeInteger(samples) || samples < 1 || samples > 100)
    throw new Error(
      "Cold diagnostics samples must be an integer from 1 to 100",
    );
  if (!resultsFile) throw new Error("Cold diagnostics requires a results file");
  for (let sample = 1; sample <= samples; sample++) {
    console.log(`SALTBOX_COLD_DIAGNOSTICS ${sample}/${samples}`);
    await runNativeHosts(
      {
        ...configuration,
        modes: ["diagnostics"],
        resultsFile: `${resultsFile}.cold-${sample}.json`,
      },
      dependencies,
    );
  }
}
