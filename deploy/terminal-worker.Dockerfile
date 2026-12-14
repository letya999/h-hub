# The terminal profile carries cellinit, bash and four language
# toolchains: python3 with uv, Node.js 26, Go and Rust with an offline
# crate cache. One image serves every language so layers and page cache
# are shared across all workers on the host.
FROM node:26-bookworm-slim@sha256:4a5807762790d6e489c993634938788d597859e636be4c5219f4f3690119ba2f AS nodetoolchain
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS gotoolchain

FROM rust:1-bookworm@sha256:e8e9a26557403bec5a37ba8b0c3f57ec0992f984ade7dee820071ab418a86b85 AS rustcache
WORKDIR /warm
RUN printf '[package]\nname = "warm"\nversion = "0.1.0"\nedition = "2021"\n\n[dependencies]\nserde = { version = "1", features = ["derive"] }\nserde_json = "1"\nclap = { version = "4", features = ["derive"] }\nanyhow = "1"\nthiserror = "2"\n' > Cargo.toml \
 && mkdir -p src && printf 'fn main() {}\n' > src/main.rs \
 && cargo build -q --release && rm -rf target

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash coreutils git ripgrep jq python3 python3-venv python3-pip ca-certificates gcc libc6-dev \
 && rm -rf /var/lib/apt/lists/* \
 && pip3 install --break-system-packages --no-cache-dir uv \
 && mkdir -p /workspace /run/hhub /cache
COPY --from=binaries /out/cellinit /cellinit
COPY --from=nodetoolchain /usr/local/bin/node /usr/local/bin/node
COPY --from=gotoolchain /usr/local/go /usr/local/go
COPY --from=rustcache /usr/local/cargo /usr/local/cargo
COPY --from=rustcache /usr/local/rustup /usr/local/rustup
RUN mkdir -p /usr/local/cargo/bin \
 && chown 65534:65534 /workspace /cache \
 && chmod 700 /run/hhub /workspace /cache
USER 65534:65534
WORKDIR /workspace
ENTRYPOINT ["/cellinit"]
