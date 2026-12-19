import assert from "node:assert/strict";
import { test } from "node:test";
import * as fs from "node:fs/promises";
import { join, relative } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

function document(
  filename: string,
  languageId = "yaml",
  isDirty = false,
): vscode.TextDocument {
  const state = { version: 1, isClosed: false, isDirty };
  return {
    uri: mockUri(filename),
    languageId,
    get isClosed() {
      return state.isClosed;
    },
    set isClosed(v: boolean) {
      state.isClosed = v;
    },
    get isDirty() {
      return state.isDirty;
    },
    set isDirty(v: boolean) {
      state.isDirty = v;
    },
    get version() {
      return state.version;
    },
    set version(v: number) {
      state.version = v;
    },
    getText: () => "value: 1\n",
  } as unknown as vscode.TextDocument;
}

const dummyToken: vscode.CancellationToken = {
  isCancellationRequested: false,
  onCancellationRequested: () => ({ dispose() {} }),
};

async function fixture() {
  const root = await fs.realpath(
    await fs.mkdtemp(join(tmpdir(), "saltbox-source-admission-")),
  );
  await fs.writeFile(join(root, ".saltbox-lint"), "");
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const documents: vscode.TextDocument[] = [];
  const deletedDiagnostics: string[] = [];
  const checkedPaths: string[] = [];
  let processRequests = 0;
  let processFailure: string | undefined;
  let fault: { filename: string; code: string } | undefined;
  let beforeRealpath: ((filename: string) => Promise<void>) | undefined;

  const host = createVscodeHostDouble({
    folders: [folder],
    documents,
    onDeleteDiagnostics: (uri) => {
      deletedDiagnostics.push(uri.toString());
    },
  });

  const editor = new EditorIntegration("controlled-CLI", {
    vscode: host.api,
    schedule: () => () => {},
    files: {
      realpath: async (filename: string) => {
        await beforeRealpath?.(filename);
        if (fault?.filename === filename)
          throw Object.assign(new Error("controlled filesystem failure"), {
            code: fault.code,
          });
        return fs.realpath(filename);
      },
    },
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      processRequests++;
      if (processFailure) {
        throw Object.assign(new Error("controlled process boundary"), {
          code: processFailure,
        });
      }
      if (
        request.args[0] === "check" &&
        request.args.includes("--stdin-filename")
      ) {
        const stdinFilename =
          request.args[request.args.indexOf("--stdin-filename") + 1];
        checkedPaths.push(stdinFilename);
        const rel = relative(root, stdinFilename).replaceAll("\\", "/");
        const inputText = String(request.input ?? "value: 1\n");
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
                source_sha256: hash(inputText),
                files: [{ path: rel, state: "read", sha256: hash(inputText) }],
                identity: [],
                discovery: [],
                directories: [],
              },
            ],
          },
        });
      }
      throw new Error("unexpected process call: " + request.args.join(" "));
    },
  });
  await editor.ready();

  const own = async (doc: vscode.TextDocument) => {
    documents.push(doc);
    await editor.check(doc, true);
    assert.equal(editor.providerDocuments().includes(doc), true);
  };

  return {
    root,
    documents,
    editor,
    host,
    checkedPaths,
    deletedDiagnostics,
    own,
    requests: () => processRequests,
    resetRequests: () => {
      processRequests = 0;
    },
    fault(value: typeof fault) {
      fault = value;
    },
    beforeResolve(callback: typeof beforeRealpath) {
      beforeRealpath = callback;
    },
    processError(code: string | undefined) {
      processFailure = code;
    },
    async impact(doc: vscode.TextDocument) {
      host.raw.window.activeTextEditor = {
        document: doc,
        selection: { active: { line: 0, character: 0 } },
      } as unknown as vscode.TextEditor;
      return editor.navigation.impact();
    },
    async dispose() {
      editor.dispose();
      await editor.join().catch(() => undefined);
      host.dispose();
      await fs.rm(root, { recursive: true, force: true });
    },
  };
}

test("deleted alias parents quietly decline checks, queries and formatting and do not reject unrelated startup checks", async () => {
  const f = await fixture();
  try {
    const directory = join(f.root, "roles/one/tasks");
    const alias = join(f.root, "navalias");
    await fs.mkdir(directory, { recursive: true });
    await fs.writeFile(join(directory, "main.yml"), "value: 1\n");
    await fs.symlink(join(f.root, "roles/one"), alias, "junction");
    const stale = document(join(alias, "tasks/main.yml"));
    const valid = document(join(directory, "main.yml"));
    await f.own(stale);
    f.documents.push(valid);
    await fs.rm(alias, { recursive: true });
    f.checkedPaths.length = 0;
    f.resetRequests();
    f.host.errorNotices.length = 0;
    f.host.outputLines.length = 0;
    await assert.doesNotReject(
      Promise.all([f.editor.check(stale), f.editor.check(valid)]),
    );
    assert.deepEqual(
      f.checkedPaths,
      [valid.uri.fsPath],
      "one unavailable open document cannot reject unrelated startup checks",
    );
    f.resetRequests();
    for (const manual of [false, true]) await f.editor.check(stale, manual);
    assert.equal(await f.impact(stale), undefined);
    for (const mode of ["canonical", "lint-fixes"] as const)
      assert.equal((await f.editor.format(stale, mode)).length, 0);
    assert.equal(f.requests(), 0);
    assert.equal(f.host.errorNotices.length, 0);
    assert.equal(f.editor.providerDocuments().includes(stale), false);
    assert.ok(f.deletedDiagnostics.includes(stale.uri.toString()));
    // Source watcher for the retired alias must be disposed.
    assert.ok(
      f.host.fileWatchers
        .filter((w) => w.pattern.baseUri.fsPath === join(alias, "tasks"))
        .every((w) => w.disposed),
      "retired source watcher is released",
    );
    await fs.symlink(join(f.root, "roles/one"), alias, "junction");
    await f.editor.check(stale, true);
    assert.equal(f.editor.providerDocuments().includes(stale), true);
  } finally {
    await f.dispose();
  }
});

