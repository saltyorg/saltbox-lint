import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { test } from "node:test";
import {
  ProtocolError,
  SnapshotIndex,
  editorText,
  parseFormat,
  parseCheck,
} from "../../src/protocol.ts";

const source = "a: 😀é\r\nx:  1\r\n";
const edit = {
  range: { start: { line: 2, column: 4 }, end: { line: 2, column: 5 } },
  span: { start: 14, end: 15 },
  text: "",
};
function format(overrides = {}) {
  return JSON.stringify({
    schema_version: 1,
    path: "roles/a/defaults/main.yml",
    source_sha256: createHash("sha256").update(source).digest("hex"),
    status: "ready",
    edits: [edit],
    ...overrides,
  });
}

test("code-point coordinates become UTF16 positions including CRLF and EOF", () => {
  const index = new SnapshotIndex(source);
  assert.deepEqual(index.position({ line: 1, column: 5 }), {
    line: 0,
    character: 5,
  });
  assert.deepEqual(index.position({ line: 3, column: 1 }), {
    line: 2,
    character: 0,
  });
});
test("saved UTF-8 BOM is encoding metadata for editor text and coordinates", () => {
  const bom = Buffer.from([0xef, 0xbb, 0xbf]);
  const body = "é_port: 1\n";
  const saved = Buffer.concat([bom, Buffer.from(body)]);
  assert.equal(editorText(saved), body);
  assert.equal(editorText(Buffer.from(body)), body);
  // VS Code strips exactly one BOM; a second one is document content.
  assert.equal(editorText(Buffer.concat([bom, saved])), "﻿" + body);
  const index = new SnapshotIndex(saved.toString("utf8"), {
    savedBytes: true,
  });
  // CLI column 3 / byte 5 is "_" after the BOM and two-byte "é".
  assert.deepEqual(
    index.range(
      { start: { line: 1, column: 3 }, end: { line: 1, column: 8 } },
      { start: 5, end: 10 },
    ),
    { start: { line: 0, character: 1 }, end: { line: 0, character: 6 } },
  );
  // The BOM itself and the first editor character share character zero.
  assert.deepEqual(index.span({ start: 0, end: 3 }), {
    start: { line: 0, character: 0 },
    end: { line: 0, character: 0 },
  });
  assert.equal(index.byteLength, saved.byteLength);
  // Unmarked text keeps a leading U+FEFF as an ordinary editor character.
  assert.deepEqual(
    new SnapshotIndex("﻿" + body).position({ line: 1, column: 2 }),
    { line: 0, character: 1 },
  );
});

