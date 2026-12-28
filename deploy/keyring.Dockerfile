FROM docker.io/library/debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN --mount=type=cache,target=/var/lib/apt/lists,sharing=locked \
    apt-get update && apt-get install -y --no-install-recommends \
      gnome-keyring=42.1-1+b2 dbus-daemon=1.14.10-1~deb12u1 libsecret-tools=0.20.5-3
COPY deploy/keyring.sh /usr/local/bin/hhub-keyring
COPY deploy/keyring-bus.conf /etc/hhub/keyring-bus.conf
ENTRYPOINT ["/bin/sh", "/usr/local/bin/hhub-keyring"]
