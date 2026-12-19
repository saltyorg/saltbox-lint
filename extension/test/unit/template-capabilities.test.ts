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
import { test } from "node:test";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { isEligibleSource, isTemplateSource } from "../../src/source-policy.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

for (const native of ["posix", "windows"] as const) {
  test(`${native} canonical template capabilities preserve identity and block direct writes`, () => {
    for (const scenario of [
      "regular",
      "narrow",
      "alias",
      "yaml",
      "narrow yaml",
    ] as const) {
      const fullRoot = native === "windows" ? "C:\\workspace" : "/workspace";
      const physical = (relative: string) =>
        `${fullRoot}${native === "windows" ? "\\" : "/"}${native === "windows" ? relative.replaceAll("/", "\\") : relative}`;
      const template = !scenario.includes("yaml");
      const narrowed =
        scenario === "narrow" ||
        scenario === "alias" ||
        scenario === "narrow yaml";
      const relative = template
        ? "roles/a/templates/config.yaml"
        : "roles/a/defaults/main.yml";
      const root = narrowed
        ? physical(template ? "roles/a/templates" : "roles/a/defaults")
        : fullRoot;
      const filename = physical(relative);
      const sourcePath = narrowed
        ? relative.slice(relative.lastIndexOf("/") + 1)
        : relative;
      const uriPath =
        scenario === "alias"
          ? "/workspace/readonly-alias/config.yaml"
          : `/workspace/${relative}`;
      const identity = Object.freeze({ root, filename, path: sourcePath });
      const before = JSON.stringify(identity);
      assert.equal(
        isEligibleSource({
          disposed: false,
          trusted: true,
          closedTab: false,
          hasMarkedRoot: true,
          document: {
            scheme: "file",
            path: uriPath,
            languageId: "yaml",
            isClosed: false,
          },
          owner: identity,
        }),
        true,
        scenario,
      );
      assert.equal(isTemplateSource(uriPath, identity), template, scenario);
      assert.equal(
        JSON.stringify(identity),
        before,
        "classification preserves canonical filename, source path and root",
      );
    }
  });
}

test("real EditorIntegration blocks format and fixAll on regular, narrow and aliased templates without spawning processes", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "saltbox-template-caps-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const root = await realpath(dir);
  await mkdir(join(root, "roles/a/templates"), { recursive: true });
  await mkdir(join(root, "roles/a/defaults"), { recursive: true });
  await mkdir(join(root, "readonly-alias"), { recursive: true });
  await writeFile(join(root, ".saltbox-lint"), "");
  await writeFile(join(root, "roles/a/templates/.saltbox-lint"), "");
  await writeFile(join(root, "roles/a/defaults/.saltbox-lint"), "");
  const templateFile = join(root, "roles/a/templates/config.yaml");
  const yamlFile = join(root, "roles/a/defaults/main.yml");
  const aliasFile = join(root, "readonly-alias/config.yaml");
  await writeFile(templateFile, "{{ value }}\n");
  await writeFile(yamlFile, "value: 1\n");
  await symlink(templateFile, aliasFile, "file");

  for (const scenario of [
    "regular",
    "narrow",
    "alias",
    "yaml",
    "narrow yaml",
  ] as const) {
    const template = !scenario.includes("yaml");
    const narrowed =
      scenario === "narrow" ||
      scenario === "alias" ||
      scenario === "narrow yaml";
    const activeRoot = narrowed
      ? join(root, template ? "roles/a/templates" : "roles/a/defaults")
      : root;
    const docPath =
      scenario === "alias" ? aliasFile : template ? templateFile : yamlFile;
    const doc = {
      uri: mockUri(docPath),
      languageId: "yaml",
      isClosed: false,
      isDirty: false,
      version: 1,
      getText: () => (template ? "{{ value }}\n" : "value: 1\n"),
    } as unknown as vscode.TextDocument;
    const folder = {
      uri: mockUri(root),
      name: "root",
      index: 0,
    } as vscode.WorkspaceFolder;
    const host = createVscodeHostDouble({
      folders: [folder],
      documents: [doc],
      settings: {
        root:
          activeRoot === root
            ? ""
            : template
              ? "roles/a/templates"
              : "roles/a/defaults",
      },
    });
    let processCalls = 0;
    const editor = new EditorIntegration("fixture-cli", {
      vscode: host.api,
      runProcess: async () => {
        processCalls++;
        throw new Error("read-only capability reached disk or subprocess work");
      },
    });
    try {
      await editor.ready();
      // Admit the document so EditorIntegration records its canonical source owner.
      await editor.check(doc, false);
      processCalls = 0;
      assert.equal(editor.providerDocuments().includes(doc), true, scenario);
      assert.equal(editor.isTemplate(doc), template, scenario);
      assert.equal(editor.writable(doc), !template, scenario);
      if (template) {
        for (const mode of ["canonical", "lint-fixes"] as const)
          assert.equal((await editor.format(doc, mode)).length, 0, scenario);
        await editor.fixAll(doc.uri);
        assert.equal(
          processCalls,
          0,
          "direct write guards run before source reads or process work",
        );
      }
    } finally {
      editor.dispose();
      await editor.join().catch(() => undefined);
      host.dispose();
    }
  }
});
