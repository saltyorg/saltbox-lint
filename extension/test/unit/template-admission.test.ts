import assert from "node:assert/strict";
import { test } from "node:test";
import {
  mkdtemp,
  mkdir,
  writeFile,
  symlink,
  realpath,
  readFile,
  rm,
} from "node:fs/promises";
import { join, relative } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash, type AnalysisRecord } from "../../src/protocol.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

const dummyToken: vscode.CancellationToken = {
  isCancellationRequested: false,
  onCancellationRequested: () => ({ dispose() {} }),
};

test("canonical template events queue the clean alias after a newer saved report replaces its graph", async () => {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-alias-event-")),
  );
  const primary = "roles/example/tasks/main.yml";
  const other = "roles/example/tasks/other.yml";
  const template = "roles/example/templates/router.conf";
  const filename = join(root, primary);
  const otherFilename = join(root, other);
  const templateFilename = join(root, template);
  const alias = join(root, "task-alias.yml");
  const text = "example_role_task: true\n";
  const good = "http:\n  routers:\n    example: {}\n";
  const bad = "http:\n  routers: {}\n";
  let otherSeq = 0;
  const state = { isDirty: false };
  const document = {
    uri: mockUri(alias),
    languageId: "yaml",
    isClosed: false,
    get isDirty() {
      return state.isDirty;
    },
    version: 1,
    getText: () => text,
  } as unknown as vscode.TextDocument;
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [document],
  });
  const timers = new Map<number, () => void>();
  let nextTimer = 0;
  const requests: { args: readonly string[] }[] = [];
  let activeTemplateBytes = good;
  const analysisFor = (
    sourcePath: string,
    tplBytes: string,
  ): AnalysisRecord => ({
    schema_version: 1,
    root,
    generation: hash(tplBytes),
    complete: true,
    sources: [
      {
        path: sourcePath,
        source_sha256: hash(sourcePath === primary ? text : tplBytes),
        files:
          sourcePath === primary
            ? [
                { path: primary, state: "read", sha256: hash(text) },
                { path: template, state: "read", sha256: hash(tplBytes) },
              ]
            : [{ path: template, state: "read", sha256: hash(tplBytes) }],
        identity: [],
        discovery: [],
        directories: [],
      },
    ],
  });
  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    schedule: (cb) => {
      const id = ++nextTimer;
      timers.set(id, cb);
      return () => {
        timers.delete(id);
      };
    },
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      requests.push({ args: request.args });
      const target = request.args.at(-1);
      const isTemplateSelected = target === template;
      return JSON.stringify({
        schema_version: 2,
        diagnostics: [],
        fixes: [],
        analysis: analysisFor(
          isTemplateSelected ? template : primary,
          activeTemplateBytes,
        ),
      });
    },
  });
  try {
    await mkdir(join(root, "roles/example/tasks"), { recursive: true });
    await mkdir(join(root, "roles/example/templates"), { recursive: true });
    await writeFile(join(root, ".saltbox-lint"), "");
    await writeFile(filename, text);
    await writeFile(otherFilename, `other_seq: ${otherSeq}\n`);
    await symlink(filename, alias, "file");
    await writeFile(templateFilename, good);

    const flush = async () => {
      await editor.settleContext();
      while (timers.size) {
        const pending = [...timers.values()];
        timers.clear();
        for (const cb of pending) cb();
        await editor.join();
      }
    };

    await editor.ready();
    // Drain startup timer cleanly while folders=[]
    host.setFolders([]);
    await flush();
    host.setFolders([folder]);

    // Establish complete scan + alias ownership with `good`.
    await editor.checkWorkspace();
    assert.equal(editor.status(document).state, "current");

    // A newer saved report observes `bad` on `template` while the open alias
    // retains its own earlier buffer observation (`good`).
    activeTemplateBytes = bad;
    await writeFile(templateFilename, bad);
    await writeFile(otherFilename, `other_seq: ${++otherSeq}\n`);
    requests.length = 0;
    editor.refresh([mockUri(otherFilename)]);
    await flush();
    assert.ok(requests.length >= 1);
    requests.length = 0;

    // Now the canonical template event arrives: must refresh the clean alias AND queue the closed template.
    editor.removeFile(mockUri(templateFilename));
    await editor.settleContext();
    assert.ok(timers.size >= 1);
    await flush();
    assert.ok(
      requests.some((r) => r.args.includes("--stdin-filename")),
      "canonical template event must refresh an alias-owned primary",
    );
    assert.ok(
      requests.some((r) => r.args.includes(template)),
      "closed template itself is also queued for a read-only selected check",
    );

    // Echo of the same consumed event coalesces with zero new timers.
    requests.length = 0;
    editor.removeFile(mockUri(templateFilename));
    await editor.settleContext();
    assert.equal(timers.size, 0, "the consumed event still coalesces its echo");

    // Dirty alias remains stale without an automatic buffer check; closed template still queues.
    state.isDirty = true;
    activeTemplateBytes = good;
    await writeFile(templateFilename, good);
    await writeFile(otherFilename, `other_seq: ${++otherSeq}\n`);
    requests.length = 0;
    editor.refresh([mockUri(otherFilename)]);
    await flush();
    assert.ok(requests.length >= 1);
    requests.length = 0;

    editor.removeFile(mockUri(templateFilename));
    await flush();
    assert.equal(
      requests.some((r) => r.args.includes("--stdin-filename")),
      false,
      "dirty aliases remain stale without an automatic buffer check",
    );
    assert.ok(requests.some((r) => r.args.includes(template)));
    assert.equal(await realpath(alias), filename);
    assert.equal(hash(await readFile(filename)), hash(text));
  } finally {
    editor.dispose();
    await editor.join().catch(() => undefined);
    host.dispose();
    await rm(root, { recursive: true, force: true });
  }
});

