import assert from "node:assert/strict";
import { test } from "node:test";
import {
  directoryAdmits,
  roleMetadataPath,
  variableDeclarationPath,
} from "../../src/variable-sources.ts";

test("declaration paths include defaults, vars, inventory and role metadata but exclude tasks and user overrides", () => {
  for (const file of [
    "roles/example/defaults/main.yml",
    "resources/roles/example/vars/nested/main.yaml",
    "roles/example/defaults/main.YML",
    "group_vars/all.yml",
    "host_vars/remote.yml",
    "inventories/prod/group_vars/all.yml",
    "inventory/prod/host_vars/remote.yml",
    "inventory.yml",
    "inventory.yaml",
    "vars.yml",
    "vars.yaml",
    "roles/example/meta/saltbox_role.yml",
    "resources/roles/example/meta/saltbox_role.yml",
    "roles_retired/example.yml",
  ])
    assert.equal(variableDeclarationPath(file), true, file);
  for (const file of [
    "roles/example/tasks/main.yml",
    "roles/example/handlers/main.yml",
    "roles/example/templates/data.yml.j2",
    "tasks/main.yml",
    "localhost.yml",
    "inventories/host_vars/localhost.yml",
    "host_vars/localhost.yml",
    "inventory/prod/tasks/main.yml",
    "roles/example/defaults/data.txt",
    "inventory.yaml.j2",
    "roles/example/meta/main.yml",
    "roles/example/meta/nested/saltbox_role.yml",
    "roles_retired/example.yaml",
    "roles_retired/nested/example.yml",
  ])
    assert.equal(variableDeclarationPath(file), false, file);
});

test("metadata paths are exactly role metadata and retired role files", () => {
  for (const file of [
    "roles/example/meta/saltbox_role.yml",
    "resources/roles/example/meta/saltbox_role.yml",
    "roles_retired/example.yml",
  ]) {
    assert.equal(roleMetadataPath(file), true, file);
    assert.equal(directoryAdmits({ metadata_only: true }, file), true, file);
  }
  for (const file of [
    "roles/example/defaults/main.yml",
    "roles/example/vars/main.yml",
    "roles/example/tasks/main.yml",
    "roles/example/meta/main.yml",
    "roles/example/meta/nested/saltbox_role.yml",
    "roles_retired/example.yaml",
    "roles_retired/nested/example.yml",
    "group_vars/all.yml",
  ]) {
    assert.equal(roleMetadataPath(file), false, file);
    assert.equal(directoryAdmits({ metadata_only: true }, file), false, file);
  }
  assert.equal(
    directoryAdmits(
      { variables_only: true },
      "roles/example/defaults/main.yml",
    ),
    true,
  );
  assert.equal(directoryAdmits({}, "roles/example/tasks/main.yml"), true);
});
