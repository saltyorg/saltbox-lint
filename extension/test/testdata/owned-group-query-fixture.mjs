// @ts-check
// Node bootstrap control for the owned group query. Ordinary query modes run
// the native Go fixture (process_fixture.go `query`), as the product runs a
// native ps under its one-second deadline. This fixture remains only to show
// that a JavaScript runtime held during bootstrap cannot meet that deadline.
const [mode] = process.argv.slice(2);
if (process.env.SALTBOX_TEST_QUERY_BOOTSTRAP_HOLD === "1") {
  // The negative control holds bootstrap on the owned native stdin pipe.
  await new Promise((resolve, reject) => {
    process.stdin.once("end", () => resolve(undefined));
    process.stdin.once("error", reject);
    process.stdin.resume();
  });
}
if (mode !== "overflow")
  throw new Error(`Unknown owned group query fixture mode: ${mode}`);
process.stdout.write("x".repeat(5 * 1024 * 1024));
