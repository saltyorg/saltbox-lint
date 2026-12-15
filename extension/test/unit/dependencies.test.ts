import assert from "node:assert/strict";
import { test } from "node:test";
import { Dependencies } from "../../src/dependencies.ts";
import {
  hash,
  parseCheck,
  type AnalysisRecord,
  type SourceDependencies,
} from "../../src/protocol.ts";

const source = (role: string): SourceDependencies => ({
  path: `roles/${role}/tasks/main.yml`,
  source_sha256: hash("[]\n"),
  identity: [],
  discovery: [],
  files: [
    {
      path: `roles/${role}/tasks/main.yml`,
      sha256: hash("[]\n"),
      state: "read",
    },
    { path: `roles/${role}/templates/missing.conf`, state: "missing" },
  ],
  directories: [
    { path: `roles/${role}/templates`, state: "directory", members: [] },
  ],
});
const report = (...sources: SourceDependencies[]): AnalysisRecord => ({
  schema_version: 1,
  root: "/project",
  generation: hash("generation"),
  complete: true,
  sources,
});

test("variable directory observations invalidate declaration changes and exclude task/template/localhost changes", () => {
  const a = source("a");
  a.directories = [
    { path: "roles", state: "directory", members: [], variables_only: true },
    {
      path: "inventories",
      state: "directory",
      members: [],
      variables_only: true,
    },
  ];
  for (const [file, expected] of [
    ["roles/b/defaults/new.yml", true],
    ["roles/b/vars/new.yml", true],
    ["roles", true],
    ["roles/b/.gitignore", true],
    ["inventories/prod/.gitignore", true],
    ["inventories/prod/group_vars/all.yml", true],
    ["roles/b/tasks/main.yml", false],
    ["roles/b/templates/config.yml", false],
    ["inventories/host_vars/localhost.yml", false],
  ] as const) {
    const graph = new Dependencies();
    graph.accept("one", report(a), graph.begin(), true);
    const token = graph.begin();
    assert.deepEqual(
      [...graph.event("one", "/project", file)!],
      expected ? [a.path] : [],
      file,
    );
    assert.equal(graph.accept("one", report(a), token, false), !expected, file);
  }
});

test("variable-only directory metadata keeps declaration membership strict while allowing other owned context", () => {
  const a = source("a");
  a.directories = [
    { path: "roles", state: "directory", members: [], variables_only: true },
  ];
  const wire = (value: unknown) =>
    JSON.stringify({
      schema_version: 2,
      diagnostics: [],
      fixes: [],
      analysis: value,
    });
  assert.ok(parseCheck(wire(report(a)), true).analysis);
  for (const flag of [false, "true", 1, null]) {
    const invalid = {
      ...a,
      directories: [{ ...a.directories[0], variables_only: flag }],
    };
    assert.throws(() =>
      parseCheck(wire({ ...report(a), sources: [invalid] }), true),
    );
  }
  const invalidMember = {
    ...a,
    directories: [{ ...a.directories[0], members: [a.path] }],
  };
  assert.throws(() => parseCheck(wire(report(invalidMember)), true));
});

test("metadata-only directory observations invalidate only role metadata changes", () => {
  const a = source("a");
  a.directories = [
    { path: "roles", state: "directory", members: [], metadata_only: true },
    {
      path: "roles_retired",
      state: "missing",
      members: [],
      metadata_only: true,
    },
  ];
  for (const [file, expected] of [
    ["roles/b/meta/saltbox_role.yml", true],
    ["roles_retired/b.yml", true],
    ["roles_retired", true],
    ["roles/b/.gitignore", true],
    ["roles/b/defaults/main.yml", false],
    ["roles/b/vars/main.yml", false],
    ["roles/b/tasks/main.yml", false],
    ["roles/b/meta/main.yml", false],
  ] as const) {
    const graph = new Dependencies();
    graph.accept("one", report(a), graph.begin(), true);
    const token = graph.begin();
    assert.deepEqual(
      [...graph.event("one", "/project", file)!],
      expected ? [a.path] : [],
      file,
    );
    assert.equal(graph.accept("one", report(a), token, false), !expected, file);
  }
});

