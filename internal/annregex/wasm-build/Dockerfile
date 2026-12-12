# Builds annregex.wasm. Run through build.sh, which prepares the context
# (this directory's sources plus the patched regex-automata) and exports the
# module; see PROVENANCE.md.
FROM rust:1.100.1-slim-trixie@sha256:391b75c3f92c9be38199a8c5b93a4e05394f1b33e288aac99f327706f918a578 AS build

# The directory the crate is built in. The output doesn't depend on it:
# build.sh's reproducibility check builds once more somewhere else.
ARG BUILD_DIR=/build/annregex
WORKDIR ${BUILD_DIR}

# rust-toolchain.toml names the toolchain and its target; the image must
# carry that toolchain, so a bump of only one of the two stops here.
COPY rust-toolchain.toml .
RUN channel="$(sed -n 's/^channel = "\(.*\)"$/\1/p' rust-toolchain.toml)" \
	&& if [ "$channel" != "$RUST_VERSION" ]; then \
		echo "rust-toolchain.toml pins Rust ${channel:-nothing}, the image carries $RUST_VERSION" >&2; exit 1; \
	fi \
	&& rustup toolchain install \
	&& rustup show active-toolchain

COPY . .
RUN cargo fetch --locked --target wasm32-unknown-unknown
RUN RUSTFLAGS="--remap-path-prefix=${BUILD_DIR}=/annregex --remap-path-prefix=${CARGO_HOME}=/cargo" \
	cargo build --locked --offline --release --target wasm32-unknown-unknown \
	&& cp target/wasm32-unknown-unknown/release/annregex.wasm /annregex.wasm

FROM scratch
COPY --from=build /annregex.wasm /annregex.wasm
