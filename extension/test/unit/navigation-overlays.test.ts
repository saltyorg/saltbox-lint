import assert from "node:assert/strict";
import { test } from "node:test";
import {
  mkdtemp,
  mkdir,
  realpath,
  readFile,
  writeFile,
  symlink,
  rm,
  utimes,
  stat,
} from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { SnapshotIndex, hash } from "../../src/protocol.ts";
import {
  observeAnalysis,
  fileFingerprint,
  type OriginFileAdapters,
} from "../../src/observations.ts";
import {
  validateNavigation,
  type NavigationAnswer,
} from "../../src/navigation.ts";
import type { QueryReport } from "../../src/navigation-protocol.ts";
import { synchronizeDirtyAliases } from "../host/dirty-alias-buffers.ts";
import {
  MockPosition,
  createVscodeHostDouble,
  mockUri,
} from "../support/vscode-double.ts";

const sourcePath = "roles/a/defaults/reverse.yml";
const alias = "roles/a/templates/reverse.yaml";
const secondAlias = "roles/a/templates/second.j2";
const earlier = "roles/b/defaults/earlier.yml";
const savedAlias = "roles/b/templates/earlier.j2";
const earlierText = "# 😀é\r\nb_value: 42\r\n";
const later = "roles/b/defaults/main.yml";
const text = "😀é\r\n{{ value }}\r\n{# dirty buffer #}";
const laterText = "b_value: 42\n";

