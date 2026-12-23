# Role metadata fixtures

`saltbox_role.v1.schema.json` is a byte-exact copy of Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
master at 07f6c7f416b7b76e0fef310e8fb081c3f805f5ba, "feat(schema): add role
metadata schema 1 and its conformance corpus", which last changed the file).
`SHA256SUMS` records its sha256. Schema 1 is published and frozen: a change
upstream is a new schema version in a new file, which gets its own copy here.
Tests use it so they run without a Saltbox checkout; the linter itself
always reads the schema from the Saltbox tree it checks.
