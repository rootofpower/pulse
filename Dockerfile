# syntax=docker/dockerfile:1

# ---- Build stage: full Go toolchain, discarded after the build ----
FROM golang:1.27-alpine AS build
WORKDIR /src

# Download dependencies first. This layer is cached until go.mod/go.sum
# change, so editing code doesn't re-download modules.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

ARG VERSION=dev
# CGO_ENABLED=0 gives a fully static binary that runs on an empty base image.
# -trimpath drops local paths and -s -w strip debug info (smaller binary).
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION}" \
      -o /out/pulse ./cmd/pulse

# ---- Runtime stage: no shell, no package manager, runs as non-root ----
FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/pulse /usr/local/bin/pulse
COPY config.example.yaml /etc/pulse/config.yaml

USER nonroot:nonroot
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/pulse"]
CMD ["-config", "/etc/pulse/config.yaml", "-log-format", "json"]
