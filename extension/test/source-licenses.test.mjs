// @ts-check
import assert from "node:assert/strict";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { root } from "../scripts/release-inputs.mjs";
import {
  annregexLicenses,
  collectLicenses,
  filesIn,
} from "../scripts/source.mjs";

// The release's licenses/ directory carries the license texts of what the
// CLI embeds. The exported source tree, extracted Oniguruma and Go root are
// owned fixtures; the committed license texts are the repository's own.
test("release licenses include the annregex module's Rust crates and every other notice", (t) => {
  const work = mkdtempSync(join(tmpdir(), "saltbox-source-licenses-"));
  t.after(() => rmSync(work, { recursive: true, force: true }));
  /**
   * @param {string} path
   * @param {string} text
   */
  const write = (path, text) => {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, text);
  };
  const tree = join(work, "tree");
  const deps = join(work, "deps");
  const goroot = join(work, "goroot");
  const licenses = join(work, "licenses");
  write(join(tree, "vendor/example.com/module/LICENSE"), "module license\n");
  write(join(tree, "vendor/example.com/module/code.go"), "package module\n");
  write(join(deps, "onig-6.9.10/COPYING"), "oniguruma copying\n");
  write(join(goroot, "LICENSE"), "go license\n");

  collectLicenses({ tree, deps, goroot, licenses });

  const regex = filesIn(join(root, annregexLicenses));
  for (const crate of [
    "regex-1.",
    "regex-syntax-",
    "regex-automata-",
    "aho-corasick-",
    "memchr-",
    "pulldown-cmark-",
    "unicase-",
    "bitflags-",
    "anstyle-parse-",
    "utf8parse-",
    "rust-std-",
  ])
    assert.ok(
      regex.some((name) => name.startsWith(crate)),
      `${crate}* is committed with annregex.wasm: ${regex.join(", ")}`,
    );
  /** @type {Record<string, string>} */
  const expected = {
    "go/example.com/module/LICENSE": "module license\n",
    "oniguruma-COPYING": "oniguruma copying\n",
    "go-toolchain-LICENSE": "go license\n",
  };
  for (const name of regex)
    expected[`annregex/${name}`] = readFileSync(
      join(root, annregexLicenses, name),
      "utf8",
    );
  for (const name of ["LICENSE", "THIRD-PARTY-NOTICE"])
    expected[`nuri/${name}`] = readFileSync(
      join(root, "third_party/nuri", name),
      "utf8",
    );
  for (const name of ["LICENSE", "THIRD-PARTY-NOTICE", "provenance.lock.json"])
    expected[`go-yaml/${name}`] = readFileSync(
      join(root, "third_party/go-yaml", name),
      "utf8",
    );
  for (const name of filesIn(join(root, "highlight/assets/licenses")))
    expected[`assets/${name}`] = readFileSync(
      join(root, "highlight/assets/licenses", name),
      "utf8",
    );
  assert.deepEqual(
    filesIn(licenses).map((path) => path.replaceAll("\\", "/")),
    Object.keys(expected).sort(),
  );
  for (const [name, text] of Object.entries(expected))
    assert.equal(readFileSync(join(licenses, name), "utf8"), text, name);
  assert.equal(
    existsSync(join(licenses, "go/example.com/module/code.go")),
    false,
  );
});
