import assert from "node:assert/strict";
import { test } from "node:test";
import { createHash } from "node:crypto";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import * as paths from "node:path";
import * as filesystem from "node:fs";
import { pathToFileURL } from "node:url";
import type * as vscode from "vscode";
import type { VscodeApi } from "../../src/vscode-runtime.ts";
import { runActiveProject } from "../host/active-project.ts";
import {
  reportStartupFailure,
  startupFailureReport,
  type StartupFailureAdapters,
} from "../host/startup-failure.ts";

function runStartupIdentityAssertions(
  pathModel: { join: typeof join; normalize: (p: string) => string } = paths,
  fsAdapters: Partial<StartupFailureAdapters> = {},
) {
  const translate = (p: string) => p.replaceAll("\\", "/");
  const temporary = pathModel.normalize(
    translate(
      mkdtempSync(translate(join(tmpdir(), "saltbox-startup-report-"))),
    ),
  );
  try {
    const uri = (path: string) => ({
      fsPath: path,
      scheme: "file",
      toString: () => `file://${path}`,
    });
    const roots = ["one", "two"].map((name) => ({
      uri: uri(pathModel.join(temporary, name)),
    }));
    for (const root of roots) {
      mkdirSync(
        translate(pathModel.join(root.uri.fsPath, "roles/example/defaults")),
        {
          recursive: true,
        },
      );
      writeFileSync(
        translate(pathModel.join(root.uri.fsPath, ".saltbox-lint")),
        "",
      );
      writeFileSync(
        translate(
          pathModel.join(root.uri.fsPath, "roles/example/defaults/main.yml"),
        ),
        "private fixture text\n",
      );
    }
    const appRoot = pathModel.join(temporary, "sdk");
    mkdirSync(translate(appRoot));
    writeFileSync(
      translate(pathModel.join(appRoot, "product.json")),
      JSON.stringify({
        commit: "actual shipped SDK commit",
        version: "actual shipped SDK version",
        privateField: "must not report this",
      }),
    );
    const extensionPath = pathModel.join(temporary, "installed");
    mkdirSync(translate(pathModel.join(extensionPath, "dist")), {
      recursive: true,
    });
    writeFileSync(
      translate(pathModel.join(extensionPath, "dist/extension.js")),
      "actual runtime bytes",
    );
    const uris = roots.map((root) =>
      uri(pathModel.join(root.uri.fsPath, "roles/example/defaults/main.yml")),
    );
    const document = {
      uri: uris[1],
      version: 7,
      languageId: "yaml",
      isDirty: true,
      isClosed: false,
    };
    const tab = {
      isActive: true,
      isDirty: true,
      isPinned: false,
      isPreview: false,
    };
    const api = {
      version: "actual public SDK version",
      env: { appRoot, appName: "Actual editor" },
      window: {
        activeTextEditor: { document },
        visibleTextEditors: [{ document }],
        tabGroups: { all: [{ isActive: true, viewColumn: 2, tabs: [tab] }] },
      },
      workspace: {
        textDocuments: [document],
        getConfiguration: (_name: string, scope?: (typeof uris)[0]) => ({
          get: () => (scope?.fsPath === roots[1].uri.fsPath ? false : true),
          inspect: () => ({
            key: "saltboxLint.activeProjectOnly",
            defaultValue: true,
            workspaceFolderValue:
              scope?.fsPath === roots[1].uri.fsPath ? false : undefined,
          }),
        }),
      },
      languages: {
        getDiagnostics: (tested: (typeof uris)[0]) =>
          tested === uris[0]
            ? []
            : [
                { source: "unrelated", code: "ignored" },
                {
                  source: "saltbox-lint",
                  code: { value: "jinja-layout" },
                  severity: 0,
                  range: {
                    start: { line: 1, character: 3 },
                    end: { line: 2, character: 4 },
                  },
                },
              ],
      },
      extensions: {
        getExtension: () => ({
          id: "saltyorg.saltbox-lint",
          extensionPath,
          extensionUri: uri(extensionPath),
          isActive: true,
          packageJSON: {
            version: "test install version",
            main: "./dist/extension.js",
          },
        }),
      },
    };
    const report = startupFailureReport(
      api as unknown as typeof vscode,
      roots as unknown as vscode.WorkspaceFolder[],
      uris as unknown as vscode.Uri[],
      () => uris as unknown as vscode.Uri[],
      pathModel.join(extensionPath, "dist/extension.js"),
      undefined,
      fsAdapters,
    );
    // URI values must be serialized strings rather than SDK objects.
    const expectedDocument = {
      ...document,
      uri: uris[1].toString(),
      scheme: "file",
    };
    assert.deepEqual(report.activeEditor, {
      available: true,
      value: expectedDocument,
    });
    assert.deepEqual(report.loadedDocuments, {
      available: true,
      value: [expectedDocument],
    });
    assert.ok(report.tabGroups.available);
    assert.deepEqual(report.tabGroups.value[0].tabs[0].uris, uris.map(String));
    const first = report.roots[0],
      second = report.roots[1];
    assert.equal(first.uri, roots[0].uri.toString());
    assert.equal(second.testedUri, uris[1].toString());
    assert.deepEqual(first.displayedDiagnostics, {
      available: true,
      value: { count: 0, diagnostics: [] },
    });
    assert.ok(second.displayedDiagnostics.available);
    assert.deepEqual(second.displayedDiagnostics.value, {
      count: 1,
      diagnostics: [
        {
          code: "jinja-layout",
          severity: 0,
          range: {
            start: { line: 1, character: 3 },
            end: { line: 2, character: 4 },
          },
        },
      ],
    });
    assert.ok(second.configuration.available);
    assert.equal(second.configuration.value.workspaceFolderValue, false);
    assert.equal(second.configuration.value.workspaceValue, null);
    assert.equal(second.configuration.value.effective, false);
    const main = first.fixtures.find((file) => file.path === uris[0].fsPath)!;
    assert.equal(
      main.sha256,
      createHash("sha256").update("private fixture text\n").digest("hex"),
    );
    assert.equal(first.fixtures[0].present, true);
    assert.equal(
      first.fixtures.find((file) => file.path.endsWith("README.md"))!.present,
      false,
    );
    assert.ok(report.sdk.available);
    assert.ok(report.sdk.value.product.available);
    assert.equal(
      report.sdk.value.product.value.commit,
      "actual shipped SDK commit",
    );
    assert.ok(report.product.available);
    assert.equal(report.product.value.extensionPath, extensionPath);
    assert.ok("sha256" in report.product.value.runtime);
    assert.equal(
      report.product.value.runtime.sha256,
      createHash("sha256").update("actual runtime bytes").digest("hex"),
    );
    assert.equal(report.product.value.cli.present, false);
    assert.equal(report.process.node, process.versions.node);
    assert.equal(report.process.electron, process.versions.electron ?? null);
    const encoded = JSON.stringify(report);
    assert.ok(!encoded.includes("private fixture text"));
    assert.ok(!encoded.includes("must not report this"));
    assert.ok(!encoded.includes("activeFile"));
    // A failing public query leaves other observations available, not a fake zero count.
    api.languages.getDiagnostics = () => {
      throw new Error("diagnostics unavailable");
    };
    const unavailable = startupFailureReport(
      api as unknown as typeof vscode,
      roots as unknown as vscode.WorkspaceFolder[],
      uris as unknown as vscode.Uri[],
      () => [],
      pathModel.join(extensionPath, "dist/extension.js"),
      undefined,
      fsAdapters,
    );
    assert.deepEqual(unavailable.roots[0].displayedDiagnostics, {
      available: false,
      reason: "diagnostics unavailable",
    });
    assert.ok(unavailable.activeEditor.available);
    rmSync(translate(pathModel.join(appRoot, "product.json")));
    const missingSDK = startupFailureReport(
      api as unknown as typeof vscode,
      roots as unknown as vscode.WorkspaceFolder[],
      uris as unknown as vscode.Uri[],
      () => [],
      pathModel.join(extensionPath, "dist/extension.js"),
      undefined,
      fsAdapters,
    );
    assert.ok(missingSDK.sdk.available);
    assert.equal(missingSDK.sdk.value.version, "actual public SDK version");
    assert.equal(missingSDK.sdk.value.product.available, false);
  } finally {
    rmSync(translate(temporary), { recursive: true, force: true });
  }
}

