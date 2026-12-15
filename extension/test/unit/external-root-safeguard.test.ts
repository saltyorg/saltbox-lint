import assert from "node:assert/strict";
import { test } from "node:test";
import {
  lstat,
  mkdir,
  readFile,
  readdir,
  realpath,
  rm,
  writeFile,
} from "node:fs/promises";
import type { BigIntStats } from "node:fs";
import { join, relative } from "node:path";
import type { ContextFileSystem } from "../../src/editor.ts";
import type { WindowFocusState } from "../../src/external-refresh.ts";
import type { ProcessRequest } from "../../src/process.ts";
import type { AnalysisRecord } from "../../src/protocol.ts";
import { hash } from "../../src/protocol.ts";
import {
  deferred,
  fixtureUri,
  withNavigationFixture,
  type NavigationFixture,
} from "../support/navigation-fixture.ts";
import { fileClock, settleFiles } from "../support/file-clock.ts";

// The fixture's file watchers never deliver, so every disk change below is a
// missed watcher event. Only the external-root safeguard can notice it.
const peerPath = "roles/peer/defaults/main.yml";
// A closed file inside the roles/target workspace folder.
const innerPath = "roles/target/tasks/main.yml";
// A template the peer reads; it is not a source itself.
const templatePath = "roles/peer/templates/config.j2";

/** Root-relative YAML files below a root, as a full scan selects them. */
async function yamlFiles(root: string, directory = root): Promise<string[]> {
  const found: string[] = [];
  for (const entry of await readdir(directory, { withFileTypes: true })) {
    const filename = join(directory, entry.name);
    if (entry.isDirectory() && entry.name !== ".git")
      found.push(...(await yamlFiles(root, filename)));
    else if (entry.isFile() && entry.name.endsWith(".yml"))
      found.push(relative(root, filename).replaceAll("\\", "/"));
  }
  return found.sort();
}

/**
 * A backend that reports one source per selected path. Each source reads
 * itself and the root-relative files `reads` lists for it.
 */