test("metadata-only directory records accept only metadata members and one mode", () => {
  const metadata = "roles/b/meta/saltbox_role.yml";
  const a = source("a");
  a.files.push({ path: metadata, sha256: hash("schema: 1\n"), state: "read" });
  a.directories = [
    {
      path: "roles",
      state: "directory",
      members: [metadata],
      metadata_only: true,
    },
  ];
  const wire = (value: unknown) =>
    JSON.stringify({
      schema_version: 2,
      diagnostics: [],
      fixes: [],
      analysis: value,
    });
  // The owning task file is read below roles/ but is not metadata.
  assert.ok(parseCheck(wire(report(a)), true).analysis);
  for (const directory of [
    { ...a.directories[0], metadata_only: false },
    { ...a.directories[0], metadata_only: "true" },
    { ...a.directories[0], variables_only: true },
    { ...a.directories[0], members: [] },
    { ...a.directories[0], members: [metadata, a.path] },
  ]) {
    const invalid = { ...a, directories: [directory] };
    assert.throws(
      () => parseCheck(wire({ ...report(a), sources: [invalid] }), true),
      Error,
      JSON.stringify(directory),
    );
  }
});

test("dependency lifecycle observes clean files, missing creations, directories and deletions within owning roots", () => {
  const graph = new Dependencies();
  const a = source("a"),
    b = source("b");
  assert.equal(graph.accept("one", report(a, b), graph.begin(), true), true);
  assert.equal(graph.accept("two", report(a), graph.begin(), true), true);
  for (const file of [
    "roles/a/templates/missing.conf",
    "roles/a/templates/new.txt",
    "roles/a/templates/nested/new.conf",
    "roles/a/templates",
  ]) {
    const before = graph.revision("one", a.path);
    assert.deepEqual([...graph.event("one", "/project", file)!!], [a.path])!;
    assert.ok(graph.revision("one", a.path) > before);
    assert.equal(graph.revision("one", b.path), 0);
    assert.equal(graph.revision("two", a.path), 0);
  }
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/a-extra/templates/new")!!],
    [],
  );
  assert.deepEqual(
    [...graph.event("one", "/another", "roles/a/templates/new")!!],
    [],
  );
});
test("late dependency events reject scans even before the first graph exists", () => {
  const graph = new Dependencies();
  const token = graph.begin();
  graph.event("one", "/project", "roles/a/templates/late.txt");
  assert.equal(graph.accept("one", report(source("a")), token, true), false);
  assert.equal(
    graph.accept("one", report(source("a")), graph.begin(), true),
    true,
  );
  const next = graph.begin();
  graph.event("one", "/project", "roles/b/templates/other.txt");
  assert.equal(graph.accept("one", report(source("a")), next, false), true);
});
test("partial replacement removes old reverse dependencies and full scans retain event revisions", () => {
  const graph = new Dependencies(),
    a = source("a"),
    b = source("b");
  graph.accept("one", report(a, b), graph.begin(), true);
  graph.event("one", "/project", "roles/a/templates/bad");
  const revision = graph.revision("one", a.path);
  graph.accept("one", report(a, b), graph.begin(), true);
  assert.equal(graph.revision("one", a.path), revision);
  const local = { ...a, files: [a.files[0]], directories: [] };
  graph.accept("one", report(local), graph.begin(), false);
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/a/templates/bad")!!],
    [],
  );
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/b/templates/bad")!!],
    [b.path],
  );
  graph.remove("one", b.path);
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/b/templates/bad")!!],
    [],
  );
  graph.remove("one");
  assert.equal(graph.revision("one", a.path), 0);
  graph.clear();
});
test("bounded event history rejects tokens whose observations can no longer be proved current", () => {
  const graph = new Dependencies(),
    token = graph.begin();
  for (let i = 0; i < 4100; i++) graph.event("one", "/project", `other/${i}`);
  assert.equal(graph.accept("one", report(source("a")), token, true), false);
  assert.equal(
    graph.accept("one", report(source("a")), graph.begin(), true),
    true,
  );
});
test("analysis wire validates identities, hashes, completeness, membership and optional compatibility", () => {
  const wire = (analysis: unknown) =>
    JSON.stringify({ schema_version: 2, diagnostics: [], fixes: [], analysis });
  assert.deepEqual(
    parseCheck('{"schema_version":2,"diagnostics":[],"fixes":[]}'),
    { diagnostics: [], fixes: new Map() },
  );
  assert.throws(() =>
    parseCheck('{"schema_version":2,"diagnostics":[],"fixes":[]}', true),
  );
  assert.equal(
    parseCheck(wire(report(source("a"))), true).analysis!.sources.length,
    1,
  );
  const valid = report(source("a"));
  for (const invalid of [
    { ...valid, schema_version: 2 },
    { ...valid, complete: false },
    { ...valid, root: "relative" },
    { ...valid, generation: "bad" },
    { ...valid, sources: [source("a"), source("a")] },
    { ...valid, sources: [{ ...source("a"), path: "../out" }] },
    { ...valid, sources: [{ ...source("a"), source_sha256: hash("wrong") }] },
    {
      ...valid,
      sources: [
        {
          ...source("a"),
          files: [{ path: source("a").path, state: "missing" }],
        },
      ],
    },
    {
      ...valid,
      sources: [
        {
          ...source("a"),
          directories: [
            { path: "roles/a/templates", members: ["outside.txt"] },
          ],
        },
      ],
    },
    {
      ...valid,
      sources: [
        {
          ...source("a"),
          files: [
            ...source("a").files,
            {
              path: "roles/a/templates/read.txt",
              state: "read",
              sha256: hash("read"),
            },
          ],
        },
      ],
    },
  ])
    assert.throws(() => parseCheck(wire(invalid), true));
});