test("startup failure reports actual public identities without contents or private state", () => {
  runStartupIdentityAssertions();
});

test("failure reporting preserves the original error through collection and logger failures", () => {
  const original = new Error("original startup assertion");
  const output: string[] = [];
  assert.throws(
    () =>
      reportStartupFailure(
        original,
        () => ({ actual: true }),
        (line) => output.push(line),
      ),
    (error) => error === original,
  );
  assert.deepEqual(output, ['ACTIVE_PROJECT_STARTUP_FAILURE {"actual":true}']);
  assert.throws(
    () =>
      reportStartupFailure(
        original,
        () => {
          throw new Error("read failed");
        },
        () => assert.fail("cannot emit failed capture"),
      ),
    (error) => error === original,
  );
  assert.throws(
    () =>
      reportStartupFailure(
        original,
        () => ({ actual: true }),
        () => {
          throw new Error("logger failed");
        },
      ),
    (error) => error === original,
  );
});

test("startup identity assertions retain exact paths under POSIX and Windows separators", () => {
  // Execute the ordinary identity test and real collector with both path
  // contracts on every host. This is a separator model, not a native OS run.
  const translate = (path: string) => path.replaceAll("\\", "/");
  for (const model of [paths.posix, paths.win32]) {
    runStartupIdentityAssertions(model, {
      join: model.join,
      readFileSync: ((path: string, options?: BufferEncoding) =>
        options
          ? readFileSync(translate(path), options)
          : readFileSync(translate(path))) as typeof readFileSync,
    });
  }
});