test("verified format plans retain small edits at exact UTF8 boundaries", () => {
  assert.deepEqual(parseFormat(format(), "roles/a/defaults/main.yml", source), {
    status: "ready",
    edits: [
      {
        start: { line: 1, character: 3 },
        end: { line: 1, character: 4 },
        text: "",
      },
    ],
  });
});
test("format rejects stale hash, wrong identity, malformed state and conflicts", () => {
  for (const overrides of [
    { source_sha256: "0".repeat(64) },
    { path: "../main.yml" },
    { status: "skipped" },
    { status: "unchanged" },
    { edits: [edit, edit] },
    { edits: [{ ...edit, span: { start: 5, end: 6 } }] },
    {
      edits: [
        {
          ...edit,
          range: { start: { line: 1, column: 1 }, end: { line: 1, column: 2 } },
        },
      ],
    },
  ]) {
    assert.throws(() =>
      parseFormat(format(overrides), "roles/a/defaults/main.yml", source),
    );
  }
});
test("shared fix references cannot be dangling or target a different file", () => {
  const diagnostic = {
    path: "a.yml",
    rule_id: "spacing",
    message: "spacing",
    severity: "error",
    range: edit.range,
    span: edit.span,
    fix_id: "fix-1",
  };
  for (const fixes of [
    [],
    [{ id: "fix-1", path: "b.yml", message: "fix", edits: [edit] }],
    [
      { id: "fix-1", path: "a.yml", message: "fix", edits: [edit] },
      { id: "fix-1", path: "a.yml", message: "fix", edits: [edit] },
    ],
  ]) {
    assert.throws(() =>
      parseCheck(
        JSON.stringify({ schema_version: 2, diagnostics: [diagnostic], fixes }),
      ),
    );
  }
});
test("thousands of small edits map independently without losing astral offsets", () => {
  const source = "😀:  1\r\n".repeat(3000);
  const wireEdits = [];
  for (let i = 0; i < 3000; i++)
    wireEdits.push({
      range: {
        start: { line: i + 1, column: 4 },
        end: { line: i + 1, column: 5 },
      },
      span: { start: i * 10 + 6, end: i * 10 + 7 },
      text: "",
    });
  const result = new SnapshotIndex(source).edits(wireEdits);
  assert.equal(result.length, 3000);
  assert.deepEqual(result[2999], {
    start: { line: 2999, character: 4 },
    end: { line: 2999, character: 5 },
    text: "",
  });
});
test("invalid JSON, surrogate source and duplicate insertion points are rejected", () => {
  assert.throws(() => parseCheck("{bad"));
  assert.throws(() => new SnapshotIndex("\ud800"));
  assert.throws(() =>
    new SnapshotIndex("a").edits([
      {
        range: { start: { line: 1, column: 1 }, end: { line: 1, column: 1 } },
        span: { start: 0, end: 0 },
        text: "x",
      },
      {
        range: { start: { line: 1, column: 1 }, end: { line: 1, column: 2 } },
        span: { start: 0, end: 1 },
        text: "y",
      },
    ]),
  );
});
test("replacement strings reject unpaired surrogates from malformed wire", () => {
  assert.throws(() =>
    parseFormat(
      format({ edits: [{ ...edit, text: "\ud800" }] }),
      "roles/a/defaults/main.yml",
      source,
    ),
  );
});
test("CRLF interior endpoints cannot become a different editor operation", () => {
  const source = "a\r\nb";
  for (const edits of [
    [
      {
        range: { start: { line: 1, column: 2 }, end: { line: 1, column: 3 } },
        span: { start: 1, end: 2 },
        text: "",
      },
    ],
    [
      {
        range: { start: { line: 1, column: 3 }, end: { line: 1, column: 3 } },
        span: { start: 2, end: 2 },
        text: "x",
      },
    ],
    [
      {
        range: { start: { line: 1, column: 2 }, end: { line: 1, column: 2 } },
        span: { start: 1, end: 1 },
        text: "x",
      },
      {
        range: { start: { line: 1, column: 3 }, end: { line: 1, column: 3 } },
        span: { start: 2, end: 2 },
        text: "y",
      },
    ],
  ])
    assert.throws(() =>
      parseFormat(
        JSON.stringify({
          schema_version: 1,
          path: "a.yml",
          source_sha256: createHash("sha256").update(source).digest("hex"),
          status: "ready",
          edits,
        }),
        "a.yml",
        source,
      ),
    );
  assert.deepEqual(
    new SnapshotIndex(source).edits([
      {
        range: { start: { line: 1, column: 2 }, end: { line: 2, column: 1 } },
        span: { start: 1, end: 3 },
        text: "\n",
      },
    ]),
    [
      {
        start: { line: 0, character: 1 },
        end: { line: 1, character: 0 },
        text: "\n",
      },
    ],
  );
});

const digestOf = (text: string) =>
  createHash("sha256").update(text).digest("hex");
// A selected task source whose owning role's template directory holds a read
// template, as the CLI records a role's context.
function checkWire(
  members: string[],
  finding: Record<string, unknown> = {},
): string {
  const task = "roles/demo/tasks/main.yml";
  const template = "roles/demo/templates/alias.j2";
  return JSON.stringify({
    schema_version: 2,
    diagnostics: [
      {
        path: task,
        rule_id: "spacing",
        message: "private finding text",
        severity: "error",
        range: edit.range,
        span: edit.span,
        ...finding,
      },
    ],
    fixes: [],
    analysis: {
      schema_version: 1,
      root: "/workspace",
      generation: digestOf("generation"),
      complete: true,
      sources: [
        {
          path: task,
          source_sha256: digestOf("task"),
          files: [
            { path: task, sha256: digestOf("task"), state: "read" },
            { path: template, sha256: digestOf("template"), state: "read" },
          ],
          directories: [
            { path: "roles/demo/templates", state: "directory", members },
          ],
          identity: [],
          discovery: [],
        },
      ],
    },
  });
}
function rejection(parse: () => unknown): ProtocolError {
  try {
    parse();
  } catch (error) {
    assert.ok(error instanceof ProtocolError, String(error));
    return error;
  }
  assert.fail("response was accepted");
}

