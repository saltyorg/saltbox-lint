#!/bin/bash
# Fetches regex-automata 0.4.18 from crates.io, checks it against the
# checksum crates.io publishes for it (sb-rust's Cargo.lock has the same),
# applies regex-automata-64bit-state-size.patch, checks the patched file, and
# writes the crate to <crate dir>/patched/regex-automata, where Cargo.toml's
# [patch.crates-io] finds it. Needs bash, curl, sha256sum, tar and patch.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
crate_dir="${1:?usage: fetch-patched.sh <crate dir>}"
name=regex-automata
version=0.4.18
crate_sha256=ad8553b9b26413251cbf30e620595c7a41b3887f03da04579c0e6b0d6a06b4b2
patched_file=src/nfa/thompson/builder.rs
patched_sha256=3b4d0be67b6bac4639f7ccd7b476d9b1af34f539fea272165060f5c19e8a478c
url="https://static.crates.io/crates/${name}/${name}-${version}.crate"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
curl --fail --location --silent --show-error --output "$work/crate.tar.gz" "$url"
echo "${crate_sha256}  $work/crate.tar.gz" | sha256sum --check --quiet
tar -xzf "$work/crate.tar.gz" -C "$work"
patch --directory="$work/${name}-${version}" --strip=1 --forward --batch --no-backup-if-mismatch --quiet \
	<"$here/regex-automata-64bit-state-size.patch"
echo "${patched_sha256}  $work/${name}-${version}/${patched_file}" | sha256sum --check --quiet
rm -rf "$crate_dir/patched/${name}"
mkdir -p "$crate_dir/patched"
mv "$work/${name}-${version}" "$crate_dir/patched/${name}"
