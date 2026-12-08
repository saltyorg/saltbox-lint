// Matches the backend's declaration source kinds without reading file contents.
export function variableDeclarationPath(file: string): boolean {
  if (!/\.(?:yml|yaml)$/i.test(file)) return false;
  const parts = file.split("/");
  const roleStart = parts[0] === "resources" ? 1 : 0;
  // Role metadata defines owned variables, so it is declaration context too.
  if (parts.length === 2 && parts[0] === "roles_retired")
    return parts[1].endsWith(".yml");
  if (
    parts.length === roleStart + 4 &&
    parts[roleStart] === "roles" &&
    parts[roleStart + 2] === "meta"
  )
    return parts[roleStart + 3] === "saltbox_role.yml";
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
