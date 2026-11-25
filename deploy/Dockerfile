# Multi-stage build, adapted from go-blueprint: compile in the Go image, run in a tiny one.
# Build from the repository root: docker build -f deploy/Dockerfile .

FROM golang:1.26-alpine AS build
WORKDIR /src

# Dependencies first: this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Static binary (no cgo), so it runs on distroless without a libc.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# distroless/static: no shell or package manager, runs as a non-root user.
FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build /out/api /api
EXPOSE 8080
ENTRYPOINT ["/api"]
