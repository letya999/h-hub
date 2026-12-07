ARG HERMES_BASE
FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS static
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY shared ./shared
COPY contracts ./contracts
COPY internal ./internal
COPY cmd ./cmd
COPY services ./services
COPY test/scripted-model ./test/scripted-model
ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    packages=$(go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./services/... ./cmd/... ./test/scripted-model); \
    packages=$(printf '%s\n' "$packages" | grep -v '/services/credential-broker$'); \
    mkdir /out; go build -trimpath -o /out/ $packages

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS service
ARG SVC
COPY --from=static /out/${SVC} /svc
COPY deploy/hermes-image.ref /usr/share/hhub/hermes-image.ref
COPY services/harness-runtime/plugins /hhub-plugins
RUN touch /hhub-empty-env
EXPOSE 9000
ENTRYPOINT ["/svc"]

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS hubctl
COPY --from=static /out/hubctl /out/keydist /usr/local/bin/
ENTRYPOINT ["hubctl"]

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS scripted-model
COPY --from=static /out/scripted-model /scripted-model
EXPOSE 9000
ENTRYPOINT ["/scripted-model"]

FROM ${HERMES_BASE} AS hermes

FROM hermes AS harness-artifacts
ARG HERMES_BASE
COPY services/harness-runtime/export-skills.sh /tmp/export-skills.sh
RUN sh /tmp/export-skills.sh "$HERMES_BASE" /tmp/hhub-skill-bundle

FROM service AS tool-hub
COPY --from=harness-artifacts /tmp/hhub-skill-bundle /usr/share/hhub/skill-bundle
COPY recipes/ /usr/share/hhub/recipes/

FROM service AS harness-runtime
LABEL org.hhub.runtime.mounts='{"session":"/var/tmp","tmpfs":{"/tmp":"rw,noexec,nosuid,size=16m","/var/tmp/skills":"ro,nodev,noexec,nosuid,mode=0555,size=1m","/opt/hermes/skills":"ro,nodev,noexec,nosuid,mode=0555,size=1m","/opt/hermes/optional-skills":"ro,nodev,noexec,nosuid,mode=0555,size=1m","/opt/data":"rw,nodev,noexec,nosuid,uid=65534,gid=65534,mode=0700,size=64m"},"assets":{"/var/tmp/plugins":"hhub-plugins","/var/tmp/.env":"hhub-empty-env","/var/tmp/.op.env":"hhub-empty-env"}}'