test("an all-excluded workspace accepts an empty complete analysis", () => {
  const empty = report();
  const parsed = parseCheck(
    JSON.stringify({
      schema_version: 2,
      diagnostics: [],
      fixes: [],
      analysis: empty,
    }),
    true,
  );
  assert.deepEqual(parsed.analysis, empty);
  const graph = new Dependencies();
  assert.equal(
    graph.accept("one", report(source("a")), graph.begin(), true),
    true,
  );
  assert.equal(graph.accept("one", empty, graph.begin(), true), true);
  assert.equal(graph.observationKind("one", source("a").path), undefined);
});

test("full coverage retains explicitly checked buffer dependencies", () => {
  const graph = new Dependencies(),
    a = source("a"),
    b = source("b");
  graph.accept("one", report(a, b), graph.begin(), true);
  graph.accept("one", report(a), graph.begin(), true, [b.path]);
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/b/templates/new")!],
    [b.path],
  );
});
test("watcher echoes coalesce by file identity while atomic replacements invalidate", () => {
  const graph = new Dependencies(),
    a = source("a");
  graph.accept("one", report(a), graph.begin(), true);
  const first = graph.event(
    "one",
    "/project",
    "roles/a/templates/file",
    "inode1:mtime1",
  )!;
  assert.equal(first.size, 1);
  const revision = graph.revision("one", a.path);
  assert.equal(
    graph.event("one", "/project", "roles/a/templates/file", "inode1:mtime1"),
    undefined,
  );
  assert.equal(graph.revision("one", a.path), revision);
  assert.equal(
    graph.event("one", "/project", "roles/a/templates/file", "inode2:mtime1")!
      .size,
    1,
  );
});

test("a newer same-owner report cannot consume a dependency event owed to an older alias result", () => {
  const graph = new Dependencies();
  const good = source("a");
  const template = "roles/a/templates/missing.conf";
  good.files[1] = { path: template, state: "read", sha256: hash("good") };
  const bad: SourceDependencies = {
    ...good,
    files: [
      good.files[0],
      { path: template, state: "read", sha256: hash("bad") },
    ],
  };
  const initial = new Map([[template, "good-file-identity"]]);
  const changed = new Map([[template, "bad-file-identity"]]);
  assert.equal(
    graph.accept("one", report(good), graph.begin(), false, [], initial),
    true,
  );
  const aliasRevision = graph.revision("one", good.path);
  // A canonical saved check may accept the new bytes before the watcher event.
  // Its graph replacement does not replace the alias's independently cached result.
  assert.equal(
    graph.accept("one", report(bad), graph.begin(), false, [], changed),
    true,
  );
  assert.equal(graph.revision("one", good.path), aliasRevision);
  assert.deepEqual(
    [
      ...(graph.event("one", "/project", template, changed.get(template)) ??
        []),
    ],
    [good.path],
    "canonical template event must refresh an alias-owned primary",
  );
  assert.ok(graph.revision("one", good.path) > aliasRevision);
  assert.equal(
    graph.accept("one", report(bad), graph.begin(), false, [], changed),
    true,
  );
  assert.equal(
    graph.event("one", "/project", template, changed.get(template)),
    undefined,
  );
});