async function wire(
  request: ProcessRequest,
  reads: ReadonlyMap<string, readonly string[]>,
): Promise<string> {
  if (request.args[0] === "--version") return "fixture backend\n";
  if (request.args[0] === "rules")
    return JSON.stringify({ schema_version: 1, rules: [] });
  assert.equal(request.args[0], "check");
  const root = request.args[request.args.indexOf("--root") + 1];
  const contents = (path: string) => readFile(join(root, ...path.split("/")));
  const selected =
    request.input !== undefined
      ? [
          relative(
            root,
            request.args[request.args.indexOf("--stdin-filename") + 1],
          ).replaceAll("\\", "/"),
        ]
      : request.args.slice(request.args.indexOf("--") + 1);
  const paths = selected.includes(".") ? await yamlFiles(root) : selected;
  const sources: AnalysisRecord["sources"] = [];
  for (const path of paths) {
    const bytes =
      request.input !== undefined
        ? Buffer.from(request.input)
        : await readFile(join(root, ...path.split("/")));
    const files: AnalysisRecord["sources"][number]["files"] = [
      { path, sha256: hash(bytes), state: "read" },
    ];
    for (const read of reads.get(path) ?? [])
      files.push({
        path: read,
        sha256: hash(await contents(read)),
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

/** A window whose focus changes only when the test sets it. */
function testWindow() {
  const listeners = new Set<(state: WindowFocusState) => unknown>();
  const state = { focused: true };
  const fire = (focused: boolean) => {
    state.focused = focused;
    for (const listener of [...listeners]) listener({ focused });
  };
  return {
    window: {
      state,
      onDidChangeWindowState(listener: (state: WindowFocusState) => unknown) {
        listeners.add(listener);
        return { dispose: () => listeners.delete(listener) };
      },
    },
    regainFocus() {
      fire(false);
      fire(true);
    },
    get listeners() {
      return listeners.size;
    },
  };
}

/**
 * The context file system the editor observes through. It journals each
 * lstat and read, and can hold the next read of one file.
 */
/** The native identity of a path; a missing file keeps its spelling. */
const nativeIdentity = (path: string) => realpath(path).catch(() => path);

function observedFiles(filename: () => string) {
  const holds: {
    entered: ReturnType<typeof deferred<void>>;
    released: ReturnType<typeof deferred<void>>;
  }[] = [];
  const journal: { operation: "lstat" | "read"; path: string }[] = [];
  // Files whose lstat keeps returning an earlier result, as a filesystem with
  // coarse timestamps reports a same-size write within one clock tick. Keyed
  // by native identity, as are all path comparisons below: a spelling may
  // differ by an alias, drive-letter case or a Windows 8.3 short name.
  const frozen = new Map<string, BigIntStats>();
  let frozenReads = 0;
  const files: Partial<ContextFileSystem> = {
    lstat: async (path, options) => {
      journal.push({ operation: "lstat", path });
      const held = frozen.get(await nativeIdentity(path));
      if (held) frozenReads++;
      return held ?? lstat(path, options);
    },
    readFile: async (path) => {
      journal.push({ operation: "read", path });
      const bytes = await readFile(path);
      const hold =
        (await nativeIdentity(path)) === (await nativeIdentity(filename()))
          ? holds.shift()
          : undefined;
      if (hold) {
        hold.entered.resolve();
        await hold.released.promise;
      }
      return bytes;
    },
  };
  return {
    files,
    journal,
    /** Paths observed since the journal was last cleared. */
    touched(operation?: "lstat" | "read") {
      return journal
        .filter((entry) => !operation || entry.operation === operation)
        .map((entry) => entry.path);
    },
    /** Observed paths of the file, by any spelling, since the last clear. */
    async touchedFile(filename: string, operation?: "lstat" | "read") {
      const target = await nativeIdentity(filename);
      const found: string[] = [];
      for (const entry of journal)
        if (
          (!operation || entry.operation === operation) &&
          (await nativeIdentity(entry.path)) === target
        )
          found.push(entry.path);
      return found;
    },
    /** Reports the file's current stat for every later lstat of it. */
    async freeze(path: string) {
      frozen.set(
        await nativeIdentity(path),
        await lstat(path, { bigint: true }),
      );
    },
    /** How many lstat calls were answered with a frozen stat. */
    get frozenReads() {
      return frozenReads;
    },
    hold() {
      const hold = { entered: deferred<void>(), released: deferred<void>() };
      holds.push(hold);
      return {
        entered: hold.entered.promise,
        release: () => hold.released.resolve(),
      };
    },
  };
}

// Saved-file checks only; buffer checks of open documents read stdin.
const selections = (requests: readonly ProcessRequest[]) =>
  requests
    .filter(
      (request) => request.args[0] === "check" && request.input === undefined,
    )
    .map((request) => [...request.args])
    .map((args) => args.slice(args.indexOf("--") + 1));
const peerChecks = (requests: readonly ProcessRequest[]) =>
  selections(requests).filter((selected) => selected.includes(peerPath));
const fullScans = (requests: readonly ProcessRequest[]) =>
  selections(requests).filter((selected) => selected.includes(".")).length;

interface Context {
  f: NavigationFixture;
  requests: ProcessRequest[];
  window: ReturnType<typeof testWindow>;
  files: ReturnType<typeof observedFiles>;
  settle(): Promise<void>;
  peer: string;
  template: string;
}

/**
 * The workspace folder is roles/target, and its configured root is the
 * fixture's marked top level, two levels up. roles/peer is closed and lies
 * outside every workspace folder; the source document is open there. The
 * peer reads a template; the open target reads the peer.
 */
async function withExternalRoot(
  body: (context: Context) => Promise<void>,
  options: {
    external?: boolean;
    workspaceAlias?: boolean;
    /** Workspace folders below the fixture root; roles/target by default. */
    folders?: readonly string[];
    /** Files to create below the fixture root before the folders open. */
    create?: Readonly<Record<string, string>>;
    /** The open target reads the peer, as a role's tasks read its defaults. */
    targetReadsPeer?: boolean;
  } = {},
) {
  const external = options.external ?? true;
  const timer = fileClock();
  const requests: ProcessRequest[] = [];
  const window = testWindow();
  let peer = "";
  const files = observedFiles(() => peer);
  let fixture!: NavigationFixture;
  const reads = new Map<string, string[]>([[peerPath, [templatePath]]]);
  await withNavigationFixture(
    {
      schedule: timer.schedule,
      windowFocus: window.window,
      contextFiles: files.files,
      runProcess: async (request) => {
        requests.push(request);
        return wire(request, reads);
      },
    },
    async (f) => {
      fixture = f;
      if (options.targetReadsPeer)
        reads.set(relative(f.root, f.target).replaceAll("\\", "/"), [peerPath]);
      peer = join(f.root, ...peerPath.split("/"));
      const template = join(f.root, ...templatePath.split("/"));
      for (const [filename, text] of [
        [peer, "peer: 1\n"],
        [template, "{{ a }}\n"],
        [join(f.root, ...innerPath.split("/")), "inner: 1\n"],
        ...Object.entries(options.create ?? {}).map(([path, text]) => [
          join(f.root, ...path.split("/")),
          text,
        ]),
      ]) {
        await mkdir(join(filename, ".."), { recursive: true });
        await writeFile(filename, text);
      }
      f.setWorkspaceFolders(
        external
          ? (options.folders ?? ["roles/target"]).map((folder) =>
              join(f.root, ...folder.split("/")),
            )
          : [f.root],
      );
      const settle = () => settleFiles(fixture.editor, timer);
      await f.editor.ready();
      await settle();
      await body({ f, requests, window, files, settle, peer, template });
    },
    {
      acceptedOperations: ["check", "--version", "rules"],
      settings: new Map(external ? [["root", "../.."]] : []),
      workspaceAlias: options.workspaceAlias,
    },
  );
  assert.equal(window.listeners, 0, "disposal releases the focus listener");
}

test(
  "a focus gain re-checks only a changed closed file of an external root",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(async ({ requests, window, settle, peer }) => {
      assert.equal(fullScans(requests), 1, "startup coverage of the root");
      const start = requests.length;
      window.regainFocus();
      await settle();
      assert.equal(requests.length, start, "an unchanged root starts no check");

      await writeFile(peer, "peer: 2\n");
      await settle();
      assert.equal(peerChecks(requests).length, 0, "the watcher missed it");
      window.regainFocus();
      await settle();
      assert.deepEqual(selections(requests.slice(start)), [[peerPath]]);

      window.regainFocus();
      await settle();
      assert.equal(
        requests.length,
        start + 1,
        "the refreshed observation is current",
      );
    });
  },
);

test(
  "an unchanged focus sweep starts no check",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ requests, window, files, settle, peer }) => {
        const start = requests.length;
        files.journal.length = 0;
        window.regainFocus();
        await settle();
        assert.equal(requests.length, start);
        assert.ok(
          (await files.touchedFile(peer, "read")).length > 0,
          "the peer was hashed",
        );
      },
    );
  },
);

