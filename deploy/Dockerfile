# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod *.go ./
COPY internal ./internal
COPY cmd ./cmd
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/kenya-maps ./cmd/kenya-maps

FROM scratch
LABEL org.opencontainers.image.title="Kenya Maps API" \
      org.opencontainers.image.description="Authenticated HTTP gateway for self-hosted Valhalla routing and Photon geocoding" \
      org.opencontainers.image.source="https://github.com/villefridus-ii-gitau/kenya-maps"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/kenya-maps /kenya-maps
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/kenya-maps"]