async function fixture(originalPath = "reverse-alias.j2") {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-navigation-overlay-")),
  );
  const external = root + "-external";
  const original = join(root, originalPath);
  for (const directory of [
    "roles/a/defaults",
    "roles/a/templates",
    "roles/b/defaults",
    "roles/b/templates",
    ".git",
    "owned-admin",
    "aliases",
  ])
    await mkdir(join(root, directory), { recursive: true });
  await writeFile(join(root, ".saltbox-lint"), "");
  await writeFile(join(root, sourcePath), "saved contents");
  await writeFile(join(root, earlier), earlierText);
  await writeFile(join(root, later), laterText);
  await symlink(join(root, later), join(root, savedAlias), "file");
  await symlink(
    join(root, earlier),
    join(root, "roles/b/templates/buffer.yml"),
    "file",
  );
  await writeFile(join(root, "other.yml"), text);
  await writeFile(join(root, ".git/config"), text);
  await writeFile(join(root, "owned-admin/config"), text);
  await writeFile(external, text);
  await symlink(join(root, sourcePath), join(root, alias), "file");
  await symlink(join(root, sourcePath), join(root, secondAlias), "file");
  await symlink(join(root, sourcePath), original, "file");
  const document = {
    uri: mockUri(original),
    languageId: "jinja",
    isClosed: false,
    isDirty: true,
    eol: 2,
    version: 1,
    getText: () => text,
  };
  const documents = [document as unknown as vscode.TextDocument];
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const host = createVscodeHostDouble({
    folders: [folder],
    documents,
  });
  let afterRead: ((filename: string) => Promise<void>) | undefined;
  let afterResolve: ((filename: string) => Promise<void>) | undefined;
  const readWithHook = (async (filename: Parameters<typeof readFile>[0]) => {
    const bytes = await readFile(filename);
    await afterRead?.(String(filename));
    return bytes;
  }) as typeof readFile;
  const files: OriginFileAdapters = {
    realpath: async (filename: string) => {
      const resolved = await realpath(filename);
      await afterResolve?.(filename);
      return resolved;
    },
    readFile: async (filename: string) => {
      const bytes = await readFile(filename);
      await afterRead?.(filename);
      return bytes;
    },
  };
  const digest = hash(text);
  const read = {
    path: alias,
    span: { start: 11, end: 16 },
    line: 2,
    column: 4,
    text: "value",
    kind: "read" as const,
  };
  const report: QueryReport = {
    schema_version: 1,
    root,
    path: sourcePath,
    source_sha256: digest,
    operation: "references",
    offset: 11,
    state: "resolved",
    origin: { ...read, path: sourcePath },
    reasons: [],
    coverage: { complete: false, reasons: ["static-reads-only"] },
    target_hashes: {
      [sourcePath]: digest,
      [alias]: digest,
      [secondAlias]: digest,
      [earlier]: hash(earlierText),
      [savedAlias]: hash(laterText),
      [later]: hash(laterText),
    },
    locations: [
      read,
      { ...read, path: secondAlias },
      ...[earlier, savedAlias].map((p) => ({
        path: p,
        span: p === earlier ? { start: 10, end: 17 } : { start: 0, end: 7 },
        line: p === earlier ? 2 : 1,
        column: 1,
        text: "b_value",
        kind: "declaration" as const,
      })),
      {
        path: later,
        span: { start: 0, end: 7 },
        line: 1,
        column: 1,
        text: "b_value",
        kind: "declaration",
      },
    ],
    declarations: [
      {
        name: "b_value",
        role: "b",
        role_path: "roles/b",
        provenance: "roles/b/defaults/earlier.yml",
        key: {
          path: earlier,
          span: { start: 10, end: 17 },
          line: 2,
          column: 1,
          text: "b_value",
        },
        value: {
          path: earlier,
          span: { start: 19, end: 21 },
          line: 2,
          column: 10,
          text: "42",
        },
        comments: [
          {
            path: earlier,
            span: { start: 0, end: 8 },
            line: 1,
            column: 1,
            text: "# 😀é",
          },
        ],
      },
    ],
    completions: [],
    dependencies: {
      schema_version: 1,
      root,
      generation: digest,
      complete: true,
      sources: [
        {
          path: sourcePath,
          source_sha256: digest,
          files: [
            { path: sourcePath, sha256: digest, state: "read" },
            { path: alias, sha256: digest, state: "read" },
            { path: secondAlias, sha256: digest, state: "read" },
            { path: earlier, sha256: hash(earlierText), state: "read" },
            { path: savedAlias, sha256: hash(laterText), state: "read" },
            { path: later, sha256: hash(laterText), state: "read" },
          ],
          identity: [],
          discovery: [],
          directories: [],
        },
      ],
    },
  };
  const observed = await observeAnalysis(
    report.dependencies,
    new Set([sourcePath]),
    undefined,
    {
      path: sourcePath,
      filename: join(root, sourcePath),
      sourceFilename: original,
      sha256: digest,
    },
    true,
  );
  assert.equal(observed.changed.size, 0);
  const validate = (
    paths = observed.overlayPaths,
    aliases = observed.aliases,
  ) =>
    validateNavigation(
      report,
      text,
      new SnapshotIndex(text),
      document.uri,
      paths,
      aliases,
      observed.targets,
      {
        vscode: host.api,
        readFile: readWithHook,
        files,
      },
    );
  const retarget = async (destination: string) => {
    await rm(join(root, alias));
    await symlink(destination, join(root, alias), "file");
  };
  return {
    root,
    external,
    original,
    folder,
    host,
    document,
    documents,
    report,
    observed,
    files,
    readWithHook,
    validate,
    setResolve: (hook: typeof afterResolve) => {
      afterResolve = hook;
    },
    setRead: (hook: typeof afterRead) => {
      afterRead = hook;
    },
    retarget,
    cleanup: async () => {
      host.dispose();
      await rm(root, { recursive: true, force: true });
      await rm(external, { force: true });
    },
  };
}

type Fixture = Awaited<ReturnType<typeof fixture>>;

