import assert from "node:assert/strict";
import { test } from "node:test";
import type { BigIntStats } from "node:fs";
import { mkdtemp, mkdir, realpath, rm, writeFile } from "node:fs/promises";
import { join, win32 } from "node:path";
import { tmpdir } from "node:os";
import { identify, identifyNow } from "../../src/identity.ts";
import {
  observeRootMarker,
  sourceOriginCurrent,
  sourceOriginCurrentNow,
  type OriginFileAdapters,
} from "../../src/observations.ts";

test("native canonical capture and immediate original URI authority use the same Windows identity", async () => {
  const root = "D:\\workspace";
  const filename = win32.join(root, "roles/a/tasks/main.yml");
  const sourceFilename = "d:\\workspace\\roles\\a\\tasks\\main.yml";
  let owner = filename;
  const native = (value: string) => {
    if (win32.resolve(value).toLowerCase() === filename.toLowerCase())
      return owner;
    throw Object.assign(new Error("Source absent"), { code: "ENOENT" });
  };
  // The root's regular marker, as both authority modes read it.
  let markerSize = 0n;
  const marker = (value: string): BigIntStats => {
    if (value !== win32.join(root, ".saltbox-lint"))
      throw Object.assign(new Error("Entry absent"), { code: "ENOENT" });
    return {
      dev: 1n,
      ino: 2n,
      mode: 0o100644n,
      size: markerSize,
      mtimeNs: 3n,
      ctimeNs: 3n,
      isFile: () => true,
      isSymbolicLink: () => false,
    } as unknown as BigIntStats;
  };
  const adapters: OriginFileAdapters = {
    path: win32,
    realpath: async (value: string) => native(value),
    realpathSyncNative: native,
    lstat: async (value: string) => marker(value),
    lstatSync: marker,
  };
  const origin = {
    root,
    filename,
    path: "roles/a/tasks/main.yml",
    sourceFilename,
    markerFingerprint: "1:2:33188:0:3:3",
  };
  assert.equal(await sourceOriginCurrent(origin, adapters), true);
  assert.equal(sourceOriginCurrentNow(origin, adapters), true);
  markerSize = 3n;
  assert.equal(await sourceOriginCurrent(origin, adapters), false);
  assert.equal(sourceOriginCurrentNow(origin, adapters), false);
  markerSize = 0n;
  owner = win32.join(root, "roles/a/templates/main.yml");
  assert.equal(await sourceOriginCurrent(origin, adapters), false);
  assert.equal(sourceOriginCurrentNow(origin, adapters), false);
});

test("native disk identity survives URI drive spelling in both authority modes", async () => {
  const root = await realpath(await mkdtemp(join(tmpdir(), "saltbox-id-")));
  try {
    await writeFile(join(root, ".saltbox-lint"), "");
    const tasks = join(root, "roles", "a", "tasks");
    await mkdir(tasks, { recursive: true });
    const filename = join(tasks, "main.yml");
    await writeFile(filename, "---\n");
    const alternate = /^[A-Z]:/.test(filename)
      ? filename[0].toLowerCase() + filename.slice(1)
      : filename;
    const identity = await identify(root, alternate);
    assert.deepEqual(identifyNow(root, alternate), identity);
    const origin = {
      ...identity,
      sourceFilename: alternate,
      markerFingerprint: (await observeRootMarker(root))!,
    };
    assert.equal(await sourceOriginCurrent(origin), true);
    assert.equal(sourceOriginCurrentNow(origin), true);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