test("ancestor ignore controls invalidate membership without crossing sibling roles", () => {
  const graph = new Dependencies(),
    a = source("a"),
    b = source("b");
  graph.accept("one", report(a, b), graph.begin(), true);
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/a/.gitignore")!],
    [a.path],
  );
  assert.deepEqual(
    [...graph.event("one", "/project", "roles/.gitignore")!],
    [a.path, b.path],
  );
});

test("logical admission revisions revoke old selected batches and ignore unchanged control echoes", () => {
  const graph = new Dependencies(),
    a = source("a");
  graph.accept("one", report(a), graph.begin(), true);
  const before = graph.admissionRevision("one");
  graph.event("one", "/project", "roles/a/.gitignore", "new");
  assert.ok(graph.admissionRevision("one") > before);
  const current = graph.admissionRevision("one");
  graph.event("one", "/project", "roles/a/.gitignore", "new");
  assert.equal(graph.admissionRevision("one"), current);
  graph.event("one", "/project", "roles/a/templates/changed", "bytes");
  assert.equal(graph.admissionRevision("one"), current);
});

test("a reserved event fences earlier results until completion and an echo withdraws it", () => {
  const a = source("a");
  const file = "roles/a/tasks/main.yml";
  const graph = new Dependencies();
  assert.equal(graph.accept("one", report(a), graph.begin(), true), true);
  graph.event("one", "/project", file, "first");
  const revision = graph.revision("one", a.path);
  const earlier = graph.begin();
  const observed = (fingerprint: string) => new Map([[file, fingerprint]]);
  const fence = graph.reserve("one", "/project", file);
  assert.equal(graph.begin(), earlier, "a pending event issues no token");
  assert.equal(graph.revision("one", a.path), revision);
  assert.equal(
    graph.accept("one", report(a), earlier, false, [], observed("first")),
    false,
    "an earlier result cannot be accepted while its observation is pending",
  );
  assert.equal(graph.complete(fence, "first"), undefined, "echo");
  assert.equal(graph.begin(), earlier);
  assert.equal(graph.revision("one", a.path), revision);
  assert.equal(
    graph.accept("one", report(a), earlier, false, [], observed("first")),
    true,
    "a withdrawn echo leaves the earlier result acceptable",
  );
  const changed = graph.reserve("one", "/project", file);
  const during = graph.begin();
  assert.deepEqual(graph.complete(changed, "second"), new Set([a.path]));
  assert.ok(graph.begin() > during);
  assert.ok(graph.revision("one", a.path) > revision);
  assert.equal(
    graph.accept("one", report(a), during, false, [], observed("first")),
    false,
    "a result requested while pending that saw old bytes is rejected",
  );
  assert.equal(
    graph.accept("one", report(a), during, false, [], observed("second")),
    true,
    "a result requested while pending that saw new bytes is accepted",
  );
  const before = graph.begin();
  graph.release(graph.reserve("one", "/project", file));
  assert.equal(
    graph.accept("one", report(a), before, false, [], observed("second")),
    true,
    "a released fence no longer rejects results",
  );
});

test("a pending event survives graph replacement", () => {
  const a = source("a");
  const graph = new Dependencies();
  graph.accept("one", report(a), graph.begin(), true);
  const token = graph.begin();
  const fence = graph.reserve("one", "/project", "roles/a/tasks/main.yml");
  graph.remove("one");
  assert.deepEqual(graph.complete(fence, "changed"), new Set());
  assert.equal(
    graph.accept("one", report(a), token, true),
    false,
    "the completed event applies to the replacement graph",
  );
});

test("tracks reports only paths observed by a folder's accepted analysis", () => {
  const a = source("a");
  const graph = new Dependencies();
  graph.accept("one", report(a), graph.begin(), true);
  assert.equal(graph.tracks("one", "roles/a/tasks/main.yml"), true);
  assert.equal(graph.tracks("one", "roles/a/templates/missing.conf"), true);
  assert.equal(graph.tracks("one", "roles/a/templates/new.conf"), true);
  assert.equal(graph.tracks("one", "roles/b/tasks/main.yml"), false);
  assert.equal(graph.tracks("two", "roles/a/tasks/main.yml"), false);
  graph.remove("one", a.path);
  assert.equal(graph.tracks("one", "roles/a/tasks/main.yml"), false);
});

