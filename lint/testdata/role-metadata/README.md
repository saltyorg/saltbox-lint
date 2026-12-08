# Role metadata fixtures

`saltbox_role.v1.schema.json` is provisional. It is Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
`feat/role-metadata` at c71f982) with the tightening decided on 2026-12-08
applied by hand, as described for Saltbox's unpushed commit eb5992f63:

- `$id` is the raw.githubusercontent.com URL on `master`;
- `schema` is `type: integer` with `const: 1`;
- `renamed_from` entries are only the mapping `{name, instance?}`.

When that Saltbox commit is pushed, replace this file with a copy of it and
check that its sha256 and the tests agree. `SHA256SUMS` records the file as it
is here. Tests use it so they run without a Saltbox checkout; the linter itself
always reads the schema from the Saltbox tree it checks.