test(
  "a same-size write that keeps every stat field is still re-checked",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ requests, window, files, settle, peer }) => {
        // The recorded observation's stat stays what lstat reports, so only the
        // content digest shows the write.
        await files.freeze(peer);
        await writeFile(peer, "peer: 2\n");
        const start = requests.length;
        window.regainFocus();
        await settle();
        assert.ok(files.frozenReads > 0, "the sweep saw the unchanged stat");
        assert.deepEqual(selections(requests.slice(start)), [[peerPath]]);
      },
    );
  },
);

for (const via of ["a focus gain", "a watcher event"])
  test(
    `${via} re-checks the dependents of a changed non-source file`,
    { timeout: 30000 },
    async () => {
      await withExternalRoot(
        async ({ f, requests, window, settle, template }) => {
          const start = requests.length;
          await writeFile(template, "{{ b }}\n");
          // The watcher stand-in delivers the context event the sweep issues,
          // so both select the same files.
          if (via === "a focus gain") window.regainFocus();
          else f.editor.removeFile(fixtureUri(template));
          await settle();
          assert.deepEqual(
            selections(requests.slice(start)),
            [[peerPath, templatePath]],
            "the peer reads the changed template, itself a read-only primary",
          );
        },
      );
    },
  );

test(
  "a dependent's accepted read of a missed change does not hide it",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ f, requests, window, settle, peer }) => {
        await writeFile(peer, "peer: 2\n");
        // The open target reads the peer. Its accepted check records the
        // peer's new bytes, but the peer's own result still reflects
        // "peer: 1".
        await f.editor.check(f.targetDocument.asDocument(), true);
        await settle();
        assert.equal(peerChecks(requests).length, 0);
        window.regainFocus();
        await settle();
        assert.equal(
          peerChecks(requests).length,
          1,
          "a focus gain re-checks the peer whose own result predates its bytes",
        );
      },
      { targetReadsPeer: true },
    );
  },
);

