import assert from "node:assert/strict";
import { test } from "node:test";
import { mkdir, readFile, symlink, writeFile } from "node:fs/promises";
import { join, relative } from "node:path";
import type { Dependencies } from "../../src/dependencies.ts";
import type { ProcessRequest } from "../../src/process.ts";
import type { AnalysisRecord } from "../../src/protocol.ts";
import { hash } from "../../src/protocol.ts";
import {
  fixtureUri,
  withNavigationFixture,
  type FixtureDocument,
  type NavigationFixture,
} from "../support/navigation-fixture.ts";
import { fileClock, settleFiles } from "../support/file-clock.ts";

// Read by the open target's own check but not by its saved analysis, as an
// alias's spelled-role task configures a template opened through that alias
// while a folder scan analyzes the template only under its canonical path.
const contextPath = "roles/origin/tasks/main.yml";

/**
 * One source per selected path; a whole-folder scan analyzes `buffered`. A
 * buffer check of `buffered` also reads `contextPath`; a saved analysis of
 * the same source does not.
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
        ? [buffered]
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

interface Context {
  f: NavigationFixture;
  requests: ProcessRequest[];
  settle(): Promise<void>;
  /** The dependency graph that the editor under test owns. */
  dependencies: Dependencies;
  /** Changes a root discovery control, which queues background coverage. */
  touchControl(): Promise<void>;
  bufferChecks(filename: string): number;
  fullScans(): number;
}

/**
 * The open target's canonical file is the buffered source. Workspace folders
 * are the root itself, or the given folders below it with the root two
 * levels up.
 */
async function withBuffers(
  body: (context: Context) => Promise<void>,
  folders?: readonly string[],
) {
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
      f.setWorkspaceFolders(
        folders ? folders.map((folder) => join(f.root, folder)) : [f.root],
      );
      const settle = () => settleFiles(f.editor, timer);
      await f.editor.ready();
      await settle();
      let control = 0;
      await body({
        f,
        requests,
        settle,
        dependencies: (f.editor as unknown as { dependencies: Dependencies })
          .dependencies,
        async touchControl() {
          const ignore = join(f.root, ".gitignore");
          await writeFile(ignore, `ignored-${++control}.yml\n`);
          f.editor.removeFile(fixtureUri(ignore));
          await settle();
        },
        bufferChecks: (filename) =>
          requests.filter(
            (request) =>
              request.args[0] === "check" &&
              request.input !== undefined &&
              request.args.includes(filename),
          ).length,
        fullScans: () =>
          requests.filter(
            (request) =>
              request.args[0] === "check" &&
              request.input === undefined &&
              request.args.includes("."),
          ).length,
      });
    },
    {
      acceptedOperations: ["check", "--version", "rules"],
      settings: new Map(folders ? [["root", "../.."]] : []),
    },
  );
}

const key = (filename: string) => fixtureUri(filename).toString();

test(
  "a saved scan keeps an open buffer's own context reads",
  { timeout: 30000 },
  async () => {
    await withBuffers(
      async ({ f, settle, touchControl, bufferChecks, fullScans }) => {
        const target = f.targetDocument.asDocument();
        await f.editor.check(target, true);
        await settle();
        // A discovery control event queues background coverage: a saved
        // scan only, which re-checks no buffer (Check Workspace would).
        const scans = fullScans();
        const checked = bufferChecks(f.target);
        await touchControl();
        assert.equal(fullScans(), scans + 1, "the saved scan ran");
        assert.equal(bufferChecks(f.target), checked, "the scan alone ran");

        // The buffer's own context read still refreshes it after the scan.
        const context = join(f.root, ...contextPath.split("/"));
        await writeFile(context, "[]\n");
        f.editor.removeFile(fixtureUri(context));
        await settle();
        assert.equal(
          bufferChecks(f.target),
          checked + 1,
          "a change to the buffer's context re-checks it after a saved scan",
        );
      },
    );
  },
);

test(
  "a closed tab's surviving document no longer holds its buffer's reads against a saved scan",
  { timeout: 30000 },
  async () => {
    await withBuffers(
      async ({ f, settle, dependencies, touchControl, fullScans }) => {
        const target = f.targetDocument.asDocument();
        await f.editor.check(target, true);
        await settle();
        await touchControl();
        assert.ok(
          dependencies.trackedFiles(key(f.root)).includes(contextPath),
          "control: the displayed buffer keeps its reads through a scan",
        );

        // The tab closes; the document is not disposed yet, so its owner
        // stays registered, but nothing displays the buffer's result.
        f.editor.close(target);
        const scans = fullScans();
        await touchControl();
        assert.equal(fullScans(), scans + 1, "the saved scan ran");
        assert.equal(
          dependencies.trackedFiles(key(f.root)).includes(contextPath),
          false,
          "the saved scan replaces the closed tab's buffer record",
        );
      },
    );
  },
);

test(
  "an owner displayed in another folder does not hold this folder's buffer record against its scan",
  { timeout: 30000 },
  async () => {
    // Two folders share the fixture root. The target lies in roles/target;
    // an alias of it in roles/source is a second owner of the same source.
    await withBuffers(
      async ({ f, settle, dependencies, touchControl }) => {
        const alias = join(f.root, "roles/source/defaults/alias.yml");
        await mkdir(join(alias, ".."), { recursive: true });
        await symlink(f.target, alias, "file");
        const text = await readFile(f.target, "utf8");
        const aliasDocument: FixtureDocument = f.openDocument(alias, text);
        await f.editor.check(aliasDocument.asDocument(), true);
        await f.editor.check(f.targetDocument.asDocument(), true);
        await settle();
        const sourceFolder = key(join(f.root, "roles/source"));
        const targetFolder = key(join(f.root, "roles/target"));
        assert.ok(
          dependencies.trackedFiles(sourceFolder).includes(contextPath),
          "control: the alias's buffer check is recorded in its folder",
        );
        assert.ok(
          dependencies.trackedFiles(targetFolder).includes(contextPath),
          "control: the target's buffer check is recorded in its folder",
        );

        // The alias's document closes. The target, displayed in the other
        // folder, still owns the source.
        aliasDocument.isClosed = true;
        f.editor.close(aliasDocument.asDocument());
        await touchControl();
        assert.equal(
          dependencies.trackedFiles(sourceFolder).includes(contextPath),
          false,
          "the alias's folder releases its buffer record on its next scan",
        );
        assert.ok(
          dependencies.trackedFiles(targetFolder).includes(contextPath),
          "the target's folder keeps its displayed buffer's record",
        );
      },
      ["roles/source", "roles/target"],
    );
  },
);