test("first plaintext alias admission resolves canonical templates and retains origin without granting writes", async () => {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-template-admission-")),
  );
  const external = root + "-external";
  const directory = join(root, "roles/demo/templates");
  const alias = join(root, "readonly-alias");
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const documents: vscode.TextDocument[] = [];
  const host = createVscodeHostDouble({
    folders: [folder],
    documents,
  });
  const checkedPaths: string[] = [];
  let holdRealpath: (() => Promise<void>) | undefined;
  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    schedule: () => () => {},
    files: {
      realpath: async (target: string) => {
        if (holdRealpath) await holdRealpath();
        return realpath(target);
      },
    },
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      if (request.args.includes("--stdin-filename")) {
        const stdinFile =
          request.args[request.args.indexOf("--stdin-filename") + 1];
        checkedPaths.push(stdinFile);
        const rel = relative(root, stdinFile).replaceAll("\\", "/");
        const input = String(request.input ?? "");
        return JSON.stringify({
          schema_version: 2,
          diagnostics: [],
          fixes: [],
          analysis: {
            schema_version: 1,
            root,
            generation: hash("gen"),
            complete: true,
            sources: [
              {
                path: rel,
                source_sha256: hash(input),
                files: [{ path: rel, state: "read", sha256: hash(input) }],
                identity: [],
                discovery: [],
                directories: [],
              },
            ],
          },
        });
      }
      return JSON.stringify({
        schema_version: 2,
        diagnostics: [],
        fixes: [],
        analysis: {
          schema_version: 1,
          root,
          generation: hash("gen"),
          complete: true,
          sources: [],
        },
      });
    },
  });
  try {
    await mkdir(directory, { recursive: true });
    await writeFile(join(root, ".saltbox-lint"), "");
    await writeFile(
      join(directory, "config"),
      "{{ lookup('role_var', '_port') }}",
    );
    await symlink(directory, alias, "junction");
    await editor.ready();

    const state = { version: 1, isClosed: false };
    const doc = {
      uri: mockUri(join(alias, "config")),
      languageId: "plaintext",
      get isClosed() {
        return state.isClosed;
      },
      isDirty: false,
      get version() {
        return state.version;
      },
      getText: () => "{{ lookup('role_var', '_port') }}",
    } as unknown as vscode.TextDocument;
    documents.push(doc);
    await editor.check(doc, true);
    assert.deepEqual(
      checkedPaths,
      [join(directory, "config")],
      "direct check admits the first alias request",
    );
    assert.ok(
      host.fileWatchers.some(
        (w) =>
          !w.disposed &&
          w.pattern.baseUri.fsPath === alias &&
          w.pattern.pattern === "config",
      ),
    );
    assert.equal(editor.providerDocuments().includes(doc), true);
    assert.equal(editor.writable(doc), false);
    for (const mode of ["canonical", "lint-fixes"] as const)
      assert.equal((await editor.format(doc, mode)).length, 0);
    await editor.fixAll(doc.uri);

    const ordinary = {
      uri: mockUri(join(root, "notes")),
      languageId: "plaintext",
      isClosed: false,
      isDirty: false,
      version: 1,
      getText: () => "ordinary plaintext",
    } as unknown as vscode.TextDocument;
    await writeFile(ordinary.uri.fsPath, "ordinary plaintext");
    documents.push(ordinary);
    await editor.check(ordinary, true);
    assert.deepEqual(checkedPaths, [join(directory, "config")]);
    assert.equal(editor.providerDocuments().includes(ordinary), false);
    assert.equal(editor.writable(ordinary), false);

    await writeFile(external, "outside root");
    const escaping = {
      uri: mockUri(join(root, "escaping-alias")),
      languageId: "plaintext",
      isClosed: false,
      isDirty: false,
      version: 1,
      getText: () => "outside root",
    } as unknown as vscode.TextDocument;
    await symlink(external, escaping.uri.fsPath, "file");
    documents.push(escaping);
    await editor.check(escaping, true);
    assert.deepEqual(checkedPaths, [join(directory, "config")]);
    assert.equal(
      editor.providerDocuments().includes(escaping),
      false,
      "escaping aliases never receive checking ownership",
    );

    for (const scenario of [
      "changed version",
      "changed root",
      "closed",
      "untrusted",
    ] as const) {
      // Fresh document instance with no remembered owner yet.
      const freshState = { version: 1, isClosed: false };
      const freshDoc = {
        uri: mockUri(join(alias, "config")),
        languageId: "plaintext",
        get isClosed() {
          return freshState.isClosed;
        },
        isDirty: false,
        get version() {
          return freshState.version;
        },
        getText: () => "{{ lookup('role_var', '_port') }}",
      } as unknown as vscode.TextDocument;
      editor.close(doc);
      // Create a fresh editor so sourceOwners starts completely empty.
      const subHost = createVscodeHostDouble({
        folders: [folder],
        documents: [freshDoc],
      });
      const entered = Promise.withResolvers<void>();
      const release = Promise.withResolvers<void>();
      let subCalls = 0;
      const subEditor = new EditorIntegration("fixture-cli", {
        vscode: subHost.api,
        schedule: () => () => {},
        files: {
          realpath: async (target: string) => {
            if (target === freshDoc.uri.fsPath) {
              entered.resolve();
              await release.promise;
            }
            return realpath(target);
          },
        },
        runProcess: async () => {
          subCalls++;
          return "";
        },
      });
      try {
        await subEditor.ready();
        const pending = subEditor.check(freshDoc, false, 1);
        await entered.promise;
        if (scenario === "changed version") freshState.version++;
        if (scenario === "changed root") subEditor.refresh([folder.uri]);
        if (scenario === "closed") freshState.isClosed = true;
        if (scenario === "untrusted") subHost.setTrusted(false);
        release.resolve();
        await pending;
        assert.equal(subCalls, 0, scenario);
        assert.equal(
          subEditor.providerDocuments().includes(freshDoc),
          false,
          "stale admission never establishes a source owner: " + scenario,
        );
      } finally {
        release.resolve();
        subEditor.dispose();
        await subEditor.join().catch(() => undefined);
        subHost.dispose();
      }
    }
  } finally {
    holdRealpath = undefined;
    editor.dispose();
    await editor.join().catch(() => undefined);
    host.dispose();
    await rm(external, { force: true });
    await rm(root, { recursive: true, force: true });
  }
});

