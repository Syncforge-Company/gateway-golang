# Build em etapas, adaptado do go-blueprint: compila na imagem do Go e roda numa imagem mínima.
# Uma imagem leva todos os programas; cada serviço do Compose escolhe o seu entrypoint.
# Rode da raiz do repositório: docker build -f deploy/Dockerfile .

FROM golang:1.26-alpine AS build
WORKDIR /src

# Dependências primeiro: esta camada fica em cache até o go.mod/go.sum mudarem.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Binários estáticos (sem cgo), para rodarem no distroless sem libc.
RUN for cmd in api relay worker scheduler gatewayctl devapp; do \
      CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/$cmd ./cmd/$cmd || exit 1; \
    done

# distroless/static: sem shell nem gerenciador de pacotes, roda com um usuário que não é root.
FROM gcr.io/distroless/static-debian12:nonroot AS gateway
COPY --from=build /out/ /
EXPOSE 8080
ENTRYPOINT ["/api"]
