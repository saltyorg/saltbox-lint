#!/bin/bash
# The native half of the cross-check: builds classify and markdown::problems
# for the host with the pinned toolchain (rustup reads rust-toolchain.toml)
# and requires the answers recorded in ../testdata/vectors.txt and
# ../testdata/markdown-vectors.txt, which the Go tests require of
# annregex.wasm. With ANNREGEX_WRITE_VECTORS=1 it rewrites the files instead.
# Builds in a temporary copy, so nothing is written under this directory.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$here/Cargo.toml" "$here/Cargo.lock" "$here/rust-toolchain.toml" "$work/"
cp -R "$here/src" "$here/tests" "$work/"
"$here/fetch-patched.sh" "$work"
cd "$work"
# Nesting 200 deep compiles deeper than a default test thread's stack.
ANNREGEX_VECTORS="${ANNREGEX_VECTORS:-$here/../testdata/vectors.txt}" \
	ANNREGEX_MARKDOWN_VECTORS="${ANNREGEX_MARKDOWN_VECTORS:-$here/../testdata/markdown-vectors.txt}" \
	CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$work/target}" \
	RUST_MIN_STACK=67108864 \
	cargo test --locked --release "$@"