// A source reading its own file and a template, observing a metadata file's
// identity and admitting new templates through its directory.
const own = "roles/a/tasks/main.yml";
const template = "roles/a/templates/config.j2";
const metadata = "roles/a/meta/main.yml";
const content = (stat: string, text: string) => `${stat}:${hash(text)}`;
const observer = (): SourceDependencies => ({
  path: own,
  source_sha256: hash("[]\n"),
  files: [
    { path: own, sha256: hash("[]\n"), state: "read" },
    { path: template, sha256: hash("t1"), state: "read" },
  ],
  identity: [{ path: metadata, state: "regular" }],
  discovery: [],
  directories: [{ path: "roles/a/templates", state: "directory", members: [] }],
});
// Recorded observations: content fingerprints for reads and only the stat part
// for a metadata-only observation, as the editor's observations provide.
const recorded = new Map([
  [own, content("s0", "[]\n")],
  [template, content("s1", "t1")],
  [metadata, "s2"],
]);
const observed = () => {
  const graph = new Dependencies();
  assert.equal(
    graph.accept("one", report(observer()), graph.begin(), true, [], recorded),
    true,
  );
  return graph;
};

test("wouldAffect predicts whether completing the event affects a source", () => {
  for (const [file, fingerprint, expected] of [
    [own, content("s0", "[]\n"), false],
    // Same stat, new bytes: a same-size write within one clock tick.
    [own, content("s0", "[]\n# edit\n"), true],
    [template, content("s1", "t1"), false],
    [template, content("s1", "t2"), true],
    [template, content("s9", "t1"), true],
    [template, "unavailable", true],
    // A metadata-only observer ignores the content digest.
    [metadata, content("s2", "any bytes"), false],
    [metadata, content("s3", "any bytes"), true],
    [metadata, "unavailable", true],
    // A file only the directory admits has no recorded observation.
    ["roles/a/templates/new.j2", content("s4", "new"), true],
    ["roles/b/tasks/main.yml", content("s5", "other"), false],
  ] as const) {
    const label = `${file} ${fingerprint}`;
    const predicted = observed().wouldAffect("one", file, fingerprint);
    const affected = observed().event("one", "/project", file, fingerprint);
    assert.equal(predicted, expected, label);
    assert.equal(predicted, (affected?.size ?? 0) > 0, `mirrors ${label}`);
  }
  assert.equal(
    new Dependencies().wouldAffect("one", own, content("s0", "x")),
    false,
    "no graph, no observer",
  );
});

test("a replaced closed result refreshes only its verified reads; buffers keep earlier observations", () => {
  // The analysis read template t2, verified against its digest. The metadata
  // file's stat s3 was taken after the analysis and may postdate what it saw.
  const later = new Map([
    [own, content("s0", "[]\n")],
    [template, content("s6", "t2")],
    [metadata, "s3"],
  ]);
  for (const replaced of [true, false]) {
    const graph = observed();
    assert.equal(
      graph.accept(
        "one",
        report(observer()),
        graph.begin(),
        false,
        [],
        later,
        new Set(replaced ? [own] : []),
      ),
      true,
    );
    assert.equal(
      graph.wouldAffect("one", template, content("s6", "t2")),
      !replaced,
      replaced
        ? "the replaced result already reflects the read template"
        : "an open buffer may still display a result that read t1",
    );
    assert.equal(
      graph.wouldAffect("one", metadata, content("s3", "any")),
      true,
      "a metadata observation taken after the analysis is not trusted",
    );
    assert.equal(
      graph.wouldAffect("one", metadata, content("s2", "")),
      false,
      "the earlier metadata observation stays recorded",
    );
  }
});

// An open alias owns its canonical template. Its own check reads the alias's
// spelled role task, whose template options configure it; a saved analysis
// reads the canonical file under its own spelling only.
const aliasCanonical = "roles/readonly/templates/config";
const aliasTask = "roles/origin/tasks/main.yml";
const aliasSavedRead = "roles/readonly/defaults/main.yml";
const aliasTemplate = (...context: string[]): SourceDependencies => ({
  path: aliasCanonical,
  source_sha256: hash("literal"),
  identity: [],
  discovery: [],
  files: [aliasCanonical, ...context].map((path) => ({
    path,
    sha256: hash(path),
    state: "read" as const,
  })),
  directories: [],
});

