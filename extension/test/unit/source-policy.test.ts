import assert from "node:assert/strict";
import { test } from "node:test";
import {
  computeCheckStatus,
  isEligibleSource,
  isTemplateSource,
  isWritableSource,
} from "../../src/source-policy.ts";

test("source policy classifies canonical YAML and template owners without VM bundling", () => {
  const yamlDoc = {
    scheme: "file",
    path: "/workspace/roles/a/defaults/main.yml",
    languageId: "yaml",
    isClosed: false,
  };
  const base = {
    disposed: false,
    trusted: true,
    closedTab: false,
    hasMarkedRoot: true,
    document: yamlDoc,
  };
  assert.equal(isEligibleSource(base), true);
  assert.equal(isWritableSource(base), true);
  assert.equal(isTemplateSource(yamlDoc.path), false);

  const aliasToTemplate = {
    ...base,
    owner: {
      path: "config.yaml",
      filename: "C:\\workspace\\roles\\a\\templates\\config.yaml",
    },
  };
  assert.equal(isTemplateSource(yamlDoc.path, aliasToTemplate.owner), true);
  assert.equal(isEligibleSource(aliasToTemplate), true);
  assert.equal(isWritableSource(aliasToTemplate), false);

  assert.equal(isEligibleSource({ ...base, disposed: true }), false);
  assert.equal(isEligibleSource({ ...base, trusted: false }), false);
  assert.equal(isEligibleSource({ ...base, closedTab: true }), false);
  assert.equal(isEligibleSource({ ...base, hasMarkedRoot: false }), false);
  assert.equal(
    isEligibleSource({ ...base, document: { ...yamlDoc, isClosed: true } }),
    false,
  );
  assert.equal(
    isEligibleSource({ ...base, document: { ...yamlDoc, scheme: "untitled" } }),
    false,
  );
});

test("computeCheckStatus distinguishes disabled, missing-marker, checking, failed, current, stale, and eligible", () => {
  const doc = {
    scheme: "file",
    path: "/workspace/roles/a/defaults/main.yml",
    languageId: "yaml",
    isClosed: false,
  };
  const base = {
    trusted: true,
    document: doc,
    hasMarkedRoot: true,
    eligible: true,
    template: false,
    pending: false,
    hasResult: false,
    resultCurrent: false,
  };
  assert.equal(
    computeCheckStatus({ ...base, trusted: false }).state,
    "disabled",
  );
  assert.equal(
    computeCheckStatus({ ...base, hasMarkedRoot: false }).state,
    "missing-marker",
  );
  assert.equal(
    computeCheckStatus({ ...base, eligible: false }).state,
    "disabled",
  );
  assert.equal(
    computeCheckStatus({ ...base, pending: true }).state,
    "checking",
  );
  assert.deepEqual(
    computeCheckStatus({ ...base, failureMessage: "CLI exited 2" }),
    { state: "failed", reason: "CLI exited 2" },
  );
  assert.equal(
    computeCheckStatus({ ...base, hasResult: true, resultCurrent: false })
      .state,
    "stale",
  );
  const currentTemplate = computeCheckStatus({
    ...base,
    template: true,
    hasResult: true,
    resultCurrent: true,
  });
  assert.equal(currentTemplate.state, "current");
  assert.match(currentTemplate.reason, /read-only/);
  assert.equal(computeCheckStatus(base).state, "eligible");
});