test(
  "a save inside an external root re-checks its changed closed file",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(async ({ f, requests, settle, peer }) => {
      await writeFile(peer, "peer: 2\n");
      f.editor.saved(f.targetDocument.asDocument());
      await settle();
      assert.equal(peerChecks(requests).length, 1);
      assert.equal(fullScans(requests), 1);
    });
  },
);

test(
  "a save sweeps only its own folder's external root",
  { timeout: 30000 },
  async () => {
    // roles/target's root is the fixture root. other/a/b's root is other,
    // which has its own marker and a closed file outside other/a/b.
    const otherPath = "other/ext/main.yml";
    await withExternalRoot(
      async ({ f, requests, window, settle, peer }) => {
        const other = join(f.root, ...otherPath.split("/"));
        const target = relative(f.root, f.target).replaceAll("\\", "/");
        // The saved target's own check is not part of either sweep.
        const swept = (start: number) =>
          selections(requests.slice(start))
            .filter((selected) => !selected.includes(target))
            .flat()
            .sort();
        assert.equal(fullScans(requests), 2, "startup coverage of both roots");
        await writeFile(peer, "peer: 2\n");
        await writeFile(other, "other: 2\n");
        const start = requests.length;
        f.editor.saved(f.targetDocument.asDocument());
        await settle();
        assert.deepEqual(swept(start), [peerPath]);
        window.regainFocus();
        await settle();
        assert.deepEqual(swept(start), ["ext/main.yml", peerPath].sort());
      },
      {
        folders: ["roles/target", "other/a/b"],
        create: {
          "other/.saltbox-lint": "",
          "other/a/b/keep.yml": "keep: 1\n",
          [otherPath]: "other: 1\n",
        },
      },
    );
  },
);

test(
  "workspace-folder roots keep relying on their watchers",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ f, requests, window, files, settle, peer }) => {
        await writeFile(peer, "peer: 2\n");
        files.journal.length = 0;
        f.editor.saved(f.targetDocument.asDocument());
        window.regainFocus();
        await settle();
        assert.equal(
          peerChecks(requests).length,
          0,
          "the peer lies inside the workspace folder, so only its watcher counts",
        );
        assert.equal(fullScans(requests), 1);
        assert.deepEqual(
          await files.touchedFile(peer),
          [],
          "the peer is not observed",
        );
      },
      { external: false },
    );
  },
);

test(
  "an opted-out external root is never re-checked",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ f, requests, window, files, settle, peer }) => {
        await rm(join(f.root, ".saltbox-lint"));
        // A manual command refreshes marker eligibility; the watchers never fire.
        await f.editor.checkWorkspace();
        await settle();
        assert.equal(
          f.editor.status(f.targetDocument.asDocument()).state,
          "missing-marker",
        );
        const before = requests.length;
        await writeFile(peer, "peer: 2\n");
        files.journal.length = 0;
        window.regainFocus();
        f.editor.saved(f.targetDocument.asDocument());
        await settle();
        assert.deepEqual(selections(requests.slice(before)), []);
        assert.deepEqual(
          files.touched(),
          [],
          "an inactive root is not observed",
        );
        assert.equal(f.diagnostics.has(fixtureUri(peer).toString()), false);
      },
    );
  },
);

