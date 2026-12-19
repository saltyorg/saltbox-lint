import assert from "node:assert/strict";
import { test } from "node:test";
import {
  lstat,
  mkdir,
  mkdtemp,
  readdir,
  readFile,
  realpath,
  rename,
  rm,
  stat,
  symlink,
  writeFile,
} from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { validateNavigation } from "../../src/navigation.ts";
import type { QueryReport } from "../../src/navigation-protocol.ts";
import { SnapshotIndex, hash } from "../../src/protocol.ts";
import {
  fileFingerprint,
  observationFingerprint,
  observeAnalysis,
} from "../../src/observations.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

const sourcePath = "roles/navsource/tasks/main.yml";
const owner = "roles/readonly/defaults/reverse.yml";
const alias = "roles/readonly/templates/reverse.yaml";
const primary =
  "# 😀é\r\n- debug: {msg: \"😀 {{ lookup('role_var', '_port', role='navtarget') }}\"}\r\n";
const text =
  "readonly_role_value: \"{{ value\n }}\"\nlookup: \"{{ lookup('role_var', '_port', role='navtarget') }}\"\n";

async function fixture() {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-navigation-target-alias-")),
  );
  const external = root + "-external";
  const displacedRoot = root + "-displaced";
  for (const directory of [
    "roles/navsource/tasks",
    "roles/readonly/defaults",
    "roles/readonly/templates",
    ".git",
    "owned-admin",
  ])
    await mkdir(join(root, directory), { recursive: true });
  await writeFile(join(root, ".saltbox-lint"), "");
  await writeFile(join(root, sourcePath), primary);
  await writeFile(join(root, owner), text);
  await writeFile(join(root, "other.yml"), text);
  await writeFile(join(root, ".git/config"), text);
  await writeFile(join(root, "owned-admin/config"), text);
  await writeFile(external, text);
  await symlink(join(root, owner), join(root, alias), "file");
  const read = {
    path: sourcePath,
    span: { start: 34, end: 79 },
    line: 2,
    column: 22,
    text: Buffer.from(primary).subarray(34, 79).toString(),
    kind: "read" as const,
  };
  const target = {
    path: alias,
    span: { start: 48, end: 93 },
    line: 3,
    column: 13,
    text: Buffer.from(text).subarray(48, 93).toString(),
    kind: "read" as const,
  };
  const report: QueryReport = {
    schema_version: 1,
    root,
    path: sourcePath,
    source_sha256: hash(primary),
    operation: "references",
    offset: 56,
    state: "ambiguous",
    reasons: [],
    coverage: { complete: false, reasons: ["static-reads-only"] },
    origin: read,
    target_hashes: {
      [sourcePath]: hash(primary),
      [owner]: hash(text),
      [alias]: hash(text),
    },
    locations: [read, { ...target, path: owner }, target],
    declarations: [],
    completions: [],
    dependencies: {
      schema_version: 1,
      root,
      generation: hash("generation"),
      complete: true,
      sources: [
        {
          path: sourcePath,
          source_sha256: hash(primary),
          files: [
            { path: sourcePath, state: "read", sha256: hash(primary) },
            { path: owner, state: "read", sha256: hash(text) },
            { path: alias, state: "read", sha256: hash(text) },
          ],
          identity: [],
          discovery: [],
          directories: [],
        },
      ],
    },
  };
  const documents: vscode.TextDocument[] = [];
  const host = createVscodeHostDouble({ documents });
  let afterRead: ((filename: string) => Promise<void>) | undefined;
  const observed = await observeAnalysis(
    report.dependencies,
    new Set([sourcePath]),
    undefined,
    undefined,
    true,
  );
  assert.equal(observed.changed.size, 0);
  const validate = (useAliases = true) =>
    validateNavigation(
      report,
      primary,
      new SnapshotIndex(primary),
      mockUri(join(root, sourcePath)),
      undefined,
      useAliases ? observed.aliases : undefined,
      undefined,
      {
        vscode: host.api,
        readFile: (async (filename: string) => {
          const bytes = await readFile(filename);
          await afterRead?.(filename);
          return bytes;
        }) as typeof readFile,
      },
    );
  return {
    root,
    displacedRoot,
    external,
    report,
    observed,
    documents,
    validate,
    setRead: (hook: typeof afterRead) => {
      afterRead = hook;
    },
    retarget: async (destination: string) => {
      await rm(join(root, alias), { force: true });
      await symlink(destination, join(root, alias), "file");
    },
    cleanup: async () => {
      host.dispose();
      await rm(root, { recursive: true, force: true });
      await rm(displacedRoot, { recursive: true, force: true });
      await rm(external, { force: true });
    },
  };
}

