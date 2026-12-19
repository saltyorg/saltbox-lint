import {
  lstat,
  mkdir,
  mkdtemp,
  realpath,
  writeFile,
  rm,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import assert from "node:assert/strict";
import { test } from "node:test";
import type * as vscode from "vscode";
import { EditorIntegration } from "../../src/editor.ts";
import { MarkedRoots } from "../../src/roots.ts";
import type { VscodeApi } from "../../src/vscode-runtime.ts";
import { cleanupDependencies } from "../support/dependency-cleanup.ts";
import { createVscodeHostDouble, mockUri } from "../support/vscode-double.ts";

test("opening a document owns background rejection without delaying admission", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "saltbox-bg-open-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const root = await realpath(directory);
  await writeFile(join(root, ".saltbox-lint"), "");
  const docPath = join(root, "main.yml");
  await writeFile(docPath, "a: 1\n");
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const document = {
    uri: mockUri(docPath),
    languageId: "yaml",
    version: 1,
    isClosed: false,
    isDirty: false,
    getText: () => "a: 1\n",
  } as unknown as vscode.TextDocument;
  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [document],
  });
  t.after(() => host.dispose());

  const original = new Error("readiness rejected");
  const entered = Promise.withResolvers<void>();
  const gate = Promise.withResolvers<void>();
  let watcherCount = 0;
  host.raw.workspace.createFileSystemWatcher = () => {
    if (++watcherCount === 2) throw original;
    return {
      dispose() {},
      onDidCreate: () => ({ dispose() {} }),
      onDidChange: () => ({ dispose() {} }),
      onDidDelete: () => ({ dispose() {} }),
    };
  };
  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    roots: {
      lstat: ((...args: Parameters<typeof lstat>) => {
        entered.resolve();
        return gate.promise.then(() => lstat(...args));
      }) as typeof lstat,
    },
  });
  let eligibilityEvents = 0;
  const sub = editor.onDidChangeEligibility(() => {
    eligibilityEvents++;
  });
  try {
    await entered.promise;
    // Close first so open() must clear closedTabs and emit eligibility.
    editor.close(document);
    const beforeOpen = eligibilityEvents;
    assert.equal(editor.open(document), undefined);
    assert.equal(
      eligibilityEvents,
      beforeOpen + 1,
      "opening a document emits eligibility synchronously without waiting for readiness",
    );
    assert.equal(host.outputLines.length, 0);
    gate.resolve();
    await editor.join().catch(() => undefined);
    assert.ok(
      host.outputLines.includes(original.message),
      "background rejection from open() is reported to output rather than escaping",
    );
  } finally {
    sub.dispose();
    gate.resolve();
    editor.dispose();
    await editor.join().catch(() => undefined);
  }
});

test("startup background check preserves check-only admission and reports rejection", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "saltbox-bg-startup-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const root = await realpath(directory);
  await writeFile(join(root, ".saltbox-lint"), "");
  const docPath = join(root, "main.yml");
  await writeFile(docPath, "a: 1\n");
  const folder = {
    uri: mockUri(root),
    name: "root",
    index: 0,
  } as vscode.WorkspaceFolder;
  const document = {
    uri: mockUri(docPath),
    languageId: "yaml",
    version: 1,
    isClosed: false,
    isDirty: false,
    getText: () => "a: 1\n",
  } as unknown as vscode.TextDocument;
  const host = createVscodeHostDouble({
    folders: [folder],
    documents: [document],
  });
  t.after(() => host.dispose());

  const original = new Error("initial check rejected");
  const entered = Promise.withResolvers<void>();
  const gate = Promise.withResolvers<void>();
  let watcherCount = 0;
  host.raw.workspace.createFileSystemWatcher = () => {
    if (++watcherCount === 2) throw original;
    return {
      dispose() {},
      onDidCreate: () => ({ dispose() {} }),
      onDidChange: () => ({ dispose() {} }),
      onDidDelete: () => ({ dispose() {} }),
    };
  };
  const editor = new EditorIntegration("fixture-cli", {
    vscode: host.api,
    roots: {
      lstat: ((...args: Parameters<typeof lstat>) => {
        entered.resolve();
        return gate.promise.then(() => lstat(...args));
      }) as typeof lstat,
    },
  });
  let eligibilityEvents = 0;
  const sub = editor.onDidChangeEligibility(() => {
    eligibilityEvents++;
  });
  try {
    await entered.promise;
    const beforeCheck = eligibilityEvents;
    assert.equal(editor.checkBackground(document), undefined);
    assert.equal(
      eligibilityEvents,
      beforeCheck,
      "startup checkBackground preserves check-only entry without firing tab-open eligibility",
    );
    gate.resolve();
    await editor.join().catch(() => undefined);
    assert.ok(
      host.outputLines.includes(original.message),
      "startup background check reports rejection through editor error handling",
    );
  } finally {
    sub.dispose();
    gate.resolve();
    editor.dispose();
    await editor.join().catch(() => undefined);
  }
});

