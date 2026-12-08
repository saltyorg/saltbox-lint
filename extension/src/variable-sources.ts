// Matches the backend's role metadata source kinds: a role's
// meta/saltbox_role.yml and a retired role's roles_retired/<role>.yml.
export function roleMetadataPath(file: string): boolean {
  const parts = file.split("/");
  const roleStart = parts[0] === "resources" ? 1 : 0;
  if (parts.length === 2 && parts[0] === "roles_retired")
    return parts[1].endsWith(".yml");
  return (
    parts.length === roleStart + 4 &&
    parts[roleStart] === "roles" &&
    parts[roleStart + 2] === "meta" &&
    parts[roleStart + 3] === "saltbox_role.yml"
  );
}

// Matches the backend's declaration source kinds without reading file contents.
export function variableDeclarationPath(file: string): boolean {
  if (!/\.(?:yml|yaml)$/i.test(file)) return false;
  const parts = file.split("/");
  const roleStart = parts[0] === "resources" ? 1 : 0;
  // Role metadata defines owned variables, so it is declaration context too.
  if (roleMetadataPath(file)) return true;
  if (parts.length >= roleStart + 4 && parts[roleStart] === "roles")
    return ["defaults", "vars"].includes(parts[roleStart + 2]);
  const inventory =
    ["group_vars", "host_vars"].includes(parts[0]) ||
    (["inventory", "inventories"].includes(parts[0]) &&
      parts
        .slice(1, -1)
        .some((part) => ["group_vars", "host_vars"].includes(part)));
  if (inventory) return parts.at(-1) !== "localhost.yml";
  return ["inventory.yml", "inventory.yaml", "vars.yml", "vars.yaml"].includes(
    file,
  );
}

// Mirrors the backend's directory modes: a metadata-only observation admits
// only role metadata files, a variables-only one only declaration files.
export function directoryAdmits(
  directory: { variables_only?: true; metadata_only?: true },
  file: string,
): boolean {
  if (directory.metadata_only) return roleMetadataPath(file);
  return !directory.variables_only || variableDeclarationPath(file);
}
