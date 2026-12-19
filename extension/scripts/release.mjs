// @ts-check
import { cpSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  root,
  extension,
  manifest,
  sourceName,
  run,
  sha256,
} from "./release-inputs.mjs";
import { createSource, filesIn } from "./source.mjs";
import { packageTargets } from "./package.mjs";
import { verifyCLIArchives } from "./verify-package.mjs";
import { resolveStableTag } from "./verify-release.mjs";

if (process.platform !== "linux")
  throw new Error(
    "Release packaging runs on Linux to preserve ZIP executable modes",
  );
const stable = process.argv.includes("--stable");
// The Makefile owns the GoReleaser pin and passes its installed path.
const goreleaser = process.env.SALTBOX_GORELEASER;
if (!goreleaser)
  throw new Error(
    "SALTBOX_GORELEASER must name the Makefile-pinned GoReleaser; run make snapshot or make release-artifacts",
  );
if (stable) {
  // Several tags may name one commit; GoReleaser must use the selected one.
  process.env.GORELEASER_CURRENT_TAG = resolveStableTag(process.env, (args) =>
    run("git", args),
  );
  if (run("git", ["status", "--porcelain", "--untracked-files=no"]).trim())
    throw new Error("Stable artifacts require a clean tracked worktree");
}
process.env.SALTBOX_RELEASE_KIND = stable ? "stable" : "snapshot";
process.env.SALTBOX_RELEASE_VERSION = manifest.version;
run(process.execPath, ["scripts/build.mjs"], {
  cwd: extension,
  stdio: "inherit",
});
const source = await createSource();
// GoReleaser owns dist/ and cleans it. Preserve the source outside dist until it finishes.
run(
  goreleaser,
  ["release", "--clean", ...(stable ? ["--skip=publish"] : ["--snapshot"])],
  { stdio: "inherit" },
);
cpSync(join(source, sourceName), join(root, "dist", sourceName));
cpSync(join(source, "SOURCE.json"), join(root, "dist/SOURCE.json"));
await verifyCLIArchives(
  join(root, "dist"),
  JSON.parse(readFileSync(join(source, "SOURCE.json"), "utf8")),
);
const packages = await packageTargets(source);
writeFileSync(
  join(root, "dist/vsix-artifacts.json"),
  JSON.stringify(
    {
      ...JSON.parse(readFileSync(join(source, "SOURCE.json"), "utf8")),
      packages,
    },
    null,
    2,
  ) + "\n",
);
// Cover the final adjacent source, CLI archives, VSIXs and provenance after packaging.
const names = filesIn(join(root, "dist")).filter(
  (path) =>
    !path.includes("/") &&
    (path.endsWith(".vsix") ||
      path.endsWith(".tar.gz") ||
      path.endsWith(".zip") ||
      ["SOURCE.json", "vsix-artifacts.json"].includes(path)),
);
writeFileSync(
  join(root, "dist/checksums.txt"),
  names
    .map(
      (path) => `${sha256(readFileSync(join(root, "dist", path)))}  ${path}\n`,
    )
    .join(""),
);
console.log(
  `Verified ${packages.length} platform VSIXs and matching ${sourceName} (${process.env.SALTBOX_RELEASE_KIND})`,
);