test("closed watcher selection checks physical templates by canonical identity and preserves ordinary YAML primaries", async () => {
  const base = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-template-selection-")),
  );
  const templates = join(base, "roles/demo/templates");
  const yaml = join(base, "roles/demo/defaults/main.yml");
  try {
    await mkdir(templates, { recursive: true });
    await mkdir(join(base, "roles/demo/defaults"), { recursive: true });
    await writeFile(join(base, ".saltbox-lint"), "");
    await writeFile(join(templates, ".saltbox-lint"), "");
    await writeFile(yaml, "demo_role_value: true\n");
    await writeFile(join(templates, "config.yaml"), "{% if broken %}");
    await symlink(
      join(templates, "config.yaml"),
      join(base, "hidden.yaml"),
      "file",
    );
    await symlink(yaml, join(templates, "yaml-alias.yaml"), "file");

    for (const scenario of [
      {
        filename: join(templates, "config.yaml"),
        narrow: true,
        open: false,
        selected: "config.yaml",
      },
      {
        filename: join(base, "hidden.yaml"),
        narrow: false,
        open: false,
        selected: "roles/demo/templates/config.yaml",
      },
      {
        filename: join(templates, "yaml-alias.yaml"),
        narrow: false,
        open: false,
        selected: "roles/demo/defaults/main.yml",
      },
      {
        filename: yaml,
        narrow: false,
        open: false,
        selected: "roles/demo/defaults/main.yml",
      },
      {
        filename: join(templates, "config.yaml"),
        narrow: true,
        open: true,
        selected: undefined,
      },
    ]) {
      const activeRoot = scenario.narrow ? templates : base;
      const folder = {
        uri: mockUri(base),
        name: "root",
        index: 0,
      } as vscode.WorkspaceFolder;
      const documents: vscode.TextDocument[] = scenario.open
        ? [
            {
              uri: mockUri(scenario.filename),
              languageId: "yaml",
              isClosed: false,
              isDirty: false,
              version: 1,
              getText: () => "{% if broken %}",
            } as unknown as vscode.TextDocument,
          ]
        : [];
      const host = createVscodeHostDouble({
        folders: [folder],
        documents,
        settings: { root: scenario.narrow ? "roles/demo/templates" : "" },
      });
      const timers: (() => void)[] = [];
      const selectedCalls: string[][] = [];
      const stdinCalls: string[] = [];
      const editor = new EditorIntegration("fixture-cli", {
        vscode: host.api,
        schedule: (cb) => {
          timers.push(cb);
          return () => {
            const idx = timers.indexOf(cb);
            if (idx >= 0) timers.splice(idx, 1);
          };
        },
        runProcess: async (request) => {
          if (request.args[0] === "--version") return "0.0.0-test";
          if (request.args[0] === "rules")
            return JSON.stringify({ schema_version: 1, rules: [] });
          if (request.args.includes("--stdin-filename")) {
            stdinCalls.push(
              request.args[request.args.indexOf("--stdin-filename") + 1],
            );
            return JSON.stringify({
              schema_version: 2,
              diagnostics: [],
              fixes: [],
              analysis: {
                schema_version: 1,
                root: activeRoot,
                generation: hash("g"),
                complete: true,
                sources: [],
              },
            });
          }
          const sepIndex = request.args.indexOf("--");
          const targets = request.args.slice(sepIndex + 1);
          if (!targets.includes(".")) selectedCalls.push(targets);
          return JSON.stringify({
            schema_version: 2,
            diagnostics: [],
            fixes: [],
            analysis: {
              schema_version: 1,
              root: activeRoot,
              generation: hash("g"),
              complete: true,
              sources: [],
            },
          });
        },
      });
      try {
        await editor.ready();
        host.setFolders([]);
        for (const cb of timers.splice(0)) cb();
        await editor.join();
        host.setFolders([folder]);
        // Mark complete scan so file events take the selected batch path.
        await editor.checkWorkspace();
        selectedCalls.length = 0;
        stdinCalls.length = 0;
        timers.length = 0;

        editor.removeFile(mockUri(scenario.filename));
        await editor.settleContext();
        for (const cb of timers.splice(0)) cb();
        const deadline = Date.now() + 5000;
        while (
          selectedCalls.length + stdinCalls.length < 1 &&
          Date.now() < deadline
        )
          await new Promise<void>((resolve) => setImmediate(resolve));
        if (scenario.open) {
          assert.deepEqual(stdinCalls, [scenario.filename]);
        } else {
          assert.deepEqual(selectedCalls, [[scenario.selected]]);
        }
      } finally {
        editor.dispose();
        await editor.join().catch(() => undefined);
        host.dispose();
      }
    }
  } finally {
    await rm(base, { recursive: true, force: true });
  }
});

