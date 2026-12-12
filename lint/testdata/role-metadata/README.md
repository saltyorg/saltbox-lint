# Role metadata fixtures

`saltbox_role.v1.schema.json` is a byte-exact copy of Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
`feat/role-metadata` at 30b2cc8f5b4f63c8711de8fd9bdfc43d6bc12fce, "fix(schema):
require instance names of at least two characters, as Docker does", which last
changed the file; the same bytes at 98267b2faee17d7aa2e263fa87f4434485655e5c). `SHA256SUMS` records its sha256. Schema 1 is meant to be
frozen once published; until then this copy follows the branch, and after it
a change upstream is a new schema version in a new file, which gets its own
copy here.
Tests use it so they run without a Saltbox checkout; the linter itself
always reads the schema from the Saltbox tree it checks.
