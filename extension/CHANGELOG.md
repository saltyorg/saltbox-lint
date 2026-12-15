# Changelog

## Unreleased

- **Breaking:** the extension now requires VS Code 1.109 or newer, up from
  1.100. VS Code 1.109 is the first release with `@parcel/watcher` 2.5.6; the
  2.5.1 watcher in older releases could crash on Windows and lose file events.
  Older editors stay on the 0.4.x releases, which VS Code keeps offering to
  them.
- Closed files of a source root outside the workspace folders no longer keep
  stale findings when VS Code's file watcher misses a change to them or to a
  file they read. Those files are compared when the window regains focus and
  when a file inside that root is saved, and the changed ones are rechecked
  with their dependents; unchanged files start no check. A new file whose
  creation event was missed still needs Check Workspace.
- A rejected Saltbox Lint response is now reported with the check it failed,
  where in the response it failed, and the response's size and SHA-256
  digest, instead of only "Invalid Saltbox Lint response". The report quotes
  no findings, edits or source text.
- A template alias whose target is in a different role or template
  directory no longer makes the editor reject, as an invalid response, every
  check that reads the alias's or the target's role directory, whole-folder
  scans included. This covers an alias in one role linking to another role
  (`roles/a/templates/x.j2` to `roles/b/templates/config`), to a template
  directory outside roles (`roles/a/templates/x.j2` to
  `templates/shared-config`), and an alias outside roles linking into a role
  (`templates/x.j2` to `roles/b/templates/config.j2`). The CLI now records
  each alias as a member only of the directory where it is spelled.
- An open file now keeps refreshing when a file its own check read changes,
  even after a background workspace scan. The scan replaced the open file's
  recorded reads with those of its saved analysis, which can differ: a
  template opened through an alias in another role reads that role's tasks,
  but the scan of the canonical template does not, so a later task change
  left the template's findings stale. Only the open file's own accepted
  check is kept; a scan still refreshes a saved result standing in for a
  pending or failed check, and a closed tab's result.
- Add `role-metadata-required`: once a project has role metadata of its own
  (any `roles/<role>/meta/saltbox_role.yml` or `roles_retired/<role>.yml`),
  each role that loops over `<role>_instances` in its tasks, or reads
  `<role>_name` or a `<role>_role_paths_` variable directly or through a
  `role_var` lookup, needs its own `meta/saltbox_role.yml`. A project without
  metadata gets no findings, so Saltbox and Sandbox are checked only after
  each has migrated; Sandbox's gate is its own metadata, not Saltbox's. Each
  role is reported once, at its first such use in path order, whichever of
  its files is checked.
- `nonstandard_roles` in `.saltbox-lint` now exempts the roles it lists from
  `role-metadata-required`. An entry that exempts nothing is reported in
  `.saltbox-lint` on whole-project checks, unless a file of the role has an
  error that keeps its uses from being read.
- A `mount_appdata` entry is no longer reported as matching no mount while a
  role with metadata that it applies to has defaults or tasks with a YAML
  error, or metadata that isn't valid schema 1: the mount may be in the file
  that can't be read. Errors in roles without metadata, which the rule never
  checks, don't hold entries back.

## 0.4.0 (2026-12-13)