test("a rejected response names the failed check, its location and the response", () => {
  assert.doesNotThrow(() =>
    parseCheck(checkWire(["roles/demo/templates/alias.j2"]), true),
  );
  const wire = checkWire([]);
  const error = rejection(() => parseCheck(wire, true));
  assert.equal(
    error.check,
    "read file is missing from its directory's members",
  );
  assert.deepEqual(error.location, [
    "analysis",
    "sources[0] roles/demo/tasks/main.yml",
    "directories[0] roles/demo/templates",
    "read roles/demo/templates/alias.j2",
  ]);
  assert.deepEqual(error.response, {
    bytes: Buffer.byteLength(wire),
    sha256: digestOf(wire),
  });
  assert.equal(
    error.message,
    "Invalid Saltbox Lint response: read file is missing from its directory's members" +
      " at analysis > sources[0] roles/demo/tasks/main.yml > directories[0] roles/demo/templates" +
      ` > read roles/demo/templates/alias.j2 (response ${Buffer.byteLength(wire)} bytes, sha256 ${digestOf(wire).slice(0, 16)})`,
  );
});

test("protocol failures quote no response text and bound the paths they name", () => {
  const unknown = rejection(() =>
    parseCheck(checkWire([], { severity: "fatal" }), true),
  );
  assert.equal(unknown.check, "unknown severity");
  assert.deepEqual(unknown.location, [
    "diagnostics[0] roles/demo/tasks/main.yml",
  ]);
  assert.doesNotMatch(unknown.message, /private finding text|fatal/);

  // An invalid path is named only by its index.
  const escaped = rejection(() =>
    parseCheck(checkWire([], { path: "../outside.yml" }), true),
  );
  assert.equal(escaped.check, "expected a root-relative source path");
  assert.deepEqual(escaped.location, ["diagnostics[0]"]);
  assert.doesNotMatch(escaped.message, /outside/);

  const long = `roles/demo/tasks/${"a".repeat(400)}.yml`;
  const bounded = rejection(() =>
    parseCheck(checkWire([], { path: long, severity: "fatal" }), true),
  );
  assert.deepEqual(bounded.location, [
    `diagnostics[0] ${long.slice(0, 160)}...`,
  ]);
  assert.ok(bounded.message.length < 400, bounded.message);
  // The cut counts code points, so an astral character is never split.
  const astral = `roles/demo/tasks/${"\u{1F600}".repeat(200)}.yml`;
  const points = rejection(() =>
    parseCheck(checkWire([], { path: astral, severity: "fatal" }), true),
  );
  assert.deepEqual(points.location, [
    `diagnostics[0] ${[...astral].slice(0, 160).join("")}...`,
  ]);
  assert.ok(points.message.isWellFormed());
  // Bidi overrides and zero-width characters are replaced too.
  const invisible = rejection(() =>
    parseCheck(
      checkWire([], { path: "roles/demo/tasks/a‮b​.yml", severity: "x" }),
      true,
    ),
  );
  assert.deepEqual(invisible.location, [
    "diagnostics[0] roles/demo/tasks/a�b�.yml",
  ]);
  const lines = rejection(() =>
    parseCheck(
      checkWire([], { path: "roles/demo/tasks/a\nb .yml", severity: "x" }),
      true,
    ),
  );
  assert.deepEqual(lines.location, [
    "diagnostics[0] roles/demo/tasks/a�b�.yml",
  ]);

  const text = '{"schema_version": 2, "private": "secret value", ';
  const truncated = rejection(() => parseCheck(text));
  assert.equal(truncated.check, "response is not JSON");
  // V8's SyntaxError quotes the response, so no cause is retained.
  assert.equal(truncated.cause, undefined);
  assert.equal(
    truncated.message,
    `Invalid Saltbox Lint response: response is not JSON (response ${Buffer.byteLength(text)} bytes, sha256 ${digestOf(text).slice(0, 16)})`,
  );
});

test("format and source-mapping failures name their check", () => {
  const stale = rejection(() =>
    parseFormat(
      format({ source_sha256: digestOf("other") }),
      "roles/a/defaults/main.yml",
      source,
    ),
  );
  assert.equal(stale.check, "format source digest differs from the request");
  assert.ok(stale.response);
  const outside = rejection(() =>
    new SnapshotIndex(source).position({ line: 9, column: 1 }),
  );
  assert.equal(
    outside.message,
    "Invalid Saltbox Lint response: position is not a character boundary of the checked source",
  );
});
