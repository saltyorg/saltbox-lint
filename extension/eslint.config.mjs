import tseslint from "typescript-eslint";

/** @type {import('eslint').Linter.RulesRecord} */
const promiseRules = {
  "@typescript-eslint/no-floating-promises": [
    "error",
    {
      ignoreVoid: false,
      checkThenables: true,
      allowForKnownSafeCalls: [
        // Node owns test registration failures. Only its ambient module
        // symbol is exempt; local functions named test remain checked.
        { from: "package", name: "test", package: "node:test" },
      ],
    },
  ],
  "@typescript-eslint/no-misused-promises": "error",
  "@typescript-eslint/await-thenable": "error",
  "@typescript-eslint/no-confusing-non-null-assertion": "error",
  "@typescript-eslint/no-non-null-asserted-optional-chain": "error",
};

const helpers = ["scripts/*.mjs", "test/*.test.mjs", "test/testdata/*.mjs"];

/** @param {string[]} files @param {string} project @returns {import('eslint').Linter.Config} */
function typedProject(files, project) {
  return {
    files,
    linterOptions: { reportUnusedDisableDirectives: "error" },
    languageOptions: {
      parser: tseslint.parser,
      parserOptions: {
        project,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    plugins: { "@typescript-eslint": tseslint.plugin },
    rules: promiseRules,
  };
}

export default [
  typedProject(["src/**/*.ts", "test/**/*.ts"], "./tsconfig.json"),
  typedProject(helpers, "./tsconfig.helpers.json"),
  {
    basePath: "..",
    ...typedProject(["tools/setup-npm.mjs"], "./tsconfig.helpers.json"),
  },
];
