# Role metadata fixtures

`saltbox_role.v1.schema.json` is a byte-exact copy of Saltbox's
`schema/saltbox_role.v1.schema.json` (GPL-3.0, saltyorg/Saltbox branch
`feat/role-metadata` at ca1d1b6d48a87bf8ce3835106b49fd8aa1407812; the file was
last changed in eb5992f63, "fix(schema): hold role metadata schema 1 to its
design"). `SHA256SUMS` records its sha256. Schema 1 is frozen; a change upstream
is a new schema version in a new file, which gets its own copy here.
Tests use it so they run without a Saltbox checkout; the linter itself
always reads the schema from the Saltbox tree it checks.
