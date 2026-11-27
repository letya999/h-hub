# The terminal profile carries cellinit, bash and four language
# toolchains: python3 with uv, Node.js 22, Go and Rust with an offline
# crate cache. One image serves every language so layers and page cache
# are shared across all workers on the host.
FROM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -o /out/cellinit ./cmd/cellinit

FROM node:22-bookworm-slim AS nodetoolchain
FROM golang:1.27.4-bookworm AS gotoolchain

FROM rust:1-bookworm AS rustcache
WORKDIR /warm
RUN printf '[package]\nname = "warm"\nversion = "0.1.0"\nedition = "2021"\n\n[dependencies]\nserde = { version = "1", features = ["derive"] }\nserde_json = "1"\nclap = { version = "4", features = ["derive"] }\nanyhow = "1"\nthiserror = "2"\n' > Cargo.toml \
 && mkdir -p src && printf 'fn main() {}\n' > src/main.rs \
 && cargo fetch -q

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash coreutils git ripgrep jq python3 python3-venv python3-pip ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && pip3 install --break-system-packages --no-cache-dir uv \
 && mkdir -p /workspace /run/hhub /cache
COPY --from=build /out/cellinit /cellinit
COPY --from=nodetoolchain /usr/local/bin/node /usr/local/bin/node
COPY --from=gotoolchain /usr/local/go /usr/local/go
COPY --from=rustcache /usr/local/cargo /usr/local/cargo
COPY --from=rustcache /usr/local/rustup /usr/local/rustup
ENV PATH=/usr/local/go/bin:/usr/local/cargo/bin:/usr/local/bin:/usr/bin:/bin \
    RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo
RUN chmod -R a+rX /usr/local/go /usr/local/cargo /usr/local/rustup \
 && mkdir -p /usr/local/cargo/bin \
 && chown -R 65534:65534 /workspace /cache \
 && chmod 700 /run/hhub
USER 65534:65534
WORKDIR /workspace
ENTRYPOINT ["/cellinit"]