test("dirty fixture synchronizes an earlier nonclosed saved alias before positive navigation", async () => {
  const f = await fixture();
  f.document.uri = mockUri(join(f.root, alias));
  const saved = await readFile(join(f.root, sourcePath));
  let aliasText = saved.toString("utf8");
  const prior = {
    uri: mockUri(join(f.root, "reverse-alias.j2")),
    isClosed: false,
    isDirty: false,
    version: 7,
    eol: 2,
    getText: () => aliasText,
  };
  f.documents.push(prior as unknown as vscode.TextDocument);
  let buffers: Awaited<ReturnType<typeof synchronizeDirtyAliases>> | undefined;
  let setupEdits = 0;
  try {
    // A closed tab does not close this earlier public model. The positive
    // fixture must synchronize its bytes before asking for dirty navigation.
    assert.equal(
      await f.validate(),
      undefined,
      "the original conflict remains refused",
    );
    buffers = await synchronizeDirtyAliases({
      root: f.root,
      owner: join(f.root, sourcePath),
      primary: f.document,
      baseline: saved,
      knownURIs: [f.document.uri.toString(), prior.uri.toString()],
      documents: () => f.documents,
      replace: async (document, value) => {
        assert.equal(document, prior);
        setupEdits++;
        aliasText = value;
        prior.version++;
        prior.isDirty = true;
      },
    });
    buffers.assertCurrent();
    assert.equal(setupEdits, 1);
    const answer = await f.validate();
    assert.ok(answer, "dirty positive fixture requires coherent alias buffers");
    assert.equal(
      answer.locations.get(f.report.locations[0])?.uri,
      f.document.uri,
    );
    assert.deepEqual(
      answer.locations.get(f.report.locations[0])?.range.start,
      new MockPosition(1, 3),
    );
    assert.deepEqual(
      answer.locations.get(f.report.locations[0])?.range.end,
      new MockPosition(1, 8),
    );
    assert.equal(await answer.targetsCurrent(), true);
    assert.equal(answer.targetsCurrentNow(), true);
    buffers.assertCurrent();
    assert.equal(setupEdits, 1, "navigation applies no buffer edits");
    assert.equal(hash(f.document.getText()), f.report.source_sha256);
    assert.deepEqual(await readFile(join(f.root, sourcePath)), saved);
    // The real final acceptance guard still refuses a reintroduced conflict.
    aliasText = saved.toString("utf8");
    prior.isDirty = false;
    assert.equal(await answer.targetsCurrent(), false);
    assert.equal(answer.targetsCurrentNow(), false);
  } finally {
    await buffers?.restore();
    assert.equal(aliasText, saved.toString("utf8"));
    await f.cleanup();
  }
});

const changes = [
  "stable",
  "deleted",
  "second alias deleted",
  "same contents different owner",
  "escape",
  "git admin",
  "separate admin",
  "root identity",
  "owner replacement",
  "conflicting dirty alias",
  "conflicting clean alias",
  "conflicting dirty owner",
  "matching dirty alias",
  "unrelated dirty buffer",
  "ordinary in-place edit",
  "ordinary restored-mtime edit",
  "ordinary equal-content replacement",
  "ordinary deleted",
  "ordinary retarget same bytes",
  "ordinary escape",
  "ordinary git admin",
  "ordinary separate admin",
  "ordinary conflicting dirty owner",
  "ordinary matching dirty owner",
  "ordinary conflicting clean owner",
  "ordinary conflicting dirty alias",
  "ordinary conflicting clean alias",
  "ordinary matching clean alias",
  "ordinary closed conflict",
] as const;
type Change = (typeof changes)[number];