test("known removed YAML and dirty template owners lose diagnostics before watcher delivery; fresh missing YAML leaves keep their identity", async () => {
  const f = await fixture();
  try {
    for (const [relativePath, language] of [
      ["roles/demo/tasks/main.yml", "yaml"],
      ["roles/demo/templates/config", "plaintext"],
      ["output.j2", "jinja"],
    ]) {
      const filename = join(f.root, relativePath);
      await fs.mkdir(join(filename, ".."), { recursive: true });
      await fs.writeFile(filename, "value: 1\n");
      const doc = document(filename, language, true);
      await f.own(doc);
      await fs.rm(filename);
      await f.editor.check(doc, true);
      assert.equal(
        f.editor.providerDocuments().includes(doc),
        false,
        relativePath,
      );
      assert.ok(
        f.deletedDiagnostics.includes(doc.uri.toString()),
        relativePath,
      );
    }
    const missing = document(
      join(f.root, "roles/demo/tasks/new.yml"),
      "yaml",
      true,
    );
    f.documents.push(missing);
    await f.editor.check(missing, true);
    await f.editor.check(missing, true);
    assert.equal(
      f.editor.providerDocuments().includes(missing),
      true,
      "a missing ordinary YAML leaf with an existing parent retains the established unsaved-source identity",
    );
    const missingTemplate = document(
      join(f.root, "roles/demo/templates/new.conf"),
      "plaintext",
      true,
    );
    f.documents.push(missingTemplate);
    await f.editor.check(missingTemplate, true);
    assert.equal(f.editor.providerDocuments().includes(missingTemplate), false);
    assert.equal(f.host.errorNotices.length, 0);
  } finally {
    await f.dispose();
  }
});

test("admission of a retargeted escaping source declines and revokes its previous owner; canonical buffer ownership remains separate", async () => {
  const f = await fixture();
  const external = f.root + "-outside.yml";
  try {
    const canonical = join(f.root, "source.yml");
    const alias = join(f.root, "source-alias.yml");
    await fs.writeFile(canonical, "value: 1\n");
    await fs.writeFile(external, "value: 1\n");
    await fs.symlink(canonical, alias, "file");
    const stale = document(alias);
    const valid = document(canonical);
    await f.own(stale);
    await f.own(valid);
    await fs.rm(alias);
    await fs.symlink(external, alias, "file");
    await assert.doesNotReject(f.editor.check(stale, true));
    assert.equal(f.editor.providerDocuments().includes(stale), false);
    assert.equal(f.editor.providerDocuments().includes(valid), true);
    assert.equal(
      f.editor.status(valid).state,
      "current",
      "withdrawing an alias preserves another live canonical buffer result",
    );
    assert.equal(f.host.errorNotices.length, 0);
    await fs.rm(alias);
    await fs.symlink(canonical, alias, "file");
    await f.editor.check(stale, true);
    assert.equal(f.editor.providerDocuments().includes(stale), true);
  } finally {
    await f.dispose();
    await fs.rm(external, { force: true });
  }
});

test("unexpected admission filesystem failures remain failed check status and manual notices; ordinary plaintext is quiet", async () => {
  const f = await fixture();
  try {
    const doc = document(join(f.root, "source.yml"));
    await fs.writeFile(doc.uri.fsPath, "value: 1\n");
    f.documents.push(doc);
    for (const code of ["EACCES", "EIO"]) {
      f.fault({ filename: doc.uri.fsPath, code });
      const before = f.host.errorNotices.length;
      await assert.doesNotReject(f.editor.check(doc, true));
      assert.equal(f.editor.status(doc).state, "failed");
      assert.equal(f.host.errorNotices.length, before + 1);
      assert.match(
        f.host.errorNotices.at(-1)!,
        /controlled filesystem failure/,
      );
    }
    const beforeBg = f.host.errorNotices.length;
    const beforeOut = f.host.outputLines.length;
    f.fault({ filename: doc.uri.fsPath, code: "EIO" });
    await f.editor.check(doc, false);
    assert.equal(f.host.errorNotices.length, beforeBg);
    assert.equal(f.host.outputLines.length, beforeOut + 1);

    const beforePlain = f.host.outputLines.length;
    const beforePlainNotices = f.host.errorNotices.length;
    const plain = document(join(f.root, "notes"), "plaintext");
    f.documents.push(plain);
    f.fault({ filename: plain.uri.fsPath, code: "EIO" });
    await f.editor.check(plain, true);
    assert.equal(f.host.outputLines.length, beforePlain);
    assert.equal(f.host.errorNotices.length, beforePlainNotices);
    assert.equal(f.editor.providerDocuments().includes(plain), false);
  } finally {
    await f.dispose();
  }
});

