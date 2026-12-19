import assert from "node:assert/strict";
import { test } from "node:test";
import {
  mkdtemp,
  realpath,
  rm,
  mkdir,
  writeFile,
  symlink,
  rename,
  readFile,
} from "node:fs/promises";
import { unlinkSync, symlinkSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { hash } from "../../src/protocol.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

function deferred<T = void>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

for (const mode of [
  "unchanged",
  "unchanged canonical",
  "retargeted",
  "missing",
  "escaped",
  "retargeted during read",
  "changed canonical bytes",
  "changed canonical inode",
] as const) {
  test(`source event ${mode} preserves only unchanged canonical observations`, async () => {
    const root = await realpath(
      await mkdtemp(join(tmpdir(), "saltbox-alias-events-")),
    );
    const source = "roles/example/tasks/main.yml";
    const filename = join(root, source);
    const alternate = join(root, "other.yml");
    const alias = join(root, "alias.yml");
    const external = join(
      root,
      "..",
      "escaped-" + root.split(/[\\/]/).at(-1) + ".yml",
    );
    const text = "[]\n";
    let editor: EditorIntegration | undefined;
    const folder = {
      uri: mockUri(root),
      name: "root",
      index: 0,
    } as vscode.WorkspaceFolder;
    const aliasDoc = {
      uri: mockUri(alias),
      languageId: "yaml",
      version: 1,
      isClosed: false,
      isDirty: false,
      getText: () => text,
    } as unknown as vscode.TextDocument;
    const host = createVscodeHostDouble({
      folders: [folder],
      documents: [aliasDoc],
    });
    const holdCheck = deferred<void>();
    const checkEntered = deferred<void>();
    const holdQuery = deferred<void>();
    const queryEntered = deferred<void>();
    try {
      await writeFile(join(root, ".saltbox-lint"), "");
      await mkdir(join(root, "roles/example/tasks"), { recursive: true });
      await writeFile(filename, text);
      await writeFile(alternate, "- debug: {}\n");
      await symlink(filename, alias, "file");

      let retargeted = false;
      let checkCalls = 0;
      let lintAborted = false;
      let queryAborted = false;
      const scheduledTimers: (() => void)[] = [];
      const contextFiles = {
        readFile: async (target: string) => {
          const bytes = await readFile(target);
          if (mode === "retargeted during read" && !retargeted) {
            retargeted = true;
            unlinkSync(alias);
            symlinkSync(alternate, alias, "file");
          }
          return bytes;
        },
      };
      const checkWire = JSON.stringify({
        schema_version: 2,
        diagnostics: [],
        fixes: [],
        analysis: {
          schema_version: 1,
          root,
          generation: hash("generation"),
          complete: true,
          sources: [
            {
              path: source,
              source_sha256: hash(text),
              files: [{ path: source, state: "read", sha256: hash(text) }],
              identity: [],
              discovery: [],
              directories: [],
            },
          ],
        },
      });
      editor = new EditorIntegration("fixture-cli", {
        vscode: host.api,
        contextFiles,
        schedule: (fn) => {
          scheduledTimers.push(fn);
          return () => {};
        },
        runProcess: async (request, signal) => {
          if (request.args[0] === "--version") return "0.0.0-test";
          if (request.args[0] === "rules")
            return JSON.stringify({ schema_version: 1, rules: [] });
          if (request.args[0] === "query") {
            queryEntered.resolve();
            signal?.addEventListener(
              "abort",
              () => {
                queryAborted = true;
                holdQuery.resolve();
              },
              { once: true },
            );
            await holdQuery.promise;
            throw new Error("Canceled");
          }
          checkCalls++;
          if (checkCalls === 1) return checkWire;
          checkEntered.resolve();
          signal?.addEventListener(
            "abort",
            () => {
              lintAborted = true;
              holdCheck.resolve();
            },
            { once: true },
          );
          await holdCheck.promise;
          return checkWire;
        },
      });
      await editor.ready();
      // Establish real source ownership and canonical dependency observations.
      await editor.check(aliasDoc, true);
      assert.equal(editor.status(aliasDoc).state, "current");

      // Admit one pending lint check and one pending navigation query so the
      // context event's exact cancellation and query revocation are observable.
      const pendingCheck = editor.check(aliasDoc, true);
      const pendingQuery = editor.navigation.definition(
        aliasDoc,
        { line: 0, character: 0 } as vscode.Position,
        {
          isCancellationRequested: false,
          onCancellationRequested: () => ({ dispose() {} }),
        },
      );
      await Promise.all([checkEntered.promise, queryEntered.promise]);

      if (mode === "retargeted") {
        unlinkSync(alias);
        symlinkSync(alternate, alias, "file");
      }
      if (mode === "missing") unlinkSync(alias);
      if (mode === "escaped") {
        await writeFile(external, "outside root\n");
        unlinkSync(alias);
        symlinkSync(external, alias, "file");
      }
      if (mode === "changed canonical inode") {
        await writeFile(filename + ".tmp", text);
        await rename(filename + ".tmp", filename);
      }
      if (mode === "changed canonical bytes")
        await writeFile(filename, "- debug: {}\n");

      editor.removeFile(
        mockUri(mode === "unchanged canonical" ? filename : alias),
      );
      await editor.settleContext();

      if (mode === "unchanged" || mode === "unchanged canonical") {
        assert.equal(
          lintAborted,
          false,
          "unchanged alias keeps pending canonical work",
        );
        assert.equal(
          queryAborted,
          false,
          "unchanged alias does not revoke active queries",
        );
        holdCheck.resolve();
        await pendingCheck;
        assert.equal(
          editor.status(aliasDoc).state,
          "current",
          "unchanged alias keeps canonical dependency revision",
        );
      } else {
        assert.equal(
          lintAborted,
          true,
          "changed/invalidated alias cancels pending canonical work",
        );
        assert.equal(
          queryAborted,
          true,
          "changed/invalidated alias revokes active queries",
        );
        holdCheck.resolve();
        await pendingCheck;
        if (mode === "retargeted during read") assert.equal(retargeted, true);
      }
      holdQuery.resolve();
      await Promise.allSettled([pendingCheck, pendingQuery]);
    } finally {
      holdCheck.resolve();
      holdQuery.resolve();
      editor?.dispose();
      await editor?.join().catch(() => undefined);
      host.dispose();
      await rm(external, { force: true });
      await rm(root, { recursive: true, force: true });
    }
  });
}