test("event probe reports failure while readiness retains the original rejection", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "saltbox-root-readiness-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const root = await realpath(directory);
  await writeFile(join(root, ".saltbox-lint"), "");
  const original = new Error("canonical watcher registration failed");
  const disposable = { dispose() {} };
  const watcher = {
    ...disposable,
    onDidCreate: () => disposable,
    onDidChange: () => disposable,
    onDidDelete: () => disposable,
  };
  let registrations = 0;
  const api = {
    EventEmitter: class {
      event = () => disposable;
      fire() {}
      dispose() {}
    },
    RelativePattern: class {},
    Disposable: { from: () => disposable },
    Uri: { file: (path: string) => ({ fsPath: path }) },
    workspace: {
      workspaceFolders: [
        {
          uri: { scheme: "file", fsPath: root, toString: () => "root" },
        },
      ],
      getConfiguration: () => ({ get: () => "" }),
      createFileSystemWatcher: () => {
        if (++registrations > 1) throw original;
        return watcher;
      },
    },
  } as unknown as VscodeApi;
  const reported: unknown[] = [];
  const roots = new MarkedRoots((error) => reported.push(error), {
    vscode: api,
  });
  try {
    roots.configure();
    await assert.rejects(roots.ready(), (error) => error === original);
    assert.deepEqual(reported, [original]);
    // Reporting did not replace root.ready with a resolved catch result.
    await assert.rejects(roots.ready(), (error) => error === original);
  } finally {
    roots.dispose();
    await roots.join().catch(() => undefined);
  }
});

for (const replaceOwner of [false, true]) {
  test(`root readiness joins a replacement ${replaceOwner ? "owner" : "probe"} when older work is pending`, async (t) => {
    const directory = await mkdtemp(join(tmpdir(), "saltbox-root-overlap-"));
    t.after(() => rm(directory, { recursive: true, force: true }));
    const root = await realpath(directory);
    await writeFile(join(root, ".saltbox-lint"), "");
    const replacement = join(root, "replacement");
    await mkdir(replacement);
    await writeFile(join(replacement, ".saltbox-lint"), "");
    let configuredRoot = "";
    const gates = [
      Promise.withResolvers<void>(),
      Promise.withResolvers<void>(),
    ];
    const entered = [
      Promise.withResolvers<void>(),
      Promise.withResolvers<void>(),
    ];
    const disposable = { dispose() {} };
    let changed = () => {};
    let watched = false;
    let held = false;
    let reads = 0;
    const api = {
      EventEmitter: class {
        event = () => disposable;
        fire() {}
        dispose() {}
      },
      RelativePattern: class {},
      Disposable: { from: () => disposable },
      Uri: { file: (path: string) => ({ fsPath: path }) },
      workspace: {
        workspaceFolders: [
          { uri: { scheme: "file", fsPath: root, toString: () => "root" } },
        ],
        getConfiguration: () => ({ get: () => configuredRoot }),
        createFileSystemWatcher: () => {
          const marker = !watched;
          watched = true;
          return {
            ...disposable,
            onDidCreate: () => disposable,
            onDidChange: () => disposable,
            onDidDelete: (listener: () => void) => {
              if (marker) changed = listener;
              return disposable;
            },
          };
        },
      },
    } as unknown as VscodeApi;
    const roots = new MarkedRoots(undefined, {
      vscode: api,
      lstat: (async (...args: Parameters<typeof lstat>) => {
        const stat = await lstat(...args);
        if (held) {
          const index = reads++;
          assert.ok(index < gates.length, "only the two controlled probes run");
          entered[index].resolve();
          await gates[index].promise;
        }
        return stat;
      }) as typeof lstat,
    });
    let pending: Promise<void> | undefined;
    let settled = false;
    const admitted = (entered: Promise<void>) =>
      Promise.race([
        entered,
        roots.ready().then(() => {
          assert.fail(
            "marker event settled without admitting its controlled probe",
          );
        }),
      ]);
    try {
      roots.configure();
      await roots.ready();
      assert.equal(roots.get("root"), root);
      held = true;
      // A verified unchanged marker ignores delayed watcher echoes. Start the
      // overlapping probes from a real metadata change to the current marker.
      await writeFile(join(root, ".saltbox-lint"), "{}\n");
      changed();
      await admitted(entered[0].promise);
      pending = roots.ready().then(() => {
        settled = true;
      });
      if (replaceOwner) {
        configuredRoot = "replacement";
        roots.configure();
      } else changed();
      await admitted(entered[1].promise);
      gates[0].resolve();
      await new Promise<void>((resolve) => setImmediate(resolve));
      assert.equal(roots.get("root"), undefined);
      assert.equal(
        settled,
        false,
        "superseded probe completion cannot establish current root readiness",
      );
      gates[1].resolve();
      await pending;
      assert.equal(roots.get("root"), replaceOwner ? replacement : root);
    } finally {
      for (const gate of gates) gate.resolve();
      await pending;
      roots.dispose();
      await roots.join();
    }
  });
}