test("saved lexical reference aliases retain their URI and Unicode CRLF spans only with an admitted owner", async () => {
  const f = await fixture();
  try {
    assert.equal(
      await f.validate(false),
      undefined,
      "strict global source resolution still declines an unobserved alias",
    );
    assert.equal(f.observed.aliases.size, 1);
    const answer = await f.validate();
    assert.ok(answer);
    assert.equal(answer.locations.size, 3);
    const location = answer.locations.get(f.report.locations[2]);
    assert.equal(location?.uri.fsPath, join(f.root, alias));
    assert.equal(location?.range.start.line, 2);
    assert.equal(location?.range.start.character, 12);
    assert.equal(location?.range.end.line, 2);
    assert.equal(location?.range.end.character, 57);
    assert.equal(await answer.targetsCurrent(), true);
    assert.equal(answer.targetsCurrentNow(), true);
    f.documents.push({
      uri: mockUri(join(f.root, alias)),
      isClosed: false,
      isDirty: true,
      getText: () => text,
    } as unknown as vscode.TextDocument);
    assert.equal(
      await answer.targetsCurrent(),
      false,
      "late dirty aliases revoke a previously mapped answer",
    );
    assert.equal(answer.targetsCurrentNow(), false);
    f.documents.length = 0;
    f.documents.push({
      uri: mockUri(join(f.root, owner)),
      isClosed: false,
      isDirty: true,
      getText: () => text,
    } as unknown as vscode.TextDocument);
    assert.equal(
      await answer.targetsCurrent(),
      false,
      "late dirty owners revoke a previously mapped answer",
    );
    assert.equal(answer.targetsCurrentNow(), false);
    f.documents.length = 0;
    await f.retarget(join(f.root, "other.yml"));
    assert.equal(
      await answer.targetsCurrent(),
      false,
      "a returned answer cannot retain a retargeted alias",
    );
    assert.equal(answer.targetsCurrentNow(), false);
  } finally {
    await f.cleanup();
  }
});

