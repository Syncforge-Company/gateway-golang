# Multi-stage build, adapted from go-blueprint: compile in the Go image, run in a tiny one.
# One image carries every program; each Compose service picks its entrypoint.
# Build from the repository root: docker build -f deploy/Dockerfile .

FROM golang:1.26-alpine AS build
WORKDIR /src

# Dependencies first: this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Static binaries (no cgo), so they run on distroless without a libc.
RUN for cmd in api relay worker scheduler gatewayctl devapp; do \
      CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/$cmd ./cmd/$cmd || exit 1; \
    done

# distroless/static: no shell or package manager, runs as a non-root user.
FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=build /out/ /
EXPOSE 8080
ENTRYPOINT ["/api"]
