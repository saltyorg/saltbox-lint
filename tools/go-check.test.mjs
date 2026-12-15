// @ts-check
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import {
  maintainedModules,
  packageOptions,
  packages,
  selectPackages,
  sourceFiles,
} from "./go-source.mjs";

const discovered = [".", "./cmd", "./internal/annregex", "./lint", "./report"];

test("package options lead the command and split the package list", () => {
  assert.deepEqual(packageOptions(["go", "test", "-race"]), {
    options: { only: [], except: [] },
    rest: ["go", "test", "-race"],
  });
  const { options, rest } = packageOptions([
    "--only=./lint,./report",
    "--only=./cmd",
    "go",
    "test",
    "--only=./not-an-option",
  ]);
  assert.deepEqual(options, {
    only: ["./lint", "./report", "./cmd"],
    except: [],
  });
  assert.deepEqual(rest, ["go", "test", "--only=./not-an-option"]);
  assert.deepEqual(selectPackages(discovered, options), [
    "./cmd",
    "./lint",
    "./report",
  ]);
  assert.deepEqual(
    selectPackages(discovered, packageOptions(["--except=./lint"]).options),
    [".", "./cmd", "./internal/annregex", "./report"],
  );
  assert.deepEqual(
    selectPackages(discovered, packageOptions([]).options),
    discovered,
  );
});

test("package options refuse splits that would lose or double packages", () => {
  assert.throws(
    () => packageOptions(["--only=./lint", "--except=./cmd", "go"]),
    /--only or --except, not both/,
  );
  assert.throws(() => packageOptions(["--only=./lint,", "go"]), /Empty/);
  assert.throws(
    () =>
      selectPackages(discovered, { only: ["./lint", "./gone"], except: [] }),
    /Unknown project Go packages: \.\/gone/,
  );
  assert.throws(
    () => selectPackages(discovered, { only: [], except: ["./gone"] }),
    /Unknown project Go packages: \.\/gone/,
  );
  assert.throws(
    () => selectPackages(["./lint"], { only: [], except: ["./lint"] }),
    /No project Go packages selected/,
  );
});

// CI may split the race tests over several steps, but together they run
// every package the unfiltered local gate runs, each exactly once.
test("CI race steps run every project package once and the gate runs all", async () => {
  const workflow = readFileSync(".github/workflows/ci.yml", "utf8");
  const steps = [
    ...workflow.matchAll(
      /node tools\/go-check\.mjs ((?:--\S+ )*)go test -race/g,
    ),
  ].map((match) => packageOptions(match[1].trim().split(" ").filter(Boolean)));
  assert.ok(steps.length >= 1, "no race step in ci.yml");
  const files = await sourceFiles(undefined);
  const all = await packages(files, undefined);
  const runs = new Map(all.map((name) => [name, 0]));
  for (const { options } of steps)
    for (const name of selectPackages(all, options))
      runs.set(name, (runs.get(name) ?? 0) + 1);
  assert.deepEqual(
    [...runs].filter(([, count]) => count !== 1),
    [],
    "packages not run exactly once by CI's race steps",
  );
  if (maintainedModules(files).length)
    assert.equal(
      steps.filter(({ options }) => !options.only.length).length,
      1,
      "maintained modules must run in exactly one race step",
    );
  const makefile = readFileSync("Makefile", "utf8");
  assert.match(makefile, /^\tnode tools\/go-check\.mjs go test -race$/m);
  assert.doesNotMatch(makefile, /go-check\.mjs --(only|except)=/);
});