test("real startup call site collects only on rejection and preserves that failure", async () => {
  const original = new Error("original public query rejection");
  const afterStartup = new Error("stop after successful startup");
  const aggregateCause = (failure: unknown, message: string): unknown => {
    assert.ok(
      failure &&
        typeof failure === "object" &&
        "name" in failure &&
        "message" in failure &&
        "cause" in failure &&
        "errors" in failure,
    );
    assert.equal(failure.name, "AggregateError");
    assert.equal(failure.message, message);
    assert.ok(Array.isArray(failure.errors));
    assert.equal(
      failure.errors.length,
      1,
      "startup failure must not hide a second body or cleanup failure",
    );
    assert.equal(failure.cause, failure.errors[0]);
    return failure.cause;
  };
  for (const outcome of [
    "success",
    "predicate rejection",
    "assertion rejection",
  ]) {
    const owner = mkdtempSync(join(tmpdir(), "saltbox-startup-owner-"));
    let reportedError: unknown;
    let captures = 0;
    let clockReads = 0;
    let controlCleanupCount = 0;
    try {
      const fileUri = (path: string) => ({
        fsPath: path,
        scheme: "file",
        toString: () => pathToFileURL(path).href,
      });
      const roots = ["one", "two"].map((name, index) => {
        const root = join(owner, name);
        const defaults = join(root, "roles/example/defaults");
        mkdirSync(defaults, { recursive: true });
        writeFileSync(join(root, ".saltbox-lint"), "");
        for (const source of [
          "main.yml",
          "closed.yml",
          "related.yml",
          "saved.yml",
        ])
          writeFileSync(join(defaults, source), "---\nvalue: fixture\n");
        return { uri: fileUri(root), name, index };
      });
      const nativeSources = roots.map((root) =>
        filesystem.realpathSync.native(
          join(root.uri.fsPath, "roles/example/defaults/main.yml"),
        ),
      );
      let diagnosticQueryCount = 0;
      const api = {
        workspace: {
          workspaceFolders: roots,
          textDocuments: [],
          getConfiguration: () => ({
            inspect: () => {
              throw afterStartup;
            },
          }),
        },
        Uri: {
          file: fileUri,
          joinPath: (base: ReturnType<typeof fileUri>, ...parts: string[]) =>
            fileUri(join(base.fsPath, ...parts)),
        },
        window: {},
        extensions: { getExtension: () => ({ activate: async () => {} }) },
        languages: {
          createDiagnosticCollection: () => ({
            dispose() {
              controlCleanupCount++;
            },
          }),
          getDiagnostics: (uri?: ReturnType<typeof fileUri>) => {
            if (!uri) return [];
            assert.equal(uri.scheme, "file");
            assert.ok(nativeSources.includes(uri.fsPath));
            assert.equal(uri.toString(), pathToFileURL(uri.fsPath).href);
            diagnosticQueryCount++;
            if (outcome === "predicate rejection") throw original;
            return outcome === "success" ? [{ source: "saltbox-lint" }] : [];
          },
        },
      } as unknown as VscodeApi;
      await assert.rejects(
        runActiveProject(undefined, {
          vscode: api,
          env: { SALTBOX_TEST_WORKSPACE_PATH: owner },
          now: () => (clockReads++ === 0 ? 0 : 10001),
          controllerPath: "actual-test-controller",
          tabUris: () => [],
          reportFailure: (error: unknown, capture: () => unknown) => {
            reportedError = error;
            return reportStartupFailure(error, capture, () => {});
          },
          captureFailure: (() => {
            captures++;
            return {};
          }) as unknown as typeof startupFailureReport,
        }),
        (failure) => {
          const body = aggregateCause(
            failure,
            "Test body or owned resources failed",
          );
          const named = aggregateCause(body, "active-project regressions");
          assert.ok(
            named &&
              typeof named === "object" &&
              "name" in named &&
              "message" in named &&
              "cause" in named,
          );
          assert.equal(
            named.message,
            "Host subcase failed: active-project cohort body/setup",
          );
          assert.equal(named.name, "Error");
          const error = named.cause;
          if (outcome === "success") {
            assert.equal(error, afterStartup);
            assert.equal(reportedError, undefined);
            return true;
          }
          assert.equal(
            error,
            reportedError,
            "the exact reported error must remain the named cause",
          );
          if (outcome === "predicate rejection") {
            assert.equal(error, original);
            return true;
          }
          assert.ok(
            error &&
              typeof error === "object" &&
              "name" in error &&
              "code" in error &&
              "message" in error,
          );
          assert.equal(error.name, "AssertionError");
          assert.equal(error.code, "ERR_ASSERTION");
          assert.match(
            String(error.message),
            /startup without file context shows both cached projects/,
          );
          return true;
        },
      );
      assert.equal(captures, outcome === "success" ? 0 : 1);
      assert.ok(diagnosticQueryCount > 0);
      assert.equal(controlCleanupCount, 1);
      assert.deepEqual(readdirSync(owner).sort(), ["one", "two"]);
    } finally {
      rmSync(owner, { recursive: true, force: true });
    }
  }
});
