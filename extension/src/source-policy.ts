import { templatePath, type Identity } from "./identity.ts";

export interface CheckStatus {
  state:
    | "eligible"
    | "checking"
    | "current"
    | "stale"
    | "disabled"
    | "missing-marker"
    | "failed";
  reason: string;
}

export interface DocumentDescriptor {
  readonly scheme: string;
  readonly path: string;
  readonly languageId: string;
  readonly isClosed: boolean;
}

export interface EligibilityInput {
  readonly disposed: boolean;
  readonly trusted: boolean;
  readonly closedTab: boolean;
  readonly hasMarkedRoot: boolean;
  readonly document: DocumentDescriptor;
  readonly owner?: Pick<Identity, "path" | "filename">;
}

export interface StatusInput {
  readonly trusted: boolean;
  readonly document?: DocumentDescriptor;
  readonly hasMarkedRoot: boolean;
  readonly eligible: boolean;
  readonly template: boolean;
  readonly pending: boolean;
  readonly failureMessage?: string;
  readonly hasResult: boolean;
  readonly resultCurrent: boolean;
}

export function isTemplateSource(
  uriPath: string,
  owner?: Pick<Identity, "path" | "filename">,
): boolean {
  return (
    templatePath(uriPath) ||
    (owner !== undefined &&
      (templatePath(owner.path) || templatePath(owner.filename)))
  );
}

export function isEligibleSource(input: EligibilityInput): boolean {
  return (
    !input.disposed &&
    input.trusted &&
    !input.document.isClosed &&
    !input.closedTab &&
    input.document.scheme === "file" &&
    (isTemplateSource(input.document.path, input.owner) ||
      (["yaml", "ansible"].includes(input.document.languageId) &&
        /\.ya?ml$/i.test(input.document.path))) &&
    input.hasMarkedRoot
  );
}

export function isWritableSource(input: EligibilityInput): boolean {
  return (
    isEligibleSource(input) &&
    !isTemplateSource(input.document.path, input.owner)
  );
}

export function computeCheckStatus(input: StatusInput): CheckStatus {
  if (!input.document || !input.trusted || input.document.scheme !== "file") {
    return {
      state: "disabled",
      reason: "A trusted local YAML or template document is required.",
    };
  }
  if (!input.hasMarkedRoot) {
    return {
      state: "missing-marker",
      reason:
        "Opt in by creating a regular .saltbox-lint file in the configured source root. This command does not create it.",
    };
  }
  if (!input.eligible) {
    return {
      state: "disabled",
      reason: "This source is not eligible for checking.",
    };
  }
  if (input.pending) {
    return {
      state: "checking",
      reason: "A check for this source revision is pending.",
    };
  }
  if (input.failureMessage !== undefined) {
    return { state: "failed", reason: input.failureMessage };
  }
  if (input.hasResult) {
    return input.resultCurrent
      ? {
          state: "current",
          reason:
            "The result matches the observed source, root and dependency revisions." +
            (input.template
              ? " Template coverage is bounded and read-only; unsupported grammar is reported as partial coverage."
              : ""),
        }
      : {
          state: "stale",
          reason: "The source, root or dependencies changed after this result.",
        };
  }
  return {
    state: "eligible",
    reason: "This source is eligible and has no current buffer result.",
  };
}
