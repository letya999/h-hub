FROM docker.io/library/debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN --mount=type=cache,target=/var/lib/apt/lists,sharing=locked \
    apt-get update && apt-get install -y --no-install-recommends \
      gnome-keyring=42.1-1+b2 dbus-daemon=1.14.10-1~deb12u1 libsecret-tools=0.20.5-3
COPY deploy/keyring.sh /usr/local/bin/hhub-keyring
COPY deploy/keyring-bus.conf /etc/hhub/keyring-bus.conf
ENTRYPOINT ["/bin/sh", "/usr/local/bin/hhub-keyring"]