- Check `announcements.yml` at the root of Saltbox and Sandbox against
  Saltbox's announcements contract version 1 (`schema/announcements.v1.md`):
  - `announcements-file` reports what the contract's YAML rules refuse
    (impossible dates, `0b_`, unknown tags, plain `<<` and `=` values,
    duplicate keys, a list or mapping as a key, a second document), a root
    that is not a mapping, fields of the wrong type, files that are not UTF-8
    or exceed 1 MiB, and a `schema:` other than 1.
  - It also reports sb's reader limits: more than 100,000 nodes copied
    through aliases, nesting deeper than 23,000 levels or 255 brackets, and
    an alias inside its own anchor (`x: &a [*a]`).
  - `announcements-entry` reports missing or blank `date`, `title` and
    `message`, dates that are not real `YYYY-MM-DD` dates, repeated date and
    title pairs, unknown keys and merge keys in an entry, legacy
    `required_folder` and `required_file` values, and a required migration
    without a tag. Each `message` is read with sb's own Markdown code
    (pulldown-cmark, compiled into the same WebAssembly module): HTML, which
    sb shows as text, and reference links to labels the message doesn't
    define are reported as sb reports them.
  - `announcements-conditions` reports every malformed condition (the first
    problem of each value): kinds, nesting and count limits, value types,
    paths, placeholders and role names. Pattern components are read with
    sb's own regex code (Rust's regex, compiled to WebAssembly and bundled
    with the linter), so a regex that doesn't compile, compiles to more than
    64 KiB or nests too deep is reported as sb reports it. A `folder_match`
    or `file_match` whose components are all plain is reported, and
    `check --fix` renames it to `folder` or `file`.
  - A `variable` condition names a variable `localhost.yml` may set. A value
    that isn't a variable name (an ASCII letter or `_`, then letters, digits,
    `_` and `-`, at most 255 bytes) is `ANN-C060`; a name no role knows
    isn't reported.
  - `announcements-role` reports a role named by a condition of Saltbox's or
    Sandbox's own file that has no valid schema 1 metadata, looked up as that
    repository's Ansible finds roles (Sandbox through `--saltbox-root` or
    `SALTBOX_LINT_SALTBOX_ROOT`). Saving role metadata checks
    `announcements.yml` again.
  - Whether `migration.tag` is one of the repository's tags (`ANN-E031`) is
    left to `sb announcements check`, which reads Saltbox's tags cache.
  - Each message ends with the contract's problem code, such as
    `[ANN-F010]`; SARIF results also carry it as the `code` property.
- `role-metadata-schema` reports a role metadata file with more than one
  YAML document, which sb refuses.
- `role-metadata-schema` reports a `renamed_from` old name that another key
  or another live role also lists, or that is a variable in use: a key a
  role's metadata owns, the listing role's own included, or a `renamed_from`
  key. A message about a Saltbox role names its metadata file.
- In other YAML files, a mapping key that is an alias to a list or a mapping
  is a `yaml-syntax` error, as Ansible's loader refuses it (an `!!omap` or
  `!!pairs` item's own key aside).
- `paths-role-var` allows a role's own per-instance location in its defaults'
  Paths section, written as
  `lookup('role_var', '_paths_location', role='<role>')`, so derived paths
  follow a moved instance. The role's own location and folder keys can't
  use it, since `role_var` resolves the location through them, either
  directly or through an alias to an anchored value that holds it; the
  alias is reported. Every other `role_var` call there is still reported.
- `explain` and `scaffold` stop when the command is cancelled.
- Human output shows a 2,000-byte window of a long source line in each
  excerpt instead of the whole line.
- Coloring a long line with many tokens, such as a long YAML flow sequence,
  takes time linear in its length: a 9.6 KB flow sequence took about 10 s
  and now takes 0.1 s. The colors are unchanged.
- Building from source needs Go 1.27.5.

## 0.3.1 (2026-12-10)

- Follow Saltbox's role metadata schema 1 without sidecars:
  - Remove `role-sidecar-include` and `role-sidecar-shape`. An included role's
    keys stay in the including role's defaults, and passing them to the
    include is no longer reported.
  - `role-metadata-schema` reports `sidecars`, `{parent.*}` placeholders and
    `renamed_from` entries with `instance:` through the schema, with a hint
    for each removed form. `paths` needs both `folder` and `location` unless
    it has `shared_with`, and a location starts with `{appdata}/`.
  - `role-renamed-reference` also reports `role_var` lookups that read an old
    name as a per-instance key: such a name is not a rename.
- Update golang.org/x/sys to v0.51.0.

## 0.3.0 (2026-12-09)

- Read Saltbox role metadata (`roles/<role>/meta/saltbox_role.yml` and
  `roles_retired/<role>.yml`) as its own source kind and check it:
  - `role-metadata-schema` validates it against the schema version it names,
    read from the Saltbox tree, plus the rules the schema cannot state.
  - `role-metadata-owned-keys` rejects defaults, vars and inventory
    definitions of variables the metadata owns, and of `renamed_from` names.
  - `role-renamed-reference` rejects reads, task vars, `set_fact` keys and
    `role_var` lookups that use an old name from `renamed_from`.
  - `role-paths-not-in-tasks`, `role-instance-loop`, `role-sidecar-include`
    and `role-sidecar-shape` check role tasks against their metadata.
  - `role-mount-appdata` requires container mounts under
    `server_appdata_path` to go through a `*_paths_location` variable.
    `.saltbox-lint` accepts `mount_appdata` exceptions, each with a reason,
    and `nonstandard_roles`.
  - Metadata-owned variables resolve in `role_var` lookups, and a role with
    metadata but no defaults now owns its variable namespace.