async function change(f: Fixture, kind: Change) {
  if (kind === "ordinary in-place edit")
    await writeFile(join(f.root, earlier), "# changed\r\nb_value: 99\r\n");
  if (kind === "ordinary restored-mtime edit") {
    const before = await stat(join(f.root, earlier));
    await writeFile(join(f.root, earlier), earlierText.replace("42", "99"));
    await utimes(join(f.root, earlier), before.atime, before.mtime);
  }
  if (kind === "ordinary equal-content replacement") {
    await rm(join(f.root, earlier));
    await writeFile(join(f.root, earlier), earlierText);
  }
  if (kind === "ordinary deleted") await rm(join(f.root, earlier));
  if (
    [
      "ordinary retarget same bytes",
      "ordinary escape",
      "ordinary git admin",
      "ordinary separate admin",
    ].includes(kind)
  ) {
    const destination =
      kind === "ordinary escape"
        ? f.external
        : join(
            f.root,
            kind === "ordinary git admin"
              ? ".git/config"
              : kind === "ordinary separate admin"
                ? "owned-admin/config"
                : "other.yml",
          );
    await writeFile(destination, earlierText);
    await rm(join(f.root, earlier));
    await symlink(destination, join(f.root, earlier), "file");
  }
  if (
    kind.startsWith("ordinary ") &&
    (kind.includes("conflict") || kind.includes("matching"))
  ) {
    f.documents.push({
      uri: mockUri(
        join(
          f.root,
          kind.includes("alias") ? "roles/b/templates/buffer.yml" : earlier,
        ),
      ),
      isClosed: kind === "ordinary closed conflict",
      isDirty: !kind.includes("clean"),
      getText: () =>
        kind.includes("matching") ? earlierText : "conflicting buffer",
    } as unknown as vscode.TextDocument);
  }
  if (kind === "deleted") await rm(join(f.root, alias));
  if (kind === "second alias deleted") await rm(join(f.root, secondAlias));
  if (kind === "same contents different owner")
    await f.retarget(join(f.root, "other.yml"));
  if (kind === "escape") await f.retarget(f.external);
  if (kind === "git admin") await f.retarget(join(f.root, ".git/config"));
  if (kind === "separate admin")
    await f.retarget(join(f.root, "owned-admin/config"));
  if (kind === "root identity") await mkdir(join(f.root, "new-root-entry"));
  if (kind === "owner replacement") {
    await rm(join(f.root, sourcePath));
    await writeFile(join(f.root, sourcePath), "saved contents");
  }
  if (
    [
      "conflicting dirty alias",
      "conflicting clean alias",
      "conflicting dirty owner",
      "matching dirty alias",
      "unrelated dirty buffer",
    ].includes(kind)
  ) {
    const filename =
      kind === "conflicting dirty owner"
        ? sourcePath
        : kind === "unrelated dirty buffer"
          ? "other.yml"
          : alias;
    f.documents.push({
      uri: mockUri(join(f.root, filename)),
      isClosed: false,
      isDirty: kind !== "conflicting clean alias",
      getText: () =>
        kind === "matching dirty alias" ? text : "conflicting buffer",
    } as unknown as vscode.TextDocument);
  }
}

const accepted = (kind: string) =>
  [
    "stable",
    "matching dirty alias",
    "unrelated dirty buffer",
    "ordinary closed conflict",
    "ordinary matching clean alias",
  ].includes(kind);

for (const kind of changes) {
  test(`mapped template overlay ${kind} is checked again at final target acceptance`, async () => {
    const f = await fixture();
    try {
      const answer = await f.validate();
      assert.ok(answer);
      assert.equal(
        answer.locations.get(f.report.locations[0])?.uri,
        f.document.uri,
      );
      assert.deepEqual(
        answer.locations.get(f.report.locations[0])?.range.start,
        new MockPosition(1, 3),
      );
      assert.deepEqual(
        answer.locations.get(f.report.locations[0])?.range.end,
        new MockPosition(1, 8),
      );
      await change(f, kind);
      assert.equal(await answer.targetsCurrent(), accepted(kind));
      assert.equal(answer.targetsCurrentNow(), accepted(kind));
    } finally {
      await f.cleanup();
    }
  });
  test(`template overlay ${kind} while a later declaration read is held cannot escape validation`, async () => {
    const f = await fixture();
    let release!: () => void;
    const held = new Promise<void>((done) => {
      release = done;
    });
    let enter!: () => void;
    const entered = new Promise<void>((done) => {
      enter = done;
    });
    f.setRead(async (filename) => {
      if (filename === join(f.root, later)) {
        enter();
        await held;
      }
    });
    let pending: ReturnType<typeof f.validate> | undefined;
    try {
      pending = f.validate();
      await Promise.race([
        entered,
        pending.then(() => {
          throw new Error(
            "The query returned before reaching its controlled hold",
          );
        }),
      ]);
      await change(f, kind);
      release();
      assert.equal(!!(await pending), accepted(kind));
    } finally {
      release();
      await pending;
      await f.cleanup();
    }
  });
}

