# Saltbox Lint

A standalone Go linter for Saltbox and Sandbox YAML/Jinja policy. One engine
supplies the documented rule registry, selected-file checks, conservative
formatting fixes, VS Code tasks, and GitHub annotations. It does not execute
Ansible, Python, templates, or lookups. Licensed under [GPLv3](LICENSE).

## Install

Standalone releases support Linux, macOS and Windows on amd64 and arm64.
See the [generated platform table](https://github.com/saltyorg/saltbox-lint/blob/main/docs/platforms.md)
for all six CLI archives and eight VSIX packages. WSL and Linux Remote SSH use
the Linux archive for the workspace host architecture.

Choose an [exact published stable release](https://github.com/saltyorg/saltbox-lint/releases),
download its matching archive and `checksums.txt`, and verify the archive's exact
SHA-256 entry. Linux/macOS archives are `.tar.gz`; Windows archives are `.zip`.
Names are `saltbox-lint_VERSION_OS_ARCH.EXT`, with `VERSION` excluding the
leading `v`, `OS` using `linux`, `darwin` or `windows`, and `ARCH` using `amd64`
or `arm64`. Extract `saltbox-lint` or `saltbox-lint.exe` and put it on your PATH.
On Linux use `sha256sum`; on macOS use `shasum -a 256`; on Windows use
`Get-FileHash -Algorithm SHA256`. Compare the full digest and exact filename.
Archives include this README, licenses, notices and source provenance.

The [shared Action v1.3.2](https://github.com/saltyorg/github-actions/tree/v1.3.2/saltbox-lint)
automates checksum-verified installation on Linux X64/ARM64 runners without sudo.
For editor diagnostics and bundled installation, follow the
[VS Code extension guide](https://github.com/saltyorg/saltbox-lint/blob/main/extension/README.md).
Create an empty regular `.saltbox-lint` file at each selected extension source
root to enable it. The standalone CLI and process tasks do not require this
extension opt-in marker. Version v0.2.3 and newer also read optional
project configuration from this file.

With Go 1.27.5 or newer, installation from a complete local checkout is also
supported. The checkout must include the repository's `third_party/nuri`
replacement, and the command must run from the module root:

```sh
git clone https://github.com/saltyorg/saltbox-lint.git
cd saltbox-lint
go install .
```

Source builds without release linker flags report `dev`; `go version -m` shows
Go module/build metadata. For the checked local build path, run `make build`
and use `bin/saltbox-lint`.

## Project configuration and inline ignores

Configuration and generic inline ignores require v0.2.3 or newer.

The source root's regular `.saltbox-lint` file may contain YAML configuration.
A missing file, an empty marker, comments alone or `{}` keep the default policy.
For example:

```yaml
namespace_sharing:
  remote:
    - rclone
  cloudplow:
    - rclone
```

Each key is the declaring role; its list names other roles whose variable
namespaces it may use. This permits `remote` and `cloudplow` to declare
`rclone_` variables. It does not permit the reverse direction or allow other
roles to use those namespaces. Sharing permissions do not suppress duplicate
variable declarations. Use exact snake_case role names, without paths or globs.
Unknown fields, repeated permissions, invalid shapes, aliases, anchors and YAML
tags produce a configuration error with exit status 2.

The CLI reads configuration from `--root`, or its inferred source root.
An existing `.saltbox-lint` also establishes a root for inference. The extension
uses the same configuration and refreshes checks when it is saved. Configuration
creation, changes and removal affect `--changed-since` selection too. Unsaved
configuration edits are not used.

### Folder and file exclusions

Version v0.2.4 and newer accept `exclude_paths` in the same `.saltbox-lint` file:

```yaml
namespace_sharing:
  remote:
    - rclone
exclude_paths:
  - roles/legacy/
  - tasks/generated.yml
```

Each entry names a file or an entire folder relative to the source root. Use
forward slashes; a trailing slash is optional. Paths are literal, without globs,
absolute paths or parent traversal. Folder names match complete path components,
so `roles/legacy` does not exclude `roles/legacy_extra`.

Exclusions always apply, including explicit CLI paths, unsaved buffers and files
opened in the editor. Excluded files receive no diagnostics, navigation, fixes or
formatting, and do not supply cross-file declarations. Explicit excluded buffers
retain their byte hashes and configuration dependencies so saved policy changes
can refresh them. Use `explain FILE` to see why a source is excluded.

Git worktrees also use Git's ignore rules for tracked and untracked sources,
including nested `.gitignore` files, negation, local excludes and global excludes.
Explicit selection does not override these rules. A scan whose supported sources
are all excluded succeeds with no findings. Outside a Git worktree, only the
configured `exclude_paths` apply. This behavior requires v0.2.4 or newer.

### Appdata mounts and nonstandard roles

The next release accepts two more keys. `mount_appdata` lists container mount
sources that may reach `server_appdata_path` directly, for the
`role-mount-appdata` rule:

```yaml
mount_appdata:
  - source: "{{ server_appdata_path }}/scripts"
    reason: "shared folder for user scripts, mounted by every role that runs them"
  - source: "{{ server_appdata_path }}"
    roles: ["duplicati"]
    reason: "backs up the whole appdata tree"
```

Each entry needs a `source` and a non-empty `reason`. `roles` limits the entry
to those roles; without it, the entry applies to every role. Sources are
compared exactly, except for spaces inside `{{ }}`. An entry that matches no
mount is a finding in `.saltbox-lint`, reported only when the whole project is
checked without `--include-analysis`, as CI does.

`nonstandard_roles` maps a role name to the reason it has no standard
`meta/saltbox_role.yml`:

```yaml
nonstandard_roles:
  silo_migrate: "one-off migration role whose defaults predate schema 1"
```

Once a project has role metadata of its own, `role-metadata-required` asks
every role that loops over `<role>_instances` in its tasks, or uses
`<role>_name` or a `<role>_role_paths_` variable, for its metadata file; the
roles listed here are exempt. An entry that exempts nothing (no such role, a
role with metadata, or one that uses none of those variables) is a finding in
`.saltbox-lint`, reported only when the whole project is checked, as for
`mount_appdata`. An entry for a role with a file that can't be read, such as
YAML with errors, isn't judged until the file is fixed.

To ignore one YAML finding, put a trailing comment on the same physical line as
its primary location:

```yaml
custom_mount_branch: mergerfs # saltbox-lint ignore role-variable-prefix
```

Only that rule on that line is suppressed. Other rules and lines remain checked.
A comment cannot follow the first line of a multi-line quoted or plain scalar, or
of a multi-line flow collection, so an ignore after its last line covers every
line of that node. Use an exact registered rule ID from `saltbox-lint rules`; YAML
syntax errors and `lint-directive` cannot be ignored. Standalone comments, unknown
IDs, malformed directives and ignores that suppress no finding remain errors.
Quoted strings and block scalar contents do not act as directives. Automatic lint
fixes are declined if their edit range would touch a line covered by an ignore;
explicit canonical formatting remains a separate action.

### Saltbox checkout for Sandbox checks

Sandbox roles use Saltbox's role metadata (`roles/<role>/meta/saltbox_role.yml`,
`roles_retired/`) and schemas, so checking Sandbox reads a Saltbox checkout.
Name it with `--saltbox-root PATH` or the `SALTBOX_LINT_SALTBOX_ROOT`
environment variable; the flag wins. A path that is not a Saltbox checkout
(no `saltbox.yml`) exits 2. Without a setting, a run with `CI=true` exits 2, so a
workflow cannot skip these checks silently. Other runs use `/srv/git/saltbox`
when it is a checkout, and otherwise skip the checks that need Saltbox with a
note on stderr. Checking Saltbox itself ignores the setting.

Saltbox is read again on every check. Its files lie outside the Sandbox
workspace, so the editor does not re-check open Sandbox files when only
Saltbox changes; the next check of each file uses the new Saltbox files.
For the same reason, a Sandbox source's dependency record lists only
Sandbox's own metadata directories, and `--changed-since` doesn't select
Sandbox sources for a change in Saltbox alone; check them again after
updating the Saltbox checkout.

## Commands

```sh
saltbox-lint check .
saltbox-lint check roles/example/defaults/main.yml
saltbox-lint check --root . --format concise -- 'roles/example/tasks/file name.yml'
saltbox-lint check --format human > findings.txt
saltbox-lint check --format json -- roles/example resources/tasks
saltbox-lint check --diff -- roles/example/defaults/main.yml
saltbox-lint check --fix -- roles/example/defaults/main.yml
saltbox-lint check - --stdin-filename roles/example/defaults/main.yml < saved-buffer.yml
saltbox-lint format --root . --stdin-filename roles/example/defaults/main.yml - < editor-buffer.yml
saltbox-lint format --mode lint-fixes --root . --stdin-filename roles/example/tasks/main.yml - < editor-buffer.yml
saltbox-lint rules
saltbox-lint rules ansible-static-import
saltbox-lint --version
```

`check` defaults to `.`. Directory checks discover conventional role defaults,
tasks, handlers and vars, shared tasks, inventory variables, playbooks and
read-only templates; explicit YAML files also receive applicable generic rules. Git discovery uses
tracked and untracked files that pass Git ignore rules and configured exclusions.
Explicit files also respect exclusions. Working-tree contents are read, including local edits. The root is
inferred from the first target's nearest Saltbox/Sandbox project marker or Git
root; `--root` selects it explicitly. All targets belong to one root. Relative
targets resolve from the working directory. Selected files may require extra
context, but only primary findings in selected files are reported.

`-` reads stdin and requires `--stdin-filename`; it can accompany other targets
and overlays that filename without writing it. Input may be empty. `--fix` and
`--diff` reject stdin and cannot be combined. `--fix` never writes templates:
templates found by directory discovery are only checked, while naming a template
file refuses the whole batch before any write. `--diff` prints a verified unified
patch on stdout and all original findings on stderr; human/concise output is
supported for those diagnostics. JSON/GitHub cannot be combined with `--diff`.
Each changed file gets minimal unified hunks with three lines of context; nearby
changes share a hunk, and the patch is valid for `git apply`. A file without a
supported safe fix can have findings with no patch.

Exit status is **0** for clean input (including successful fixes leaving no
findings), **1** for lint or YAML parse findings, and **2** for usage, loading,
writing or reporting failures. The Action preserves those statuses.

`format` is a read-only editor endpoint. It requires exactly one `-` input and
`--stdin-filename PATH`; `--root` has the same identity and context meaning as
`check`. The default `--mode canonical` formats only the supplied YAML snapshot
and does not scan the repository or invoke Git. `--mode lint-fixes` loads the
snapshot's required repository context, runs the normal analysis, and returns
the nonconflicting source-edit union verified by the existing conservative fix
planner. Neither mode writes a source file.

Every successful invocation writes one compact JSON object with this schema:

```json
{
  "schema_version": 1,
  "path": "roles/example/defaults/main.yml",
  "source_sha256": "b763a98d390ddd84e68a0e80ebd8b77bfde05227cf893e6b8589b0ecc2e2c8a4",
  "status": "ready",
  "edits": [
    {
      "range": {
        "start": {"line": 1, "column": 1},
        "end": {"line": 1, "column": 1}
      },
      "span": {"start": 0, "end": 0},
      "text": "replacement"
    }
  ]
}
```

`path` is the canonical root-relative slash identity and `source_sha256` hashes
the exact stdin bytes. Status is `ready`, `unchanged`, or `skipped`; `edits` is
always an array and is empty for the latter two statuses. A skipped response also
has a nonempty `reason`. Ranges are half-open, one-based Unicode code-point
positions matching check JSON, while spans are half-open UTF-8 byte offsets in
the exact submitted snapshot. Editor consumers must verify the schema, path and
hash, reject invalid or overlapping spans, and translate code-point positions to
zero-based UTF-16 positions against that same snapshot before creating editor
edits.

Canonical formatting uses two-space block indentation, retains empty `{}` and
`[]`, and normalizes structural spacing. It converts only simple quoted strings
to double quotes. Mixed quotes, escapes, and Jinja inner quote choices are
protected; for example, `message: 'He said "hello"'` remains unchanged. Line
endings and final-newline state are preserved. If a final flow collection has a
trailing blank gap but no final newline, canonical mode returns `skipped` with a
specific reason because removing the closing delimiter cannot preserve both the
gap location and EOF state. It never relocates that gap or adds trailing spaces.

Ready, unchanged, and skipped plans exit **0**. Invalid arguments, root/path
failures, cancellation, input failures, context loading failures, planner
failures, and JSON output failures are operational errors on stderr with exit
**2**. JSON stdout never contains ANSI styling or progress text.

## Check affected worktree files

`check --changed-since REF` is available from v0.2.0.

```sh
saltbox-lint check --root . --changed-since HEAD
saltbox-lint check --root . --changed-since HEAD~1 --format json --include-analysis
saltbox-lint explain --root . --changed-since HEAD~1 --format json
saltbox-lint check --root . --changed-since HEAD --diff
```

`REF` resolves once to an exact commit. The comparison uses that commit's tree
and current worktree bytes, including committed changes since the chosen commit,
local edits and nonignored untracked files. It does not choose a merge base.
Staged changes contribute only when they are present in the current worktree.
Partial staging does not create an index snapshot for checking.

Changed YAML sources, changed templates and existing primaries affected by
changed context are selected through the shared dependency observations. A
template change selects that template and its dependents; owning role changes
reselect the role's templates. Templates remain raw and read-only. Rename pairs contribute
both their old and new names. Deleted sources are never loaded as existing
primaries. Removed context can erase earlier dependencies, so the command
conservatively selects all current in-root primaries and explains that fallback.
Changes to in-root `.gitignore` policy select all current primaries. A configured
`--root` inside a larger checkout limits both source selection and changed names
to that root, except that changed `.gitignore` files in the root's ancestors up to
the Git top level also apply to discovery; they appear as root-relative names such
as `../.gitignore` and select all current primaries. A changed symlink target
selects the sources that resolve to it. Git administration remains opaque discovery policy. Tracked paths marked
`assume-unchanged` or `skip-worktree` can hide edits from Git diff. The linter
conservatively selects their current primaries and dependents, with an explicit
uncertainty reason, without clearing those flags. Unrelated sources stay outside
that selection when their dependency observations establish independence.

The command reads the full current dependency graph before narrowing primary
selection. This does not promise faster parsing. Findings, related locations and
verified fix previews match a full check filtered to the affected primary paths.
An empty selection emits the usual clean output and exits 0. Non-Git roots,
unavailable revisions and invalid combinations exit 2. Explicit paths, stdin and
`--fix` cannot be combined with `--changed-since`. `--diff` remains a read-only
preview with its normal output restrictions. No fetch, checkout, index update or
source write occurs.

`--format json --include-analysis` adds `analysis.selection`, with its own
`schema_version: 1`, resolved `commit`, ordered `changed` names, optional `uncertain` flagged names, optional
`fallback`, and ordered selected `sources`. Each source has `path` and `reasons`
with a `kind` and contributing `path`. Reasons distinguish changed primaries,
dependency files/scopes, project identity, discovery policy and conservative
fallback. `git-index-flag` identifies a primary or dependency whose current bytes
Git diff cannot prove unchanged. Such a path can be selected even when its bytes
have not changed; it appears in `uncertain` rather than being invented as a
`changed` path. A fallback reason has an empty path. Default schema-2 check JSON stays
unchanged. `explain --changed-since REF` accepts no path and reports `root`,
`selection`, `dependencies` and authoritative `fix_decisions` in a separate
schema-version-1 JSON object, or the corresponding human explanation. Both
records describe observations of current bytes and visible identities; they do
not promise atomic acceptance while another process edits files.

For a local pre-commit hook, use an installed source-build CLI and select the
base explicitly:

```sh
#!/bin/sh
exec saltbox-lint check --root . --changed-since HEAD --format concise
```

This checks current worktree content, including unstaged edits. For CI, first
make the intended base commit available through the checkout configuration, then
pass its exact identity. For example, a repository's own shell step can use:

```sh
saltbox-lint check --root . --changed-since "$BASE_COMMIT" --format github
```

The caller owns the base choice and checkout depth. The linter does not fetch a
missing commit. These examples do not modify consumer repositories.

## Role reference inspection

`references` inspects static `role_var` and `role_web` declaration candidates,
including cross-role locations and unresolved reasons. It is available from
v0.2.0. It never evaluates runtime values or writes sources.

```sh
saltbox-lint references roles/example/tasks/main.yml --root .
saltbox-lint references roles/example/tasks/main.yml --root . --format json
```

See the [reference inspection contract and JSON schema](https://github.com/saltyorg/saltbox-lint/blob/main/docs/references.md) for
candidate layers, dependency observations and conservative coverage limits.

## Rule and source explanations

Registry JSON and source explanations are available from v0.2.0.

```sh
saltbox-lint rules --format json
saltbox-lint rules jinja-layout --format json
saltbox-lint explain roles/example/tasks/main.yml --root .
saltbox-lint explain ignored.yml --root . --format json
saltbox-lint explain - --root . --stdin-filename roles/example/tasks/main.yml --format json < editor-buffer.yml
```

`rules` retains its text default. JSON schema version 1 contains a sorted `rules`
array with `id`, `summary`, `explanation`, `source_kinds`, human-readable `scope`,
`good_example`, `bad_example`, and `fixable`. Supplying an ID returns a one-rule
array. Unknown IDs and formats fail with exit 2. The
[generated rule reference](https://github.com/saltyorg/saltbox-lint/blob/main/docs/rules.md)
uses the same registry and stable rule-ID anchors.

`explain` accepts one file or stdin buffer. Its root and buffer filename resolve
exactly as for `check`. The default `human` format describes the observed source
kind and parse state, directory discovery admission, explicit selection, policies
applicable to that kind, loaded context and versioned dependency observations.
JSON schema version 1 contains the same information in `source`, `input`,
`directory_would_select`, `explicit_selection`, `applicable_policies`,
`loaded_context`, `dependencies`, `fix_decisions`, and `unsupported`, with the
canonical `root`. A parse error prevents policy evaluation even when policies
apply to that kind. Dependency completeness describes the observations, including
negative lookups; parse errors appear separately for each loaded source.

Directory admission uses the same Git snapshot and conventional source-kind
predicate as checking. Explicit nested generic YAML can be checked even when
directory discovery would omit it; exclusions still apply. Excluded sources have
parse state `excluded`, an exclusion reason and no applicable policies. Unsaved stdin identities
can describe files that do not yet exist. Templates, including conventional
`.yaml` or extensionless templates, support explicit read-only checking and
static navigation. Directory and changed-file discovery select templates with
the same read-only semantics. Template formatting, fixes, completion edits and
rename are unavailable.
See [template coverage](https://github.com/saltyorg/saltbox-lint/blob/main/docs/templates.md) for supported syntax and partial reasons.

Fix decisions come from the existing verified planner. They describe each
selected finding as `available`, `manual-only`, `unsupported-syntax`,
`conflicting-edits`, or `preservation-verification-declined`. Reasons remain
generic when the provider has no specific refusal evidence. Fix decision spans
are half-open UTF-8 byte offsets into the submitted source. They never authorize
writes; applying corrections still requires explicit `check --fix`.

A generated explanation exits 0 even with parse errors or lint findings.
Usage, loading, cancellation, and output errors exit 2. Structured stdout contains
one unstyled JSON object and no progress text. Neither command changes sources
or executes Ansible, Jinja, templates, or lookups. Default check JSON remains
schema version 2.

## Output and fixes

`--format auto` is the default. It selects human output when the
diagnostic destination is a capable terminal, and concise output for pipes,
files, buffers, or `TERM=dumb`. In `--diff` mode the diagnostic destination is
stderr, independently of the patch on stdout. When `auto` selects concise output,
one summary line follows on stderr, such as `No findings in 12 checked files.` or
`1 file fixed. 2 findings (2 errors) in 12 checked files.`, so an empty stdout
is visibly a clean result. Explicit `--format concise` never writes this line. Explicit `--format human` keeps
the same layout when redirected, which is useful for readable exports.
Human output uses the full detected destination width, with an 80-column fallback
when detection is unavailable. Long source lines wrap visually without changing
the source or suggested edits.

The persistent `--color auto|always|never` flag controls human findings and
detailed rule help. `auto` styles capable terminals unless `NO_COLOR` has a
nonempty value. Explicit `always` and `never` override `NO_COLOR`. Color does
not select a format: concise, JSON, SARIF, GitHub annotations, and diff patches remain
plain even with `--color always`.

The persistent `--theme auto|dark|light` flag selects One Dark Pro or One Light.
`auto` asks a colored terminal for its background once, with a short timeout and
a dark fallback. Explicit choices bypass detection. Detection uses the terminal
separately from source stdin; redirected output and `NO_COLOR` never trigger a
query.

`--format human` groups findings by file beneath the Saltbox Lint banner. Each
file heading has heavy rules above and below it; findings within a file use light
dividers. When a rule supplies an exact suggestion, it shows a comparison: `-`
is current source and `+` is suggested source, with original/suggested line numbers. Color
adds subtle removed/added backgrounds while preserving syntax colors. Identical
shared formatting proposals appear once, with references from later findings.
A suggestion is **not permission to apply it**: only findings marked **Fix
available** participate in `--fix`. Manual suggestions, such as tag renames and
lookup rewrites, remain manual. Where no exact suggestion is available,
the report retains the marked source excerpt and Expected guidance. Related
locations, every changed line, and every marked source line remain visible.
Comparisons show two unchanged context lines around each hunk and label gaps;
excerpts show one context line around marked spans. An excerpt line longer
than 2,000 bytes shows 2,000 bytes of it, starting 500 bytes before the marked
span's start where it can, with a `… N bytes not shown` row for each part it
leaves out; the marked span is marked to the window's edge. Known limits: a
tab in such a window is expanded to the next tab stop counted from the
window's start, not the line's, and comparisons aren't windowed, so a
suggestion for a very long line shows the whole line (once, when findings
share it). Wrapped rows use `↪` and
blank line-number cells, keeping the `+`/`-` marker. Whitespace and grapheme
boundaries are preserved; control and bidirectional formatting characters are
shown as visible escapes. Fix guidance is separated from code by a blank
line. Human comparisons are presentation, not patches; use `check --diff` for
the safe formatting patch.

Source highlighting classifies semantic context from complete documents with a
frozen catalog that approximates the Ansible language server's module, argument,
and keyword classifications. Embedded Ansible/Jinja TextMate rules scan only
the stateful source prefix needed for displayed/context lines. Immutable
document checkpoints resume scanning after validated edits and reuse unchanged
lines only when the complete grammar state converges. Both themes display the
same Ansible semantic categories using their own theme rules and TextMate fallback palettes; the imported theme files
remain unchanged. Filters and tests remain owned by the Jinja grammar. Explicit
collections in the document and already loaded role metadata influence module
lookup. User editor customizations, language-server execution, and undiscovered
adjacent metadata are outside this renderer. Invalid YAML or unsupported
highlighting still renders its findings with lexical or plain source text.

Human file groups render through a bounded worker pool capped by available Go
parallelism, eight workers, and the number of affected files. The writer retains
diagnostic order while streaming the title, findings, and summary. Findings
stream in fragments of at most 64 KiB and flush at finding boundaries; at most
four queued fragments per scheduled file and four files per worker bound queued
payload to 8 MiB. Lexical line reuse and document checkpoints share a 64 MiB
retained-cache ceiling per report. These bounds exclude source/semantic
documents, active rendering and grammar resources; they are not total RSS limits.

`--format concise` emits one primary finding per line:

```text
path:line:column: error [rule-id] message
```

Concise paths are source-root-relative, positions one-based, columns UTF-16 for
VS Code. Control characters (C0, DEL, C1), Unicode bidirectional formatting
controls and invalid UTF-8 bytes become the same visible escapes as human output,
such as `\n`, `\x1b` and `\u202e`; concise paths also double backslashes so
escapes stay unambiguous. Other Unicode remains literal. Human columns count Unicode code
points. Clean concise stdout is empty. JSON schema version 2 always emits one
object with `schema_version: 2`, a `diagnostics` array and a shared `fixes` array.
Both arrays are empty for clean input. Each diagnostic contains `path`, `rule_id`,
`severity`, `message`, `range` and `span`, and optional `expected`, `related` and
`fix_id`. Range lines/columns are one-based code points with a half-open end;
span offsets are half-open UTF-8 bytes in the original source.

Use `check --stats` for opt-in source, finding, shared-fix counts and phase
timings. JSON includes a versioned `statistics` object; other formats append
statistics to stderr. Diff stdout remains a patch. See the
[statistics contract](https://github.com/saltyorg/saltbox-lint/blob/main/docs/statistics.md)
for count scope, timing overlap, and failure behavior.

Use `check --format json --include-analysis` to attach an optional `analysis`
object with its own `schema_version: 1`. Default schema-2 JSON remains unchanged.
Analysis records cover every selected source, including clean and invalid YAML,
with the canonical root, a source-set generation digest, exact primary SHA-256
and dependency observations. Each source lists required files and conservative
conventional directories with admitted members. Directory observations with
`variables_only: true` cover defaults, vars, role metadata
and inventory declarations across the project, excluding tasks, templates and
user `localhost.yml` overrides. Observations with `metadata_only: true` cover
only role metadata: each role's `meta/saltbox_role.yml` and `roles_retired/*.yml`.
A directory carries at most one of the two flags. Both scopes also observe new
files of their kind.
File states distinguish read bytes, physically missing paths, unavailable or Git-excluded inputs, and regular
or nonregular project identity markers. Separate `identity` observations preserve
marker existence/type independently of loaded YAML bytes. `discovery` records
in-root Git admission controls. Missing targets and directory membership
support refresh after creation, deletion and rename. Generation hashes the
ordered selected records; it identifies observed content, not request ordering.
Changes to in-root Git admission controls reconcile saved root coverage.
Git tracking metadata, global excludes and configuration outside the source root
require an explicit
workspace check. These records contain data only and never authorize source edits.

Each shared fix contains `id`, `path`, `message` and `edits`. Each edit retains
its original `range`, `span` and replacement `text`. Identical fixes for the same
path share one record, even when several findings refer to them. IDs are
`fix-1`, `fix-2`, and so on in first diagnostic occurrence order; they are local
to each report. Findings without an automatic fix omit `fix_id`. Manual previews
never create a fix record or reference. Structured stdout contains no
progress/status text.

To migrate a version 1 reader, replace access to `diagnostic.fix` with a lookup
of `diagnostic.fix_id` in the top-level `fixes` array, indexed by `id`. The shared
fix's `path` owns its edits. Keep processing every diagnostic, but process each
referenced fix once. There is no legacy-format flag; diagnostic fields and edit
positions otherwise retain their previous meaning.

`--format github` emits escaped workflow-command annotations and, when
`GITHUB_STEP_SUMMARY` is set, appends a Markdown summary. Multiline annotations
use line ranges; single-line annotations also include columns. Annotation text
escapes terminal and bidirectional controls like concise output while keeping
workflow-command encoding for `%`, CR, LF, `:` and `,`. Paths without other
controls stay exact so annotations attach. Summary appends
are bounded to 100 findings/64 KiB and explicitly count omitted findings.
Annotations and JSON still represent the full diagnostic set. File identity and
cross-repository summary environment details are in [migration guidance](https://github.com/saltyorg/saltbox-lint/blob/main/docs/rule-migration.md).

`--format sarif` emits a deterministic SARIF 2.1.0 log with registry rule help,
UTF-16 locations, related locations, and versioned finding fingerprints. It
keeps the same findings and exit statuses as JSON. See the
[SARIF guide](https://github.com/saltyorg/saltbox-lint/blob/main/docs/sarif.md)
for local generation, identity behavior, and the optional upload example.
A known limit: once the analysis is done, an interrupt doesn't stop SARIF
rendering, which finishes the log before the command exits; human output
stops.

`saltbox-lint rules` keeps its compact one-rule-per-line listing.
`saltbox-lint rules RULE_ID` uses the same destination-aware width and color
settings as human findings, with readable plain details when redirected.

Explicit `check --fix` edits existing source files. The separate
[`scaffold role`](https://github.com/saltyorg/saltbox-lint/blob/main/docs/scaffolding.md) command previews a minimal validated
defaults/tasks role; explicit `--write` creates its new files without overwriting
existing targets. Supply honest title, author and project URL metadata. Sandbox
uses `Author(s): salty`. No inventory, project marker or template is generated.

Safe whitespace edits preserve
YAML structure, comments, scalar styles/tags, exact Jinja string contents and
non-whitespace tokens. Already-valid formatting stays byte-for-byte unchanged.
The expression rules also support these verified corrections:

- `jinja-conditional-length` wraps violating inline conditionals, including forms
  without `else`, using the existing alignment policy and unchanged tokens.
- `ansible-when-parentheses` groups a complete parsed string condition. Fixes
  support undecorated, single-line plain or quoted scalars, including list items.
  Typed YAML booleans, anchors, tags and block conditions retain guidance only.
- `jinja-redundant-conditional-parentheses` removes complete outer result groups
  around standalone output conditionals with `else`. Tuples, call/filter/operator
  groups, nested branch groups, literal text and whitespace controls are preserved.
- `ansible-when-list` splits a standalone, undecorated plain `when` field only
  when every top-level conjunction operand is known to produce a boolean. It
  preserves operand order, short circuiting and explicit groups. Boolean literals,
  comparisons, negation and supported zero-argument built-in boolean tests can
  qualify. Unknown variables or lookup results used as operands, unknown tests,
  and results modified by filters or conditional expressions do not qualify.
  Existing list items, quoted/block scalars and inline comments retain guidance.

- `docker-healthcheck-shape` converts otherwise valid flow test lists in block
  healthcheck mappings to block lists. Scalar spellings, quotes, types, command
  markers, order and comments are preserved, including line-local shell allowances.
  Invalid cardinality, missing commands, nulls, collections, aliases, anchors,
  tags, multiline scalars and ambiguous comment/allowance placement remain manual.
- `computed-default-documentation` inserts `# Skip docs` immediately above an
  owner-local computed declaration at a safe block declaration boundary. Existing
  directives and all YAML data remain unchanged; generated inventory documentation
  intentionally excludes the computed value.
- `ansible-source-header` repairs borders, metadata order and the initial document
  marker only when complete existing Title, Author(s), URL and GPL metadata can
  form a header within 20 lines. Metadata values and associated comments are
  retained. Incomplete or ambiguous headers, multiple documents, BOMs and YAML
  directives remain manual. Without a marker after the metadata, ordinary trailing comments
  or blank lines are ambiguous and header repair is declined. Representation fixes
  require consistent LF or CRLF.

Expression fixes use a bounded Jinja grammar: names, literals, direct reads,
subscriptions, calls, filters/tests, comparisons, boolean operators and
conditionals. Arithmetic, tuples, container literals and other unsupported syntax
remain manual. No Python or Ansible runtime dependency is required. Interacting
expression, representation, documentation and layout corrections share one source
edit plan; the planner,
read-only editor endpoint and disk writer rederive the exact authorized
transformation from the original bytes. A preview never authorizes a fix.

Unsupported or uncertain edits remain diagnostics. Tag renames and lookup
semantics require manual edits. `defaults-sections` remains diagnostic-only:
reordering declarations changes the mapping iteration order retained by Ansible.
Section comments are never relabeled over existing values to satisfy ordering.
`examples.yaml` is an optional, gitignored local scratch file for cases that
should fail. To inspect these cases, check an unignored copy and test fixes on
copies. The original remains ignored. Automated tests use committed regression
fixtures in `lint/testdata` and do not require it.

`section-spacing` requires at least one blank line between a three-line section
banner and its variables in defaults, vars, inventory variables and explicitly
selected generic YAML. Custom section titles follow the same spacing policy.
`--fix` inserts only missing separators, before attached documentation comments;
existing blank lines, comment contents and line endings remain unchanged.

## GitHub Action and VS Code

The [shared composite Action](https://github.com/saltyorg/github-actions/tree/v1.3.2/saltbox-lint)
requires an exact stable `version` such as `v0.1.0`, supports
`working-directory` (default `.` relative to
`GITHUB_WORKSPACE`) and newline-separated literal `paths` (default `.`). Blank
lines are ignored and CRLF lists are supported; spaces and shell metacharacters
are literal. Newlines cannot occur inside one path. Paths cannot supply options
such as `--fix`; no arbitrary-argument input exists. Downloads are verified
against exactly one matching SHA-256 entry and checked for the requested binary
version. Unsupported platforms and installation failures exit 2. It needs bash,
curl, tar, awk and sha256sum, as provided by standard Linux GitHub runners.
See the [four consumer templates](https://github.com/saltyorg/saltbox-lint/blob/main/docs/rule-migration.md#four-consumer-workflow-migrations)
for independently selected published Action and linter version tags,
Saltbox facts tests, and nested Sandbox checkout handling.

To adopt [examples/vscode/tasks.json](https://github.com/saltyorg/saltbox-lint/blob/main/examples/vscode/tasks.json), copy or merge
its tasks into `.vscode/tasks.json` in the chosen consumer workspace. Open the
repository root as the workspace folder and put `saltbox-lint` on that host's
PATH. Tasks cover the current saved file, workspace, and an explicitly named
current-file fix. Save before checking/fixing: tasks read disk, not unsaved
editor buffers. Files outside the workspace root are rejected. In WSL or Remote
SSH, open the repository with that VS Code remote connection and install the
Linux binary on the remote host. The process tasks pass literal argv and use an
explicit `--root` matching their problem matcher's workspace-relative paths.
They retain explicit `--format concise`; this stable editor contract never emits
ANSI styling, including when the inherited `--color always` flag is supplied.
No extension or language server is required; no consumer configuration is
installed automatically.

## Contribute and package

Prerequisites: Go from `go.mod`, Node from `extension/.node-version`, npm 11.19.0,
GNU make, Git and bash. `make tools` installs
pinned developer tools under ignored `bin/tools`; Go's build/module caches can
also be populated. `make check` checks
formatting without rewriting files, verifies module tidiness with `go mod tidy
-diff`, runs vet, standard golangci-lint checks, race tests (including the patched
Nuri module and Makefile/editor integrations), GoReleaser configuration
validation, extension build/unit/release checks, and offline documentation links
and platform-table freshness.
Use `make docs-update` to explicitly regenerate the platform table.
CI uses the same gates and additionally lints the workflows and examples with
the shared `saltyorg/github-actions/jactionlint` action.

Local and native Go checks use current tracked and nonignored untracked project
sources through `tools/go-check.mjs`. Go applies the current target and build
constraints; nested modules, vendor, testdata and hidden directories keep their
normal Go boundaries. Installed developer dependencies do not add packages to
vet, lint or tests. The tidiness check copies current source files, embedded
assets, local module replacements and existing module boundary files into a
temporary directory. It removes that directory after success or failure and
reports genuine `go.mod` and `go.sum` differences without rewriting the
originals. Leading `--only=PACKAGES` or `--except=PACKAGES` options split the
package list: native CI runs `lint`'s race tests in a step of their own, while
`make check` runs every package in one race run. Published source uses its
`SOURCE-PROVENANCE.json` input inventory when no project Git inputs are available.
These development checks reuse the release probe's process ownership helper;
Windows requires PowerShell 7 to launch commands in its kill-on-close Job.

CI runs native source checks independently of Linux packaging on Linux, macOS,
and Windows, each on amd64 and arm64. Every target runs the CGO-free Go suite,
patched Nuri tests, vet, pinned golangci-lint, extension type/build/unit checks,
and extension release/staging tests. Race suites run on all targets except
Windows arm64, where Go has no race runtime. A shared matrix also runs packaged
CLI (from both standalone archives and VSIXs) and installed VSIX acceptance at
the minimum/current editor versions;
Linux runners additionally test both Alpine packages under native musl.
Matrix failures do not cancel other targets. Integration tests check that the
matrix covers every GoReleaser target. Native CLI probes verify archive checksums
and archive/VSIX binary equality, highlighting, Unicode/CRLF formatting, stdin
overlays, operational errors, non-mutating diffs, fixes, and idempotence.

`CI required` succeeds only when packaging, every native source check, and every
packaged acceptance job succeed. Agents must inspect this evidence for the exact
release commit before reporting production readiness, as required by `AGENTS.md`.
Local Linux success alone does not
establish Windows or macOS correctness. Source formatting, module tidiness,
workflow/release configuration validation, and the offline source rebuild
that byte-compares every shipped CLI binary remain
centralized checks. The GNU/Linux Makefile harness, POSIX process/permission
tests, and Windows-specific process tests exercise their applicable platforms;
opt-in corpus and performance qualification are outside the ordinary CI suite.

The production highlighter uses embedded Ansible/Jinja grammars, dark/light
themes, and a frozen Ansible module catalog. Normal checks and builds require no
Ansible or Python runtime. Maintainers can explicitly refresh the catalog with
`make catalog`, which uses the Saltbox-managed `ansible-doc` and
`ansible-galaxy` wrappers without running modules, roles, or playbooks.

`make build` completes `make check` before building `bin/saltbox-lint` with
CGO disabled. `make snapshot` completes the same gate and creates six native CLI
archives, eight VSIXs, corresponding source and checksums in ignored `dist/`.
It publishes nothing.
`make build VERSION=1.2.3` injects an explicit local version. The release workflow
packages through GoReleaser and publishes validated GitHub assets and all eight
Marketplace VSIXs only when an exact stable version tag is explicitly pushed
for an authorized release. Marketplace upload follows GitHub source publication
and uses Azure workload identity federation. The
[v0.1.0 release](https://github.com/saltyorg/saltbox-lint/releases/tag/v0.1.0) is
published; local snapshots publish nothing.

See [rule authoring](https://github.com/saltyorg/saltbox-lint/blob/main/docs/rule-authoring.md),
[adoption and migration guidance](https://github.com/saltyorg/saltbox-lint/blob/main/docs/rule-migration.md),
[contributing](https://github.com/saltyorg/saltbox-lint/blob/main/docs/contributing.md),
[release validation](https://github.com/saltyorg/saltbox-lint/blob/main/docs/extension-release.md),
and [contributor instructions](https://github.com/saltyorg/saltbox-lint/blob/main/AGENTS.md).
Historical research, terminal measurements and extension qualification reports
are not published in this repository. Current tests and the exact-commit CI
record provide validation evidence for their documented scope.