- When checking Sandbox, `check` reads Saltbox's role metadata from
  `--saltbox-root` or `SALTBOX_LINT_SALTBOX_ROOT`, falling back to
  `/srv/git/saltbox` outside CI, so Sandbox cannot redefine variables that
  Saltbox metadata owns.
- `include-loop-var`: loops over `include_tasks`,
  `include_role` and their import forms must set `loop_control.loop_var` to
  a name other than `item`.
- Show quotes and other special characters literally in human output instead
  of as HTML entities such as `&#34;`.
- Editor extension:
  - Activate in a workspace whose root folder has `.saltbox-lint` without
    a workspace search, which a busy workspace could time out.
  - Recheck a newly opened or typed-in file when a `.gitignore` or
    `.git/info/exclude` change lands during its first check, instead of
    showing no diagnostics until the next edit.
  - Refuse References, definition, hover, completion, format and Fix All
    results that return after the root's `.saltbox-lint` marker was removed
    or replaced mid-request.
- Require Go 1.27.4; build with Node 24.23.0. Update glamour to v2.1.0,
  golang.org/x/text to v0.44.0 and x/ansi to v0.12.0.

## 0.2.7 (2026-11-22)

The v0.2.6 tag was never published; its release qualification failed on a
test deadline, and 0.2.7 ships the same changes.

- End `check` output with a one-line summary on stderr when `--format auto`
  selects concise output, such as `No findings in 12 checked files.`, so a
  clean run in a pipe or agent no longer prints nothing. Stdout and explicit
  `--format concise` are unchanged.
- Update lipgloss to v2.1.1, golang.org/x/sys to v0.50.0, jsonschema to
  v6.0.3 and x/ansi to v0.11.10.

## 0.2.5 (2026-10-28)

- Check templates in directory scans, including the default `.`, and in
  `--changed-since` selections, with the same read-only semantics as named
  templates. `check --fix .` still writes only verified YAML fixes; naming a
  template file keeps refusing the batch.
- Publish workspace-scan diagnostics for closed templates and recheck a closed
  template when it or its owning role context changes.
- Accept Jinja arithmetic, concatenation and list and dict literals in template
  expressions. Template tasks with dynamic sources now reduce coverage only
  when they can change template delimiters.
- Report inline ignores that suppress no finding. An ignore after a multi-line
  flow scalar or flow collection now covers every line of that node.
- Keep the healthcheck fix from changing what YAML loads, and verify every fix
  with an independent YAML parser before it is shown or written.
- Make `--diff` and `--fix` agree around ignored lines, match inserted line
  breaks to the edited line, indent `- |` items from their marker, refuse
  hard-linked files and stop duplicating header borders.
- Emit minimal unified diff hunks with three context lines instead of whole
  files.
- Bound parser memory on deeply nested flow YAML and accept trailing whitespace
  before CRLF line breaks.
- Exempt `host_vars/localhost/` directories from duplicate variable checks.
- Select symlinked sources whose target changed, and ignore-file changes above
  a nested root, in `--changed-since`.
- Resolve symlinked GitHub workspaces in annotation paths, escape control and
  bidirectional characters in concise, GitHub and human output, exit 2 when
  help output cannot be written, and keep SARIF locations for unloaded sources.
- Recheck saved UTF-8 BOM files and correct their first-line columns, keep
  stale markers in place while typing, refresh enclosing roots for nested
  workspace folders and read context files off the extension host thread.
- Stop CLI processes when the editor host exits without deactivating.
- Verify the release tag, source identity and checksums before publishing,
  install npm from an integrity-verified tarball and byte-compare source
  rebuilds with the shipped binaries.

