# Role metadata fixtures

`saltbox_role.v1.schema.json` is a byte-exact copy of Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
`feat/role-metadata` at ad1921cc01fea498c01b3758c51e131d29420db2, "feat(schema):
drop sidecars and renamed_from's instance form from schema 1", which last
changed the file). `SHA256SUMS` records its sha256. Schema 1 is meant to be
frozen once published; until then this copy follows the branch, and after it
a change upstream is a new schema version in a new file, which gets its own
copy here.
Tests use it so they run without a Saltbox checkout; the linter itself
always reads the schema from the Saltbox tree it checks.
