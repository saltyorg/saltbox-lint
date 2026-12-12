# Announcements contract fixtures

Byte-exact copies of Saltbox's announcements contract version 1 (GPL-3.0,
saltyorg/Saltbox branch `feat/role-metadata` at
79729130a3e351b8466feff38f6045476e5bd65e):

- `announcements.v1.schema.json` is `schema/announcements.v1.schema.json`;
- `cases/*.yml` are the conformance corpus,
  `schema/conformance/announcements/*.yml`.

`SHA256SUMS` records their sha256, and a test checks it. The semantics page
the corpus belongs to, `schema/announcements.v1.md`, had sha256
5cdd297ac84a918da5c0c041228554c31d1dbabbf7c290c17b9289c86437852e at that
commit; it is not copied. A published contract version is frozen: a change
upstream is a new version with its own files, which get their own copy here.

Tests run every case through the linter as Saltbox's runner
(`schema/conformance/run_announcements.py`) runs it through sb, and check that
the JSON Schema rejects a case's file exactly when an expected problem is one
whose rule the schema states. The linter itself has no copy of the contract:
its rules implement it. Every case's every expected problem is compared, with
no code left out: pattern components (ANN-C030 to ANN-C032, ANN-C040) and
message Markdown (ANN-E020, ANN-E021) are read by sb's own code, compiled to
WebAssembly in `internal/annregex`. Whether `migration.tag` names a release
(ANN-E031) needs sb's tags cache, and no case expects it.

The contract states its YAML rules as sb's own, fixed for version 1
("Reading the file"): one document that libyaml 0.2.5 parses, no collection
as a mapping key, no duplicate keys, the listed tags, sb's four reader
limits, and YAML 1.1 typing. They were drawn from what ansible-core
2.22.0's loader accepts. Where this README mentions Ansible's YAML loader,
that is background: what it agrees with, and where it differs.

## Aliases

The linter reads a subtree that aliases copy once, so its work grows with the
file, not with what the aliases expand to; a count of conditions (ANN-C007) is
computed from the copies. A problem in such a subtree, or in an entry or a
message that an alias copies, is reported once, at its first place, where sb,
which copies the subtree, reports it in each entry that holds it. An entry
copied whole still repeats the first's date and title (ANN-E003).

sb's YAML loader, saphyr 0.3.3's `YamlLoader` (`src/loader.rs`,
`resolve_alias` and `count_nodes_within_budget`, with `DEFAULT_ALIAS_LIMIT`,
which sb-rust's `crates/config/src/parse.rs` leaves as it is), copies at
most 100,000 nodes through aliases in a file, anywhere in it, and stops at the
alias that would pass that: ANN-F001, "syntax error: alias expansion exceeded
the maximum node budget (possible billion-laughs attack)", after the
duplicate keys. The linter counts as saphyr does: in document order, a copy
costing its node, each sequence item, each mapping pair as one plus its
value, no key, and a collection tagged outside the core schema as one node.
The contract states this limit as ANN-F001, counting 1 for each scalar, list
and mapping an alias copies and 1 for each mapping key, which comes to the
same; Ansible's loader, which shares what an alias names, has none. The
cases valid-limit-aliases and invalid-limit-aliases hold 1,000 and 1,001
aliases of a 100-node list.

An alias inside its own anchor's collection, at any depth (`x: &a [*a]`,
`x: &a [&b [*a]]`), is ANN-F001, "syntax error: an alias inside its own
anchor", at the alias's `*`, wherever it is: a value, a field, a condition,
a merge key's value or list, an `!!omap` or `!!pairs` item, or a key sb
never reads. Only the first is reported, as the file's one problem. The
contract states it as sb's fourth reader limit, and the cases
invalid-limit-self-alias (`loop: &loop [*loop]` in a key sb ignores) and
invalid-limit-self-alias-key (`loop: &loop {? *loop : "x"}`) expect
ANN-F001. This is sb's decision D35 (the maintainer, 2026-12-12): saphyr records an anchor
when its collection ends, so such an alias reads as a bad value, and
Ansible's loader builds a structure that holds itself or, as an `!!omap`
or `!!pairs` item or in a merge key's list, refuses it. sb refuses it after
what its first pass over the stream refuses (a syntax error, a collection
key, nesting past its limits, and the first node its constructor refuses,
anywhere in the file) and before what its loader finds (duplicate
keys, the alias budget, the fields). So `x: &a [*a]` then `y: {<<: *a}`
is the merge's ANN-F004 at `*a` in `y`, the list holding an alias that
isn't a mapping.