test(
  "a focus storm during a sweep joins it and checks the change once",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(
      async ({ requests, window, files, settle, peer }) => {
        await writeFile(peer, "peer: 2\n");
        const held = files.hold();
        window.regainFocus();
        await held.entered;
        for (let i = 0; i < 20; i++) window.regainFocus();
        held.release();
        await settle();
        assert.equal(peerChecks(requests).length, 1);
      },
    );
  },
);

test(
  "disposal during a sweep admits no check and joins the sweep",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(async ({ f, requests, window, files, peer }) => {
      await writeFile(peer, "peer: 2\n");
      const held = files.hold();
      window.regainFocus();
      await held.entered;
      const before = requests.length;
      f.editor.dispose();
      assert.equal(window.listeners, 0);
      let joined = false;
      const joining = f.editor.join().then(() => {
        joined = true;
      });
      await new Promise<void>((resolve) => setImmediate(resolve));
      assert.equal(joined, false, "join owns the held sweep");
      held.release();
      await joining;
      assert.equal(requests.length, before);
    });
  },
);

for (const workspaceAlias of [false, true])
  test(
    `a sweep leaves open buffers and workspace-folder files to their own events${workspaceAlias ? " through an aliased workspace" : ""}`,
    { timeout: 30000 },
    async () => {
      await withExternalRoot(
        async ({ f, requests, window, files, settle, peer }) => {
          const start = requests.length;
          // Missed changes to the open source's disk bytes, a closed file
          // inside the workspace folder, and the closed external peer.
          await writeFile(
            f.source,
            (await readFile(f.source, "utf8")) + "# disk\n",
          );
          await writeFile(join(f.root, ...innerPath.split("/")), "inner: 2\n");
          await writeFile(peer, "peer: 2\n");
          files.journal.length = 0;
          window.regainFocus();
          await settle();
          assert.deepEqual(selections(requests.slice(start)), [[peerPath]]);
          // The sweep never observes the open source, by any spelling.
          assert.equal((await realpath(f.source)) !== f.source, workspaceAlias);
          assert.deepEqual(
            await files.touchedFile(f.source),
            [],
            "no context I/O for an open source",
          );
        },
        { workspaceAlias },
      );
    },
  );

for (const spelling of ["alias", "native"] as const)
  test(
    `a sweep through an aliased root leaves an external buffer open by its ${spelling} path`,
    { timeout: 30000 },
    async () => {
      await withExternalRoot(
        async ({ f, requests, window, files, settle, peer }) => {
          // The root is reached through the fixture's directory symlink and
          // the peer is opened through the symlink or its target.
          const nativePeer = join(
            await realpath(f.root),
            ...peerPath.split("/"),
          );
          assert.notEqual(nativePeer, peer);
          assert.equal(await realpath(peer), nativePeer);
          f.openDocument(spelling === "alias" ? peer : nativePeer, "peer: 1\n");
          const start = requests.length;
          await writeFile(peer, "peer: 2\n");
          files.journal.length = 0;
          window.regainFocus();
          await settle();
          assert.deepEqual(selections(requests.slice(start)), []);
          assert.deepEqual(
            await files.touchedFile(peer),
            [],
            "no context I/O for an open source by any spelling",
          );
        },
        { workspaceAlias: true },
      );
    },
  );

test(
  "a focus gain after a manual workspace check of a missed change runs no check",
  { timeout: 30000 },
  async () => {
    await withExternalRoot(async ({ f, requests, window, settle, peer }) => {
      await writeFile(peer, "peer: 2\n");
      // The full scan replaces the peer's closed-file result, so its recorded
      // observations become the scan's.
      await f.editor.checkWorkspace();
      await settle();
      const before = requests.length;
      window.regainFocus();
      await settle();
      assert.deepEqual(
        selections(requests.slice(before)),
        [],
        "the sweep compares against the observation of the displayed result",
      );
    });
  },
);
