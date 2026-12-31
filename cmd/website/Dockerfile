FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/website ./cmd/website
COPY internal/admission ./internal/admission
COPY internal/registry ./internal/registry
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/website ./cmd/website

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/website /website
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/website"]
