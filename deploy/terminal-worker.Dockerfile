# The terminal profile carries cellinit, bash and four language
# toolchains: python3 with uv, Node.js 26, Go and Rust with an offline
# crate cache. One image serves every language so layers and page cache
# are shared across all workers on the host.
FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS nodetoolchain
FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS gotoolchain

FROM rust:1-bookworm@sha256:ee8a3230f0354f37138a93947f3e75893448215e160623e125340aa2da114b1d AS rustcache
WORKDIR /warm
RUN printf '[package]\nname = "warm"\nversion = "0.1.0"\nedition = "2021"\n\n[dependencies]\nserde = { version = "1", features = ["derive"] }\nserde_json = "1"\nclap = { version = "4", features = ["derive"] }\nanyhow = "1"\nthiserror = "2"\n' > Cargo.toml \
 && mkdir -p src && printf 'fn main() {}\n' > src/main.rs \
 && cargo build -q --release && rm -rf target

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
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
