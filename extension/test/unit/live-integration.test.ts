import assert from "node:assert/strict";
import {
  mkdir,
  mkdtemp,
  realpath,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test, type TestContext } from "node:test";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

async function fixture(t: TestContext, useTemplateAlias = false) {
  const dir = await mkdtemp(join(tmpdir(), "saltbox-live-integration-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const root = await realpath(dir);
  await writeFile(join(root, ".saltbox-lint"), "");
  const primaryPath = join(root, "primary.yml");
  const templatePath = join(root, "roles/a/templates/config.yaml");
  await mkdir(join(root, "roles/a/templates"), { recursive: true });
  await writeFile(templatePath, "value: 1\r\n");
  if (useTemplateAlias) await symlink(templatePath, primaryPath, "file");
  else await writeFile(primaryPath, "value: 1\r\n");

  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const state = {
    version: 1,
    isDirty: true,
    isClosed: false,
    text: "value: 1\r\n",
  };
  const document = {
    uri: mockUri(primaryPath),
    languageId: "yaml",
    get version() {
      return state.version;
    },
    set version(v: number) {
      state.version = v;
    },
    get isDirty() {
      return state.isDirty;
    },
    set isDirty(v: boolean) {
      state.isDirty = v;
    },
    get isClosed() {
      return state.isClosed;
    },
    set isClosed(v: boolean) {
      state.isClosed = v;
    },
    getText: () => state.text,
  } as unknown as vscode.TextDocument;

  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [document],
    settings: { checkOnType: false },
  });
  const calls: {
    args: readonly string[];
    input: string | Uint8Array | undefined;
    versionAtLaunch: number;
  }[] = [];
  const scheduled = new Map<number, () => void>();
  let nextTimerId = 0;
  const timers = {
    setTimeout(cb: () => void) {
      const id = ++nextTimerId;
      scheduled.set(id, cb);
      return id;
    },
    clearTimeout(id: unknown) {
      scheduled.delete(id as number);
    },
    flush() {
      const callbacks = [...scheduled.values()];
      scheduled.clear();
      for (const cb of callbacks) cb();
    },
    size: () => scheduled.size,
  };
  let onCheckLaunch: (() => void) | undefined;
  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    liveTimers: timers,
    schedule: () => () => {},
    runProcess: async (request) => {
      if (request.args[0] === "--version") return "0.0.0-test";
      if (request.args[0] === "rules")
        return JSON.stringify({ schema_version: 1, rules: [] });
      calls.push({
        args: request.args,
        input: request.input,
        versionAtLaunch: state.version,
      });
      onCheckLaunch?.();
      const sourcePath = useTemplateAlias
        ? "roles/a/templates/config.yaml"
        : "primary.yml";
      const sourceText = String(request.input ?? state.text);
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
              path: sourcePath,
              source_sha256: hash(sourceText),
              files: [
                {
                  path: sourcePath,
                  state: "read",
                  sha256: hash(sourceText),
                },
              ],
              identity: [],
              discovery: [],
              directories: [],
            },
          ],
        },
      });
    },
  });
  t.after(async () => {
    editor.dispose();
    await editor.join().catch(() => undefined);
    host.dispose();
  });
  await editor.ready();
  const waitForCheck = () =>
    new Promise<void>((resolve) => {
      onCheckLaunch = () => {
        onCheckLaunch = undefined;
        resolve();
      };
    });
  const settle = async () => {
    for (let i = 0; i < 6; i++)
      await new Promise<void>((resolve) => setImmediate(resolve));
  };
  return {
    root,
    editor,
    document,
    host,
    calls,
    timers,
    waitForCheck,
    settle,
    enabled(value: boolean) {
      host.settings.set("checkOnType", value);
      host.fireConfiguration("saltboxLint.checkOnType");
    },
  };
}

test("real change path invalidates immediately, default-off launches none, enabled uses latest buffer check without writable actions", async (t) => {
  const f = await fixture(t);
  await f.editor.check(f.document, true);
  assert.equal(f.editor.status(f.document).state, "current");
  f.calls.length = 0;

  f.editor.change(f.document);
  assert.notEqual(
    f.editor.status(f.document).state,
    "current",
    "change invalidates current status immediately",
  );
  assert.equal(f.timers.size(), 0, "default-off schedules no typing timer");
  f.timers.flush();
  await f.settle();
  assert.equal(f.calls.length, 0);

  f.enabled(true);
  f.editor.change(f.document);
  (f.document as { version: number }).version++;
  f.editor.change(f.document);
  assert.equal(f.timers.size(), 1, "rapid edits coalesce to one timer");
  const launched = f.waitForCheck();
  f.timers.flush();
  await launched;
  assert.equal(f.calls.length, 1);
  assert.equal(f.calls[0].versionAtLaunch, 2);
  assert.equal(f.calls[0].args[0], "check");
});

for (const unavailable of [
  "marker",
  "template alias",
  "closed",
  "setting",
  "root reconfigure",
  "save",
] as const) {
  test(`typing eligibility/lifecycle cancels for ${unavailable}`, async (t) => {
    const f = await fixture(t, unavailable === "template alias");
    if (unavailable === "template alias") {
      // Admit the symlink so EditorIntegration records its canonical template owner.
      await f.editor.check(f.document, true);
      f.calls.length = 0;
    }
    f.enabled(true);
    f.editor.change(f.document);
    if (unavailable === "marker") {
      await rm(join(f.root, ".saltbox-lint"));
      f.editor.configureRoots();
      await f.editor.ready();
    }
    if (unavailable === "closed") {
      (f.document as { isClosed: boolean }).isClosed = true;
      f.editor.close(f.document);
    }
    if (unavailable === "setting") f.enabled(false);
    if (unavailable === "root reconfigure") f.editor.configureRoots();
    if (unavailable === "save") f.editor.saved(f.document);
    if (["marker", "template alias", "setting"].includes(unavailable))
      f.editor.change(f.document);
    f.timers.flush();
    await f.settle();
    assert.equal(f.calls.length, 0);
  });
}