## 0.2.4 (2026-10-19)

- Add `exclude_paths` to `.saltbox-lint` for source-root-relative files and folders.
- Apply configuration and Git exclusions to directory scans, tracked files,
  explicit CLI targets and editor buffers, including fixes and formatting.
- Omit excluded declarations from cross-file context and explain excluded
  sources without parsing them. Refresh checks when saved policy changes.
- Accept an empty successful workspace report when all sources are excluded.
- Invalidate cached parent results when a nested workspace uses an aliased
  directory, preserving fresh diagnostics and formatting after ownership changes.
- Keep native query overflow tests independent of JavaScript fixture startup
  while preserving the query deadline, output cap and cleanup assertions.
- Subscribe to public workspace aliases and native source roots so dependency
  changes can invalidate saved results under either resource identity.

## 0.2.3 (2026-10-18)

Versions 0.2.1 and 0.2.2 were not published after release qualification failed.

- Preserve formatting when a delayed deletion notification refers to an already
  verified, unchanged root marker. Keep revocation for actual marker removal,
  replacement and rewrites.
- Join native groups separately from lifetime sockets in guardian crash tests.
  Retain the group-disappearance assertions and existing deadlines.
- Wait for the current root owner and marker probe before reporting readiness,
  including probes that replace pending work. Preserve edited-model rejection.
- Terminate the owned child before sweeping its descendants after native exit.
  Preserve denied signals and require the existing group-closure proof.
- Stop roles without defaults declarations from claiming variable namespaces.
  Continue checking duplicate declarations across defaults, vars and inventories.
- Add directional `namespace_sharing` permissions in `.saltbox-lint`, preserving
  empty marker files and refreshing checks when saved configuration changes.
- Add `# saltbox-lint ignore RULE_ID` for individual YAML findings. Keep other
  rules active and decline automatic edits that would rewrite an ignored line.

## 0.2.0 (2026-10-17)

- Add optional checks while typing with `saltboxLint.checkOnType`, disabled by default.
- Add definition, hover, completion, references and static impact inspection for
  supported `role_var` and `role_web` lookups.
- Add offline rule help, expected-format examples and source freshness status in
  the editor, plus CLI registry JSON and source explanations.
- Add changed-file checks with `--changed-since`, static reference inspection,
  check statistics and validated role scaffolding with preview before creation.
- Add SARIF output for code scanning, including related source locations.
- Add bounded, read-only Jinja template checking and navigation with explicit
  partial-coverage reasons for unsupported syntax and configuration.
- Reject empty Docker port declarations and duplicate variable declarations
  across defaults, vars and inventories. Exclude tasks and user `localhost.yml`
  overrides, and accept owning-role prefixes when namespaces overlap safely.
- Forbid `role_var` lookups in Paths defaults and detect foreign role namespaces.
- Improve large YAML mapping parsing, Unicode/CRLF source positions, alias
  ownership, stale-result handling and joined process cleanup.
- Expand validation to six native source targets and installed packages at both
  configured editor versions, with Alpine CLI probes and vulnerability checks.
- Publish all eight qualified VSIX packages to Marketplace after GitHub source
  publication, using Azure workload identity federation.

## 0.1.0 (2026-09-20)

Published as [v0.1.0](https://github.com/saltyorg/saltbox-lint/releases/tag/v0.1.0)
at commit `e2716109d86c56863c6182d1659f97f379622a3b`.

- Require a `.saltbox-lint` source-root marker for editor diagnostics, fixes and formatting.
- Check Saltbox and Sandbox YAML on open/save or through document/workspace commands.
- Scan marked roots at startup, scope save/watch checks to changed files, and retain
  displayed diagnostics while editing or awaiting replacement results.
- Show cached diagnostics for the active project by default, with an option to
  show all marked projects; preserve background checks and panel focus context.
- Apply verified quick fixes, document Fix All and canonical Format Document edits
  with undo/redo and snapshot validation.
- Run a bundled native CLI beside trusted workspace files, including remote hosts.
- Provide eight platform-specific packages with matching corresponding source.

The GitHub release includes six CLI archives and eight VSIX packages. GitHub
publication does not establish Marketplace availability. Subsequent commits
require their own complete CI validation.
