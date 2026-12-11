# Announcements contract fixtures

Byte-exact copies of Saltbox's announcements contract version 1 (GPL-3.0,
saltyorg/Saltbox branch `feat/role-metadata` at
3c101e583bc602954d9b5263b3ae0c04d59ac5f8):

- `announcements.v1.schema.json` is `schema/announcements.v1.schema.json`;
- `cases/*.yml` are the conformance corpus,
  `schema/conformance/announcements/*.yml`.

`SHA256SUMS` records their sha256, and a test checks it. The semantics page
the corpus belongs to, `schema/announcements.v1.md`, had sha256
c23eaa99681bf1839506876913d6b3c5c76319c9adf1857865db219d2f5ee47a at that
commit; it is not copied. A published contract version is frozen: a change
upstream is a new version with its own files, which get their own copy here.

Tests run every case through the linter as Saltbox's runner
(`schema/conformance/run_announcements.py`) runs it through sb, and check that
the JSON Schema rejects a case's file exactly when an expected problem is one
whose rule the schema states. The linter itself has no copy of the contract:
its rules implement it.