test("template overlay paths and hashes require shared observed ownership", async () => {
  const f = await fixture();
  try {
    assert.equal(await f.validate(new Set([alias]), new Map()), undefined);
    f.report.target_hashes[alias] = hash("saved contents");
    assert.equal(await f.validate(), undefined);
  } finally {
    await f.cleanup();
  }
});

test("ordinary declarations retain admitted observations and reject stale target hashes", async () => {
  const f = await fixture();
  try {
    assert.equal(f.observed.targets.size, 6);
    assert.equal(f.observed.aliases.size, 3);
    assert.equal(
      f.observed.targets.get(earlier)?.filename,
      join(f.root, earlier),
    );
    assert.equal(
      f.observed.targets.get(savedAlias),
      f.observed.aliases.get(savedAlias),
    );
    f.report.target_hashes[earlier] = hash("stale declaration");
    assert.equal(await f.validate(), undefined);
  } finally {
    await f.cleanup();
  }
});

for (const phase of [
  "later read",
  "after mapping",
  "primary probe",
  "final target read",
] as const) {
  for (const kind of [
    ...changes,
    "dependency generation",
    "query generation",
    "primary version",
    "primary contents",
    "root generation",
    "source generation",
    "cancelled",
    ...(phase === "final target read"
      ? ([
          "nested original stable",
          "nested original retargeted",
          "nested original deleted",
          "nested original escape",
          "nested original git admin",
        ] as const)
      : []),
  ] as const) {
    test(`actual template query ${kind} at ${phase} without a watcher notification`, async () => {
      const nestedOrigin = kind.startsWith("nested original");
      const f = await fixture(
        nestedOrigin ? "aliases/reverse-alias.j2" : undefined,
      );
      let release!: () => void;
      const held = new Promise<void>((done) => {
        release = done;
      });
      let enter!: () => void;
      const entered = new Promise<void>((done) => {
        enter = done;
      });
      let reads = 0;
      let invoked = 0;
      let joined = 0;
      let validatedAnswer: NavigationAnswer | undefined;
      const editor = new EditorIntegration("controlled-query-wire", {
        vscode: f.host.api,
        schedule: () => () => {},
        files: f.files,
        readFile: f.readWithHook,
        runProcess: async (request) => {
          if (request.args[0] === "--version") return "0.0.0-test";
          if (request.args[0] === "rules")
            return JSON.stringify({ schema_version: 1, rules: [] });
          invoked++;
          try {
            return JSON.stringify(f.report);
          } finally {
            joined++;
          }
        },
        validateNavigation: async (...args) => {
          const answer = await validateNavigation(...args);
          validatedAnswer = answer;
          if (phase === "final target read") {
            assert.ok(answer);
            f.setRead(async (filename) => {
              if (filename === join(f.root, later)) {
                f.setRead(undefined);
                enter();
                await held;
              }
            });
          }
          if (phase === "primary probe") {
            assert.ok(answer);
            f.setResolve(async (filename) => {
              if (filename === f.original) {
                f.setResolve(undefined);
                enter();
                await held;
              }
            });
          }
          if (phase === "after mapping") {
            assert.ok(answer);
            enter();
            await held;
          }
          return answer;
        },
      });
      let cancel: (() => void) | undefined;
      const token: vscode.CancellationToken = {
        isCancellationRequested: false,
        onCancellationRequested: (listener) => {
          cancel = () => listener(undefined);
          return { dispose() {} };
        },
      };
      let pending: Promise<vscode.Location[]> | undefined;
      try {
        await editor.ready();
        if (phase === "later read")
          f.setRead(async (filename) => {
            // Two analysis observations precede the two mapped saved targets.
            if (filename === join(f.root, later) && ++reads === 4) {
              enter();
              await held;
            }
          });
        pending = editor.navigation.references(
          f.document as unknown as vscode.TextDocument,
          new SnapshotIndex(text).span({ start: 11, end: 11 })
            .start as vscode.Position,
          { includeDeclaration: true },
          token,
        );
        await Promise.race([
          entered,
          pending.then(() => {
            throw new Error(
              "The query returned before reaching its controlled hold",
            );
          }),
        ]);
        const rootFingerprint = fileFingerprint(
          await stat(f.root, { bigint: true }),
        );
        if (nestedOrigin) {
          assert.equal(
            f.report.target_hashes["aliases/reverse-alias.j2"],
            undefined,
          );
          assert.ok(
            f.report.dependencies.sources[0].files.every(
              (file) => file.path !== "aliases/reverse-alias.j2",
            ),
          );
          if (kind !== "nested original stable") {
            await rm(f.original);
            if (kind !== "nested original deleted")
              await symlink(
                kind === "nested original escape"
                  ? f.external
                  : join(
                      f.root,
                      kind === "nested original git admin"
                        ? ".git/config"
                        : "other.yml",
                    ),
                f.original,
                "file",
              );
          }
          assert.equal(
            fileFingerprint(await stat(f.root, { bigint: true })),
            rootFingerprint,
            "the nested origin change leaves the retained root unchanged",
          );
          assert.equal(
            await readFile(join(f.root, sourcePath), "utf8"),
            "saved contents",
          );
          assert.equal(f.document.getText(), text);
          assert.equal(f.document.version, 1);
        } else if (kind === "dependency generation") {
          editor.removeFile(mockUri(join(f.root, "other.yml")));
          await editor.settleContext();
        } else if (kind === "query generation") {
          editor.change({
            uri: mockUri(join(f.root, "other.yml")),
            languageId: "yaml",
            isClosed: false,
            isDirty: true,
            version: 1,
            getText: () => text,
          } as unknown as vscode.TextDocument);
        } else if (kind === "primary version") {
          f.document.version++;
        } else if (kind === "primary contents") {
          f.document.getText = () => "changed primary";
        } else if (kind === "root generation") {
          editor.refresh([f.folder.uri]);
        } else if (kind === "source generation") {
          editor.change(f.document as unknown as vscode.TextDocument);
        } else if (kind === "cancelled") {
          assert.ok(cancel);
          cancel();
        } else {
          const mutation = changes.find((value) => value === kind);
          assert.ok(mutation);
          await change(f, mutation);
        }
        if (!nestedOrigin || kind === "nested original stable")
          assert.equal(
            await realpath(f.original),
            join(f.root, sourcePath),
            "the original primary spelling stays confined to its owner",
          );
        release();
        const locations = await pending;
        const shouldAccept =
          accepted(kind) || kind === "nested original stable";
        assert.equal(locations.length > 0, shouldAccept);
        assert.equal(invoked, 1);
        assert.equal(
          joined,
          1,
          "the controlled wire invocation was joined before acceptance",
        );
        if (shouldAccept) {
          assert.equal(locations.length, 5);
          const answer = validatedAnswer;
          assert.ok(answer);
          assert.equal(answer.locations.size, 8);
          assert.equal(answer.report.target_hashes[earlier], hash(earlierText));
          const declaration = answer.report.declarations[0];
          assert.equal(declaration.value.text, "42");
          assert.equal(declaration.comments[0].text, "# 😀é");
          assert.deepEqual(
            answer.locations.get(declaration.key)?.range.start,
            new MockPosition(1, 0),
          );
          assert.deepEqual(
            answer.locations.get(declaration.comments[0])?.range.end,
            new MockPosition(0, 5),
          );
          assert.equal(
            answer.locations.get(declaration.key)?.uri.fsPath,
            join(f.root, earlier),
          );
          assert.equal(
            answer.locations.get(answer.report.locations[3])?.uri.fsPath,
            join(f.root, savedAlias),
          );
          const location = [...answer.locations.values()].find(
            (loc) => loc.uri.fsPath === f.original,
          );
          assert.ok(location);
          assert.deepEqual(location.range.start, new MockPosition(1, 3));
          assert.deepEqual(location.range.end, new MockPosition(1, 8));
        }
      } finally {
        release();
        await pending?.catch(() => undefined);
        editor.dispose();
        await editor.join().catch(() => undefined);
        await f.cleanup();
      }
    });
  }
}
