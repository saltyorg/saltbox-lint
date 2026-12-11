# Builds annregex.wasm. Run through build.sh, which prepares the context
# (this directory's sources plus the patched regex-automata) and exports the
# module; see PROVENANCE.md.
FROM rust:1.100.0-slim-trixie@sha256:24516ae4487ab804e3db145c93f7240e58e225587ab9b7c62ea31a218727bf67 AS build

RUN rustup target add --toolchain 1.100.0 wasm32-unknown-unknown

# The directory the crate is built in. The output doesn't depend on it:
# build.sh's reproducibility check builds once more somewhere else.
ARG BUILD_DIR=/build/annregex
WORKDIR ${BUILD_DIR}
COPY . .
RUN cargo fetch --locked --target wasm32-unknown-unknown
RUN RUSTFLAGS="--remap-path-prefix=${BUILD_DIR}=/annregex --remap-path-prefix=${CARGO_HOME}=/cargo" \
	cargo build --locked --offline --release --target wasm32-unknown-unknown \
	&& cp target/wasm32-unknown-unknown/release/annregex.wasm /annregex.wasm

FROM scratch
COPY --from=build /annregex.wasm /annregex.wasm