test("admission cleanup cancels its owner and joins the complete check before removing its gate", async () => {
  let release!: () => void;
  let drain!: () => void;
  let canceled!: () => void;
  const cancellation = new Promise<void>((resolve) => {
    canceled = resolve;
  });
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const joined = new Promise<void>((resolve) => {
    drain = resolve;
  });
  let completed = false;
  let removed = false;
  const removedPaths: string[] = [];
  let disposed = false;
  let observerDisposed = false;
  let aliasRefreshDisposed = false;
  const operation = (async () => {
    await gate;
    await joined;
    completed = true;
  })();
  const result = cleanupDependencies({
    observers: [
      {
        dispose: () => {
          aliasRefreshDisposed = true;
        },
      },
      {
        dispose: () => {
          observerDisposed = true;
        },
      },
    ],
    owner: {
      dispose: () => {
        assert.equal(aliasRefreshDisposed, true);
        disposed = true;
        release();
        canceled();
      },
    },
    admission: Promise.allSettled([operation]),
    afterDisposal: async () => {},
    subscriptions: [],
    releaseAliases: async () => {
      assert.equal(completed, true);
      assert.equal(disposed, true);
      removedPaths.push("owned-alias-directory");
      removed = true;
    },
    restoreEnvironment() {},
    releaseFiles: async () => {
      assert.equal(completed, true);
      assert.equal(disposed, true);
      removedPaths.push("owned-gate-directory");
      removed = true;
    },
  });
  try {
    await cancellation;
    assert.equal(
      disposed,
      true,
      "cancellation must happen before waiting for the check",
    );
    await gate;
    assert.equal(
      completed,
      false,
      "canceled subprocess is not the complete editor operation",
    );
    assert.equal(removed, false);
  } finally {
    drain();
    await result;
    await operation;
  }
  assert.equal(completed, true);
  assert.equal(removed, true);
  assert.deepEqual(removedPaths, [
    "owned-alias-directory",
    "owned-gate-directory",
  ]);
  assert.equal(observerDisposed, true);
  assert.equal(aliasRefreshDisposed, true);
});

test("disposing before root readiness joins its original probe and seals later configuration", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "saltbox-root-cancellation-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const root = await realpath(directory);
  await writeFile(join(root, ".saltbox-lint"), "");
  const entered = Promise.withResolvers<void>(),
    release = Promise.withResolvers<void>();
  let probes = 0,
    watchers = 0;
  const disposable = { dispose() {} };
  const watcher = {
    ...disposable,
    onDidCreate: () => disposable,
    onDidChange: () => disposable,
    onDidDelete: () => disposable,
  };
  const api = {
    EventEmitter: class {
      event = () => disposable;
      fire() {}
      dispose() {}
    },
    RelativePattern: class {},
    Disposable: { from: () => disposable },
    Uri: { file: (path: string) => ({ fsPath: path }) },
    workspace: {
      workspaceFolders: [
        { uri: { scheme: "file", fsPath: root, toString: () => "root" } },
      ],
      getConfiguration: () => ({ get: () => "" }),
      createFileSystemWatcher: () => {
        watchers++;
        return watcher;
      },
    },
  } as unknown as VscodeApi;
  const roots = new MarkedRoots(() => {}, {
    vscode: api,
    lstat: (async (...args: Parameters<typeof lstat>) => {
      probes++;
      entered.resolve();
      await release.promise;
      return lstat(...args);
    }) as typeof lstat,
  });
  roots.configure();
  await entered.promise;
  roots.dispose();
  let joined = false;
  const pending = roots.join().then(() => {
    joined = true;
  });
  try {
    await new Promise<void>((resolve) => setImmediate(resolve));
    assert.equal(
      joined,
      false,
      "clearing configured roots cannot discard the original filesystem promise",
    );
    roots.configure();
    await roots.refresh();
    assert.equal(probes, 1);
    assert.equal(watchers, 1);
  } finally {
    release.resolve();
    await pending;
  }
  assert.equal(joined, true);
});
