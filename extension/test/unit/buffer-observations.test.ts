import assert from "node:assert/strict";
import { test } from "node:test";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join, relative } from "node:path";
import type { ProcessRequest } from "../../src/process.ts";
import type { AnalysisRecord } from "../../src/protocol.ts";
import { hash } from "../../src/protocol.ts";
import {
  fixtureUri,
  withNavigationFixture,
} from "../support/navigation-fixture.ts";
import { fileClock, settleFiles } from "../support/file-clock.ts";

// Read by the open target's own check but not by its saved analysis, as an
// alias's spelled-role task configures a template opened through that alias
// while a folder scan analyzes the template only under its canonical path.
const contextPath = "roles/origin/tasks/main.yml";

/**
 * One source per selected path. A buffer check of `buffered` also reads
 * `contextPath`; a saved analysis of the same source does not.
 */
async function wire(request: ProcessRequest, buffered: string) {
  if (request.args[0] === "--version") return "fixture backend\n";
  if (request.args[0] === "rules")
    return JSON.stringify({ schema_version: 1, rules: [] });
  assert.equal(request.args[0], "check");
  const root = request.args[request.args.indexOf("--root") + 1];
  const bytesOf = (path: string) => readFile(join(root, ...path.split("/")));
  const paths =
    request.input !== undefined
      ? [
          relative(
            root,
            request.args[request.args.indexOf("--stdin-filename") + 1],
          ).replaceAll("\\", "/"),
        ]
      : request.args.slice(request.args.indexOf("--") + 1).includes(".")
        ? [buffered, contextPath]
        : request.args.slice(request.args.indexOf("--") + 1);
  const sources: AnalysisRecord["sources"] = [];
  for (const path of paths) {
    const bytes =
      request.input !== undefined
        ? Buffer.from(request.input)
        : await bytesOf(path);
    const files: AnalysisRecord["sources"][number]["files"] = [
      { path, sha256: hash(bytes), state: "read" },
    ];
    if (request.input !== undefined && path === buffered)
      files.push({
        path: contextPath,
        sha256: hash(await bytesOf(contextPath)),
        state: "read",
      });
    sources.push({
      path,
      source_sha256: hash(bytes),
      files,
      identity: [],
      discovery: [],
      directories: [],
    });
  }
  return JSON.stringify({
    schema_version: 2,
    diagnostics: [],
    fixes: [],
    analysis: {
      schema_version: 1,
      root,
      generation: hash("generation"),
      complete: true,
      sources,
    },
  });
}

test(
  "a saved scan keeps an open buffer's own context reads",
  { timeout: 30000 },
  async () => {
    const timer = fileClock();
    const requests: ProcessRequest[] = [];
    let buffered = "";
    await withNavigationFixture(
      {
        schedule: timer.schedule,
        runProcess: async (request) => {
          requests.push(request);
          return wire(request, buffered);
        },
      },
      async (f) => {
        buffered = relative(f.root, f.target).replaceAll("\\", "/");
        const context = join(f.root, ...contextPath.split("/"));
        await mkdir(join(context, ".."), { recursive: true });
        await writeFile(context, "- template: {src: alias.j2}\n");
        f.setWorkspaceFolders([f.root]);
        const settle = () => settleFiles(f.editor, timer);
        await f.editor.ready();
        await settle();
        const target = f.targetDocument.asDocument();
        const bufferChecks = () =>
          requests.filter(
            (request) =>
              request.args[0] === "check" &&
              request.input !== undefined &&
              request.args.includes(f.target),
          ).length;
        const fullScans = () =>
          requests.filter(
            (request) =>
              request.args[0] === "check" &&
              request.input === undefined &&
              request.args.includes("."),
          ).length;

        await f.editor.check(target, true);
        await settle();
        // A discovery control event queues background coverage: a saved
        // scan only, which re-checks no buffer (Check Workspace would).
        const scans = fullScans();
        const checked = bufferChecks();
        const ignore = join(f.root, ".gitignore");
        await writeFile(ignore, "ignored.yml\n");
        f.editor.removeFile(fixtureUri(ignore));
        await settle();
        assert.equal(fullScans(), scans + 1, "the saved scan ran");
        assert.equal(bufferChecks(), checked, "the scan alone ran");

        // The buffer's own context read still refreshes it after the scan.
        const before = bufferChecks();
        await writeFile(context, "[]\n");
        f.editor.removeFile(fixtureUri(context));
        await settle();
        assert.equal(
          bufferChecks(),
          before + 1,
          "a change to the buffer's context re-checks it after a saved scan",
        );
      },
      { acceptedOperations: ["check", "--version", "rules"] },
    );
  },
);
