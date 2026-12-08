# Role metadata fixtures

`saltbox_role.v1.schema.json` is a copy of Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
`feat/role-metadata` at c71f982, sha256 in `SHA256SUMS`). Tests use it so they
run without a Saltbox checkout; the linter itself always reads the schema from
the Saltbox tree it checks.