for (const change of [
  "retarget same bytes",
  "deleted",
  "escape",
  "git admin",
  "separate admin",
  "stale hash",
  "dirty canonical",
  "dirty alias",
  "stale clean alias",
  "unrelated dirty same bytes",
  "changed during read",
  "root identity",
  "unsafe lexical",
  "range mismatch",
  "UTF8 boundary",
] as const) {
  test(`saved reference alias ${change} preserves only a current source observation`, async () => {
    const f = await fixture();
    try {
      if (change === "retarget same bytes")
        await f.retarget(join(f.root, "other.yml"));
      if (change === "deleted") await rm(join(f.root, alias));
      if (change === "escape") await f.retarget(f.external);
      if (change === "git admin") await f.retarget(join(f.root, ".git/config"));
      if (change === "separate admin")
        await f.retarget(join(f.root, "owned-admin/config"));
      if (change === "stale hash")
        f.report.target_hashes[alias] = hash("stale");
      if (
        [
          "dirty canonical",
          "dirty alias",
          "stale clean alias",
          "unrelated dirty same bytes",
        ].includes(change)
      ) {
        const filename =
          change === "dirty canonical"
            ? owner
            : change === "unrelated dirty same bytes"
              ? "other.yml"
              : alias;
        f.documents.push({
          uri: mockUri(join(f.root, filename)),
          isClosed: false,
          isDirty: change !== "stale clean alias",
          getText: () => (change === "stale clean alias" ? "stale" : text),
        } as unknown as vscode.TextDocument);
      }
      if (change === "changed during read")
        f.setRead(async (filename) => {
          if (filename === join(f.root, owner))
            await f.retarget(join(f.root, "other.yml"));
        });
      if (change === "root identity") {
        assert.ok(await f.validate());
        const observed = f.observed.aliases.get(alias);
        assert.ok(observed);
        const originalRoot = await lstat(f.root, { bigint: true });
        assert.equal(fileFingerprint(originalRoot), observed.rootFingerprint);
        const entries = await readdir(f.root);
        // Keep the original directory alive so its identity cannot be reused.
        // Move the source tree back without replacing its files or alias.
        await rename(f.root, f.displacedRoot);
        await mkdir(f.root);
        assert.notEqual(
          (await lstat(f.root, { bigint: true })).ino,
          originalRoot.ino,
        );
        for (const entry of entries)
          await rename(join(f.displacedRoot, entry), join(f.root, entry));
        assert.equal(await realpath(join(f.root, alias)), observed.filename);
        assert.equal(await readFile(join(f.root, sourcePath), "utf8"), primary);
        assert.equal(await readFile(join(f.root, owner), "utf8"), text);
        assert.equal(
          observationFingerprint(
            await lstat(join(f.root, alias), { bigint: true }),
            await stat(join(f.root, alias), { bigint: true }),
          ) +
            ":" +
            hash(text),
          observed.fingerprint,
        );
        assert.notEqual(
          fileFingerprint(await lstat(f.root, { bigint: true })),
          observed.rootFingerprint,
        );
      }
      if (change === "unsafe lexical") {
        const unsafe = "roles/readonly/templates/../templates/reverse.yaml";
        const observed = f.observed.aliases.get(alias);
        assert.ok(observed);
        f.observed.aliases.set(unsafe, observed);
        f.report.target_hashes[unsafe] = f.report.target_hashes[alias];
        delete f.report.target_hashes[alias];
        f.report.locations[2].path = unsafe;
      }
      if (change === "range mismatch") f.report.locations[2].column++;
      if (change === "UTF8 boundary") f.report.locations[0].span.start = 3;
      if (change === "range mismatch" || change === "UTF8 boundary")
        await assert.rejects(f.validate());
      else if (change === "unrelated dirty same bytes")
        assert.ok(await f.validate());
      else assert.equal(await f.validate(), undefined);
    } finally {
      await f.cleanup();
    }
  });
}

test("unadmitted equal-content and opaque canonical owners cannot acquire alias observations", async () => {
  const f = await fixture();
  try {
    for (const destination of [
      join(f.root, "other.yml"),
      join(f.root, "owned-admin/config"),
      join(f.root, ".git/config"),
      f.external,
    ]) {
      await f.retarget(destination);
      const observed = await observeAnalysis(
        f.report.dependencies,
        new Set([sourcePath]),
        undefined,
        undefined,
        true,
      );
      assert.equal(observed.aliases.size, 0);
    }
  } finally {
    await f.cleanup();
  }
});

test("discovery controls and equal content do not confer alias source ownership", async () => {
  const f = await fixture();
  try {
    for (const target of ["other.yml", "owned-admin/config", ".git/config"]) {
      await f.retarget(join(f.root, target));
      f.report.dependencies.sources[0].discovery = [
        { path: target, state: "read", sha256: hash(text) },
      ];
      const observed = await observeAnalysis(
        f.report.dependencies,
        new Set([sourcePath]),
        undefined,
        undefined,
        true,
      );
      assert.equal(observed.aliases.size, 0);
    }
    f.report.dependencies.sources[0].files.push({
      path: ".git/config",
      state: "read",
      sha256: hash(text),
    });
    const observed = await observeAnalysis(
      f.report.dependencies,
      new Set([sourcePath]),
      undefined,
      undefined,
      true,
    );
    assert.equal(
      observed.aliases.size,
      0,
      "an opaque .git target remains inadmissible even with a matching digest",
    );
  } finally {
    await f.cleanup();
  }
});

