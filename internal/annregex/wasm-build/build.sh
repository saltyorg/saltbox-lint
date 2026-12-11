#!/bin/bash
# Rebuilds annregex.wasm bit for bit in the pinned Rust image.
#
#   build.sh            write ../annregex.wasm
#   build.sh <path>     write the module to <path>
#   build.sh --check    rebuild into a temporary file and compare it with
#                       ../annregex.wasm and the sha256 in PROVENANCE.md
#
# ANNREGEX_BUILD_DIR sets the directory the crate is built in inside the
# container (default /build/annregex); the module must not depend on it.
# Needs Docker with BuildKit, and bash, curl, sha256sum, tar and patch for
# fetch-patched.sh. Image and context names are unique per run, so parallel
# builds on one host don't collide.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
committed="$here/../annregex.wasm"
check=false
out="$committed"
case "${1:-}" in
--check) check=true ;;
"") ;;
*) out="$1" ;;
esac

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
context="$work/context"
mkdir -p "$context" "$work/out"
cp "$here/Cargo.toml" "$here/Cargo.lock" "$here/rust-toolchain.toml" "$here/Dockerfile" "$context/"
cp -R "$here/src" "$context/src"
"$here/fetch-patched.sh" "$context"

# No cache: every run proves the module from the pinned inputs alone.
docker build --quiet --no-cache \
	--build-arg "BUILD_DIR=${ANNREGEX_BUILD_DIR:-/build/annregex}" \
	--output "type=local,dest=$work/out" \
	"$context" >/dev/null

built="$work/out/annregex.wasm"
sum="$(sha256sum "$built" | cut -d' ' -f1)"
if $check; then
	# shellcheck disable=SC2016 # the backticks are Markdown, not a command
	recorded="$(sed -n 's/^- annregex\.wasm sha256: `\([0-9a-f]\{64\}\)`$/\1/p' "$here/PROVENANCE.md")"
	if [[ "$sum" != "$recorded" ]] || ! cmp -s "$built" "$committed"; then
		printf 'annregex.wasm drifted: rebuilt %s, committed %s, PROVENANCE.md records %s\n' \
			"$sum" "$(sha256sum "$committed" | cut -d' ' -f1)" "${recorded:-nothing}" >&2
		exit 1
	fi
	printf 'annregex.wasm rebuilt bit for bit: %s\n' "$sum"
	exit 0
fi
cp "$built" "$out"
printf '%s  %s\n' "$sum" "$out"