As a mapping key such an alias is a collection key: ANN-F001, "a mapping
key must be a scalar, not a collection", at the alias (`x: &k {? *k : v}`;
`x: &k` then `  *k : v`). It is reported in document order with most of the
first pass's other refusals, such as an alias to no anchor before it, and so
before a second document or content after the `...` that follows it. An
anchor defined twice in the first document also comes before a second
document or such content. sb reports that anchor before such a key even
when the key comes first (`l: &l [1]`, `z: {*l : 1}`, `x: &a 1`,
`y: &a 2`: sb at `&a` in `y`); the linter reports the key, a known
difference. Ansible's loader refuses such a key too
("found unhashable key"), except as the key of an `!!omap` or `!!pairs`
item, which it doesn't hash;
sb refuses it there as well, and so does the linter in announcements.yml.
In other YAML files the linter follows Ansible's loader there. It reports
only the item keys that loader refuses:
- an alias to the item itself;
- an alias to an `!!omap` or `!!pairs` the loader is still building
  ("found unconstructable recursive node").

The loader builds an `!!omap` or `!!pairs` at once, together with its items'
keys and values and any `!!omap` or `!!pairs` among them. It fills a plain
mapping or list later. So `o: &o !!omap [{k: !!pairs [{*o : 1}]}]` is
refused, while `o: &o !!omap [{k: [!!pairs [{*o : 1}]]}]` loads.

Some cases that loader refuses go unreported (known differences):
- An anchored item with such a key that is reused elsewhere, for example
  `l: &l [1]`, then `o: !!omap [&i {*l : 1}]`, then `y: *i`, `y: [*i]`
  or `y: {<<: *i}`. Reused that way, the item is built as a mapping, and
  its key is hashed.
- A value that aliases an `!!omap` or `!!pairs` the loader is still
  building, for example `o: &o !!omap [{k: *o}]`.
- An `!!omap` or `!!pairs` defined where the loader fills it later, then
  aliased from where it builds at once while the outer one is still being
  built. The alias can be a value (`o: &o !!omap [{k: [&q !!omap [{*o :
  1}]]}, {j: *q}]`, or `{k: {x: &q !!pairs [{*o : 1}]}}` as the first
  item) or a key (`{? *q : 1}` as the second item). The loader builds the
  inner one at the alias, and reaches the outer one inside it.
- A merge key in an item (`b: &b {x: 1}` then `o: !!omap [{<<: *b}]`).
  The loader has no constructor for the merge tag there.

sb's D35 commit is sb-rust 7d1868c9 ("fix(ops): refuse an alias inside
its own anchor in announcements files"), published on origin/main. These
files were compared with a build of it. The contract added the rule and
its two cases in Saltbox d46a4f8a.

An alias has no tag or anchor of its own. `message: !!str *a`, `!foo *a`,
`&b *a`, and a property on the line before the alias, in block or flow
style, are ANN-F001 at the alias in sb, as in Ansible's loader; the linter
reports them there too, with its own words. A property on an empty value
before an alias that is the next key (`x: &b` then `*a : 1`) belongs to
that value and is fine.

## Nesting

sb refuses two depths, which the contract states as ANN-F001:

- more than 23,000 levels of collections, an alias counting as the
  collections it copies (sb-rust's `crates/cli-core/src/config/yaml.rs`,
  `MAX_DEPTH`): "syntax error: nested deeper than 23000 levels", at the
  collection or alias that goes past, before anything its constructor
  refuses;
- more than 255 levels of `[` and `{` brackets (saphyr-parser 0.3.3,
  `src/scanner.rs`, whose `flow_level` is a `u8`): "syntax error: recursion
  limit exceeded", at the 256th bracket. A flow sequence's `k: v` pair has
  no bracket. The cases valid-limit-flow and invalid-limit-flow nest 255
  and 256; no case nests 23,000 deep, and the linter's tests check that
  limit at its edge.

Both are ANN-F001. The linter finds them with a scan of the text before the
parser reads it (`yamlTooDeepOffset`), so a deep file costs no parse, and
counts the parsed tree again (`yamlTreeTooDeep`). The scan's depth matched
the parsed tree's on 7,508 YAML files, except two where the parser itself
nests an empty tagged value's siblings under it (the parser difference
below). A syntax error before the point where the file goes too deep is
reported by sb, and the depth by the linter.

## Roles

A role's metadata is the first file sb finds in the repository's order, and
the lookup stops there whatever the file holds: one that doesn't parse, holds
more than one document, or isn't schema 1 is ANN-C050, never passed over for a
valid file further on. A role folder without a metadata file is passed over,
as the contract says. A metadata file excluded from linting (by
`.saltbox-lint` `exclude_paths` or Git's ignore rules, the file or a folder
above it) also stops the lookup, unjudged: the linter never reads its bytes,
and sb does. So does reaching Saltbox's folders from Sandbox without a Saltbox
checkout. A metadata file with an empty document after the first (`---` at
the end) or a `...` before any document is ANN-C050 as in sb, though the
role-metadata rules read it as one document.

## Documents