test("a saved scan cannot replace a displayed buffer's own observations", () => {
  const peer = source("peer");
  for (const full of [true, false]) {
    const graph = new Dependencies();
    assert.equal(
      graph.acceptBuffer(
        "one",
        report(aliasTemplate(aliasTask)),
        graph.begin(),
        new Map([[aliasTask, "task:1"]]),
      ),
      true,
    );
    // A whole-folder or selected saved scan, with the buffer's source retained.
    assert.equal(
      graph.accept(
        "one",
        report(aliasTemplate(aliasSavedRead), peer),
        graph.begin(),
        full,
        [aliasCanonical],
        new Map([[aliasSavedRead, "saved:1"]]),
        new Set([peer.path]),
      ),
      true,
    );
    assert.equal(
      graph.wouldAffect("one", aliasTask, "task:2"),
      true,
      "the buffer's role task still refreshes it",
    );
    assert.equal(
      graph.wouldAffect("one", aliasSavedRead, "saved:2"),
      false,
      "the saved analysis's reads are not the displayed buffer's",
    );
    assert.deepEqual(
      [...graph.event("one", "/project", aliasTask, "task:2")!],
      [aliasCanonical],
    );
    // The scan's other sources are accepted as usual.
    assert.deepEqual(
      [...graph.event("one", "/project", "roles/peer/templates/new")!],
      [peer.path],
    );
  }
});

test("saved scans replace a buffer-owned source's entry that no displayed buffer of the folder recorded", () => {
  const cases: [string, (graph: Dependencies) => void, string[]][] = [
    // Only the analysis records the source; no buffer check was accepted.
    ["no entry", () => undefined, [aliasCanonical]],
    // A saved entry stands in for a buffer check that is pending or failed.
    [
      "saved stand-in",
      (graph) =>
        graph.accept("one", report(aliasTemplate()), graph.begin(), true, [
          aliasCanonical,
        ]),
      [aliasCanonical],
    ],
    // The owning buffer belongs to another folder. Its entry lives in that
    // folder's state, and the caller retains only this folder's owners.
    [
      "owner in another folder",
      (graph) => {
        graph.accept("one", report(aliasTemplate()), graph.begin(), true);
        graph.acceptBuffer(
          "two",
          report(aliasTemplate(aliasTask)),
          graph.begin(),
          new Map([[aliasTask, "task:1"]]),
        );
      },
      [],
    ],
    // Even retained by mistake, this folder holds no buffer entry for it.
    [
      "owner in another folder, retained",
      (graph) => {
        graph.accept("one", report(aliasTemplate()), graph.begin(), true);
        graph.acceptBuffer(
          "two",
          report(aliasTemplate(aliasTask)),
          graph.begin(),
          new Map([[aliasTask, "task:1"]]),
        );
      },
      [aliasCanonical],
    ],
    // The owner is gone, a closed tab or document: nothing is retained.
    [
      "owner gone",
      (graph) =>
        graph.acceptBuffer(
          "one",
          report(aliasTemplate(aliasTask)),
          graph.begin(),
          new Map([[aliasTask, "task:1"]]),
        ),
      [],
    ],
  ];
  for (const [name, setup, retained] of cases)
    for (const full of [true, false]) {
      const graph = new Dependencies();
      setup(graph);
      assert.equal(
        graph.accept(
          "one",
          report(aliasTemplate(aliasSavedRead)),
          graph.begin(),
          full,
          retained,
          new Map([[aliasSavedRead, "saved:1"]]),
        ),
        true,
        name,
      );
      assert.equal(
        graph.wouldAffect("one", aliasSavedRead, "saved:2"),
        true,
        `${name}: the saved analysis's reads refresh it`,
      );
      assert.equal(
        graph.wouldAffect("one", aliasTask, "task:2"),
        false,
        `${name}: no buffer read remains in this folder`,
      );
      assert.deepEqual(
        [...graph.event("one", "/project", aliasSavedRead, "saved:2")!],
        [aliasCanonical],
        name,
      );
      if (name.startsWith("owner in another folder"))
        assert.deepEqual(
          [...graph.event("two", "/project", aliasTask, "task:2")!],
          [aliasCanonical],
          `${name}: the other folder's buffer entry is untouched`,
        );
    }
});
