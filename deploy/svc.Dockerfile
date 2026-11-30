ARG HERMES_BASE
FROM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS static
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

FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab AS service
ARG SVC
COPY --from=static /out/${SVC} /svc
COPY deploy/hermes-image.ref /usr/share/hhub/hermes-image.ref
COPY services/harness-runtime/plugins /hhub-plugins
RUN touch /hhub-empty-env
EXPOSE 9000
ENTRYPOINT ["/svc"]

FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab AS hubctl
COPY --from=static /out/hubctl /out/keydist /usr/local/bin/
ENTRYPOINT ["hubctl"]

FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab AS scripted-model
COPY --from=static /out/scripted-model /scripted-model
EXPOSE 9000
ENTRYPOINT ["/scripted-model"]

FROM ${HERMES_BASE} AS hermes