for (const change of [
  "stable",
  "document version",
  "document hash",
  "document revision",
  "root revision",
  "dependency revision",
  "dependency generation",
  "query generation",
  "marker removed",
  "document closed",
] as const) {
  test(`actual alias reference query ${change} retains its captured source and generation`, async () => {
    const f = await fixture();
    let buffer = primary;
    const state = { version: 1, isClosed: false, isDirty: false };
    const model = {
      uri: mockUri(join(f.root, sourcePath)),
      languageId: "yaml",
      get isClosed() {
        return state.isClosed;
      },
      get isDirty() {
        return state.isDirty;
      },
      get version() {
        return state.version;
      },
      getText: () => buffer,
    } as unknown as vscode.TextDocument;
    const otherDoc = {
      uri: mockUri(join(f.root, "other.yml")),
      languageId: "yaml",
      isClosed: false,
      isDirty: false,
      version: 1,
      getText: () => text,
    } as unknown as vscode.TextDocument;
    const folder = {
      uri: mockUri(f.root),
      name: "root",
      index: 0,
    } as vscode.WorkspaceFolder;
    const host = createVscodeHostDouble({
      folders: [folder],
      documents: [model, otherDoc],
    });
    let enter!: () => void;
    let release!: (wire: string) => void;
    const entered = new Promise<void>((done) => {
      enter = done;
    });
    const editor = new EditorIntegration("controlled-query", {
      vscode: host.api,
      schedule: () => () => {},
      runProcess: async (request) => {
        if (request.args[0] === "--version") return "0.0.0-test";
        if (request.args[0] === "rules")
          return JSON.stringify({ schema_version: 1, rules: [] });
        if (request.args[0] === "check")
          return JSON.stringify({
            schema_version: 2,
            diagnostics: [],
            fixes: [],
            analysis: f.report.dependencies,
          });
        enter();
        return new Promise<string>((done) => {
          release = done;
        });
      },
    });
    try {
      await editor.ready();
      if (change === "dependency revision") await editor.check(model, true);
      const position = new SnapshotIndex(primary).span({ start: 56, end: 56 })
        .start as vscode.Position;
      const pending = editor.navigation.references(
        model,
        position,
        { includeDeclaration: true },
        {
          isCancellationRequested: false,
          onCancellationRequested: () => ({ dispose() {} }),
        },
      );
      await entered;
      if (change === "document version") state.version++;
      if (change === "document hash") buffer += "\n# new";
      if (change === "document revision") editor.change(model);
      if (change === "root revision") {
        editor.refresh([folder.uri]);
      }
      if (change === "dependency revision") {
        await writeFile(join(f.root, owner), text + "# changed\n");
        editor.removeFile(mockUri(join(f.root, owner)));
        await editor.settleContext();
      }
      if (change === "dependency generation") {
        await writeFile(join(f.root, "other.yml"), "changed: true\n");
        editor.removeFile(mockUri(join(f.root, "other.yml")));
        await editor.settleContext();
      }
      if (change === "query generation") editor.change(otherDoc);
      if (change === "marker removed") {
        await rm(join(f.root, ".saltbox-lint"));
        editor.configureRoots();
        await editor.ready();
      }
      if (change === "document closed") state.isClosed = true;
      release(JSON.stringify(f.report));
      const locations = await pending;
      assert.equal(locations.length > 0, change === "stable");
      if (change === "stable") {
        assert.equal(locations.length, 3);
        assert.ok(
          locations.some(
            (location) => location.uri.fsPath === join(f.root, alias),
          ),
        );
      }
    } finally {
      release?.(JSON.stringify(f.report));
      editor.dispose();
      await editor.join().catch(() => undefined);
      host.dispose();
      await f.cleanup();
    }
  });
}