test("source removal between admission and snapshot retires the owner without a child or manual failure", async () => {
  const f = await fixture();
  try {
    const parent = join(f.root, "roles/demo/templates");
    const doc = document(join(parent, "config"), "plaintext", true);
    await fs.mkdir(parent, { recursive: true });
    await fs.writeFile(doc.uri.fsPath, "value: 1\n");
    await f.own(doc);
    f.resetRequests();
    let resolutions = 0;
    f.beforeResolve(async (filename) => {
      if (filename === doc.uri.fsPath && ++resolutions === 2)
        await fs.rm(parent, { recursive: true });
    });
    assert.deepEqual(
      await f.editor.navigation.definition(
        doc,
        { line: 0, character: 0 } as vscode.Position,
        dummyToken,
      ),
      [],
    );
    assert.equal(resolutions, 2);
    assert.equal(f.editor.providerDocuments().includes(doc), false);
    assert.equal(f.host.errorNotices.length, 0);
    assert.equal(f.requests(), 0);
  } finally {
    await f.dispose();
  }
});

test("a provider or formatter is sufficient to withdraw a removed source before any check or watcher event", async () => {
  for (const operation of [
    "definition",
    "canonical",
    "lint-fixes",
    "template definition",
  ] as const) {
    const f = await fixture();
    try {
      const template = operation === "template definition";
      const parent = join(
        f.root,
        template ? "roles/demo/templates" : "roles/demo/tasks",
      );
      const doc = document(
        join(parent, template ? "config" : "main.yml"),
        template ? "plaintext" : "yaml",
        true,
      );
      await fs.mkdir(parent, { recursive: true });
      await fs.writeFile(doc.uri.fsPath, "value: 1\n");
      await f.own(doc);
      f.resetRequests();
      await fs.rm(parent, { recursive: true });
      // ENOTDIR is also an identity refusal, rather than an editor failure.
      await fs.writeFile(parent, "replaced directory");
      if (operation === "definition" || operation === "template definition")
        assert.equal(await f.impact(doc), undefined);
      else assert.equal((await f.editor.format(doc, operation)).length, 0);
      assert.equal(
        f.editor.providerDocuments().includes(doc),
        false,
        operation,
      );
      assert.equal(f.host.errorNotices.length, 0, operation);
      assert.equal(f.requests(), 0, operation);
    } finally {
      await f.dispose();
    }
  }
});

test("a stale unavailable admission cannot withdraw a newer document revision's owner", async () => {
  const f = await fixture();
  try {
    const doc = document(join(f.root, "source.yml"));
    await fs.writeFile(doc.uri.fsPath, "value: 1\n");
    await f.own(doc);
    let entered!: () => void;
    let release!: () => void;
    const reached = new Promise<void>((resolve) => {
      entered = resolve;
    });
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    f.beforeResolve(async (filename) => {
      if (filename !== doc.uri.fsPath) return;
      entered();
      await held;
      throw Object.assign(new Error("controlled absent old identity"), {
        code: "ENOENT",
      });
    });
    const pending = f.editor.check(doc, false, 1);
    await reached;
    (doc as { version: number }).version = 2;
    release();
    await pending;
    assert.equal(f.editor.providerDocuments().includes(doc), true);
    assert.equal(f.host.errorNotices.length, 0);
  } finally {
    await f.dispose();
  }
});

test("missing CLI errors after submission retain manual reporting for queries, formatting and checks", async () => {
  const f = await fixture();
  try {
    const doc = document(join(f.root, "source.yml"));
    await fs.writeFile(doc.uri.fsPath, "value: 1\n");
    f.documents.push(doc);
    f.processError("ENOENT");
    await f.impact(doc);
    assert.equal(f.requests(), 1);
    assert.equal(f.host.errorNotices.length, 1);
    assert.match(f.host.errorNotices[0], /Static role lookup impact failed/);
    for (const mode of ["canonical", "lint-fixes"] as const)
      assert.equal((await f.editor.format(doc, mode)).length, 0);
    assert.equal(f.requests(), 3);
    assert.equal(f.host.errorNotices.length, 3);
    await f.editor.check(doc, true);
    assert.equal(f.requests(), 4);
    assert.equal(f.host.errorNotices.length, 4);
    assert.equal(f.editor.status(doc).state, "failed");
    assert.equal(f.editor.providerDocuments().includes(doc), true);
  } finally {
    await f.dispose();
  }
});
