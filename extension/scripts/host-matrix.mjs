// @ts-check
import { readFileSync } from "node:fs";

/** @type {{versions: string[], modes: string[]}} */
const matrix = JSON.parse(
  readFileSync(new URL("./host-matrix.json", import.meta.url), "utf8"),
);

export const hostVersions = Object.freeze(matrix.versions);
export const hostModes = Object.freeze(matrix.modes);