test("snapshot check and query retain reverse template spelling while responses remain canonically owned", async () => {
  const root = await realpath(
    await mkdtemp(join(tmpdir(), "saltbox-template-wire-")),
  );
  let filename = join(root, "roles/demo/defaults/main.yml");
  const alias = join(root, "roles/a/templates/alias.j2");
  const text = 'demo_role_value: "{{ value\n }}"\n';
  let buffer = text;
  const state = { version: 1 };
  const doc = {
    uri: mockUri(alias),
    languageId: "plaintext",
    get version() {
      return state.version;
    },
    isClosed: false,
    isDirty: false,
    getText: () => buffer,
  } as unknown as vscode.TextDocument;
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [doc],
  });
  const requests: { args: readonly string[]; input?: string | Uint8Array }[] =
    [];
  const editor = new EditorIntegration("controlled-CLI", {
    vscode: host.api,
    schedule: () => () => {},
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      requests.push(request);
      throw new Error(
        "controlled wire capture stops before response acceptance",
      );
    },
  });
  try {
    await mkdir(join(root, "roles/demo/defaults"), { recursive: true });
    await mkdir(join(root, "roles/a/templates"), { recursive: true });
    await writeFile(join(root, ".saltbox-lint"), "");
    await writeFile(filename, text);
    await symlink(filename, alias, "file");
    await editor.ready();

    await editor.check(doc, true, 1);
    await editor.navigation.definition(
      doc,
      { line: 0, character: 25 } as vscode.Position,
      dummyToken,
    );
    assert.equal(requests.length, 2);
    for (const request of requests) {
      assert.equal(
        request.args[request.args.indexOf("--stdin-filename") + 1],
        filename,
      );
      assert.equal(
        request.args[request.args.indexOf("--stdin-source-filename") + 1],
        alias,
      );
      assert.equal(request.input, text);
    }
    assert.deepEqual(
      requests.map((request) => request.args[0]),
      ["check", "query"],
    );

    // Both spellings are templates, but the alias role still owns relevant
    // task configuration. The original spelling must accompany both requests.
    filename = join(root, "roles/b/templates/config");
    await mkdir(join(root, "roles/b/templates"), { recursive: true });
    await writeFile(filename, text);
    await rm(alias);
    await symlink(filename, alias, "file");
    state.version = 2;
    requests.length = 0;
    await editor.check(doc, true, 2);
    await editor.navigation.definition(
      doc,
      { line: 0, character: 25 } as vscode.Position,
      dummyToken,
    );
    assert.equal(requests.length, 2);
    for (const request of requests) {
      assert.equal(
        request.args[request.args.indexOf("--stdin-filename") + 1],
        filename,
      );
      assert.equal(
        request.args[request.args.indexOf("--stdin-source-filename") + 1],
        alias,
      );
      assert.equal(request.input, text);
    }

    const raw = Uint8Array.from([0xff, 0x00, 0x0d, 0x0a]);
    await writeFile(filename, raw);
    buffer = Buffer.from(raw).toString("utf8");
    state.version = 3;
    requests.length = 0;
    await editor.check(doc, true, 3);
    assert.equal(requests.length, 1);
    assert.equal(
      requests[0].args[requests[0].args.indexOf("--stdin-source-filename") + 1],
      alias,
    );
    assert.deepEqual(
      [...(requests[0].input as Uint8Array)],
      [...raw],
      "unsupported templates send raw bytes without editor replacement characters",
    );
    await editor.navigation.definition(
      doc,
      { line: 0, character: 0 } as vscode.Position,
      dummyToken,
    );
    assert.equal(
      requests.length,
      1,
      "navigation declines invalid UTF8 before subprocess work",
    );
  } finally {
    editor.dispose();
    await editor.join().catch(() => undefined);
    host.dispose();
    await rm(root, { recursive: true, force: true });
  }
});