The file is one YAML document, as sb reads it and as Ansible's loader
(`get_single_data`) does too, so the parser's tokens are counted as they do: a document after the
first, even an empty one (`announcements: []` then `---`), a `...` before any
document, and content after the `...` that ends the document are ANN-F001, at
the marker or the content, with sb's words. A later `...`, comments and
directives don't count. A syntax error before the marker is reported instead,
as the loader stops there first. Ansible's loader, checked with ansible-core
2.22.0 (PyYAML 6.0.3 with libyaml), refuses and accepts the same files as sb;
it words the errors differently.

## Known differences from sb

The linter reads the file with the vendored go-yaml parser
(`third_party/go-yaml`), not with sb's saphyr-parser, and the parser reads a
few forms differently. None of them occurs in Saltbox's or Sandbox's file, nor
in the corpus. `TestAnnouncementsKnownParserDifferences` pins each one as the
linter reports it today, so a parser fix shows up as a failing case to move
into the ordinary tests.

| Form | sb | Linter |
| --- | --- | --- |
| A plain key starting `<<`, such as `<<<: x`, top-level or nested | no problem | ANN-F004: read as a merge key with a scalar value |
| `!!python/unicode x: x`, top-level or nested | no problem | ANN-F004: the tag is put on the mapping |
| `!!map abc: x`, top-level or nested | ANN-F004 | no problem: the tag is put on the mapping |
| `!!seq` or `!!omap` on a mapping or a scalar, `!!map` or `!!set` on a sequence or a scalar, in flow or block style | ANN-F004 | ANN-F001: the parser's syntax error |
| `!!str`, `!!int`, `!!float`, `!!bool`, `!!binary`, `!!null` or `!!timestamp` on a sequence or a mapping, in flow or block style | ANN-F004 | ANN-F001: the parser's syntax error |
| `x: !!merge a` | ANN-F001, no constructor | ANN-F001, the parser's "could not find merge key" |
| An empty value with a core scalar tag followed by a sibling (`x: !!str` or `x: !!null` then `y: 1`; `- !!str` then another item) | no problem | ANN-F001: the parser's syntax error |
| An anchor on an empty value in flow style (`[&a , *a]`, `{a: &x , b: *x}`) | no problem | ANN-F001: the parser's "unexpected scalar value type" |
| An anchor on an empty explicit key (`? &k` then `: v`) | no problem | ANN-F001: the parser's "could not find anchor value" |
| A byte order mark, then `---` | no problem | ANN-F001: the parser's "unexpected key name" |
| A byte order mark, then `...` | ANN-F001: a `...` with no document before it | ANN-F003: the mark and `...` are read as a scalar |
| An alias as a block mapping's first key with a key after it (`x:` then `  *s : 1` and `  b: 2`) | no problem | ANN-F001: the parser's "mapping value is not allowed in this context" |
| A verbatim tag with a comma, such as `!<tag:yaml.org,2002:str>`, in flow style (`x: [!<tag:yaml.org,2002:str> a]`) | no problem | ANN-F001: the parser's "unexpected scalar value type", at the comma |
| A tab inside a double-quoted scalar followed by a key or flow content (`title: "a<TAB>b"` then `message: m`; `x: ["a<TAB>b"]`), or after a comma in a flow mapping (`{a: 1,<TAB>b: 2}`) | no problem | ANN-F001: the parser's "value is not allowed in this context" at the next key, or "cannot locate original YAML token" at the file's start; role files get the same `yaml-syntax` error |

One difference is in the order, not the parser. sb refuses a mapping key
that is an alias to a list or a mapping (ANN-F001, "a mapping key must be a
scalar, not a collection", at the alias) in the same pass over the document
as nesting past its limits, so whichever comes first is reported. The
linter finds the nesting in the text before it parses, so with both in a
file it reports the nesting even when the key comes first; with only the
key, it reports the key as sb does.

The parser's own syntax errors are worded as the parser words them, not as
sb does, and a few are placed differently (`a: [` then `---` is at the `[`,
where sb reports the `---`); the code is ANN-F001 either way. A list or a
mapping written as a mapping key (`[1]: x`, `? - 1`) is the exception: the
parser stops after it, and the linter reports it as sb does, "a mapping key
must be a scalar, not a collection" at the key's start.

The wrong-kind tags the parser doesn't resolve itself (`!!pairs`,
`!!python/dict`, `!!python/unicode`, `!vault`, `!vault-encrypted`) are
ANN-F004 as in sb. A refusal stops the file either way, so only the code and
message differ for the syntax-error rows.

Apart from the parser, one difference follows the contract's words where
sb's build of sb-rust 355a407d reads more loosely: a first component with a
`}` inside its argument, such as `{role:a}b}/x` or `{appdata:x}y}`, isn't of a
placeholder's shape (`\{[a-z_]+(?::[^}]*)?\}`), so it is ANN-C020, where sb
reports ANN-C025 or ANN-C023.

Against Ansible itself (not sb), `!vault "x": x` and `!vault-encrypted x: x`
keys load only with a vault secrets context; sb and the linter take them.
