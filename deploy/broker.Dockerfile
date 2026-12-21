# credential-broker image: the only CGO binary in the project. The
# SQLCipher engine comes from the pinned GHCR base
# (deploy/sqlcipher-base.ref) and links statically, so the runtime
# carries no sqlite/openssl shared libs.
ARG SQLCIPHER_BASE
FROM ${SQLCIPHER_BASE} AS sqlcipher

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build

RUN apk add --no-cache gcc musl-dev openssl-dev openssl-libs-static
RUN mkdir -p /sqlcipher/lib /sqlcipher/include
COPY --from=sqlcipher /lib/libsqlite3.a /sqlcipher/lib/libsqlite3.a
COPY --from=sqlcipher /include/sqlite3.h /sqlcipher/include/sqlite3.h

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY shared ./shared
COPY contracts ./contracts
COPY services/credential-broker ./services/credential-broker
RUN CGO_ENABLED=1 \
    CGO_CFLAGS="-I/sqlcipher/include" \
    CGO_LDFLAGS="-L/sqlcipher/lib -static" \
    go build -tags libsqlite3 -trimpath -o /out/svc \
    ./services/credential-broker

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=build /out/svc /svc
EXPOSE 9000
ENTRYPOINT ["/svc"]
