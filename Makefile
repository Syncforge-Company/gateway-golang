# Comandos do gateway. Adaptado do go-blueprint.
# make help lista tudo.

# Carrega o .env (se existir) e exporta as variáveis para os comandos abaixo.
-include .env
export

COMPOSE := docker compose -f deploy/docker-compose.yml
CMDS    := $(notdir $(wildcard cmd/*))

.DEFAULT_GOAL := help

## help: lista os comandos
help:
	@grep -hE '^## ' $(MAKEFILE_LIST) | sed 's/## //' | column -t -s ':'

## build: compila todos os programas de cmd/ em bin/
build:
	@echo "Compilando: $(CMDS)"
	@mkdir -p bin
	@for c in $(CMDS); do go build -o bin/$$c ./cmd/$$c || exit 1; done

## run: roda a API (precisa do make up e do .env)
run: run-api

## run-api: roda a API
run-api:
	@go run ./cmd/api

## run-relay: roda o relay (outbox → RabbitMQ)
run-relay:
	@go run ./cmd/relay

## run-worker: roda os consumidores das filas
run-worker:
	@go run ./cmd/worker

## run-scheduler: roda as rotinas periódicas
run-scheduler:
	@go run ./cmd/scheduler

## ctl: linha de comando das aplicações, ex.: make ctl ARGS="apps list"
ctl:
	@go run ./cmd/gatewayctl $(ARGS)

## watch: roda a API e recompila a cada mudança (air)
watch:
	@if ! command -v air > /dev/null; then \
		echo "Instalando o air..."; \
		go install github.com/air-verse/air@latest; \
	fi
	@air

## up: sobe o Postgres e o RabbitMQ
up:
	@$(COMPOSE) up -d --wait postgres rabbitmq

## down: para os containers (os dados ficam nos volumes)
down:
	@$(COMPOSE) --profile app --profile dev down

## docker-run: sobe tudo no Docker (api, relay, worker, scheduler e devapp)
docker-run:
	@$(COMPOSE) --profile app --profile dev up -d --build

## docker-down: o mesmo que down
docker-down: down

## logs: acompanha os logs dos containers
logs:
	@$(COMPOSE) --profile app --profile dev logs -f

## test: testes de unidade (as pastas tests/unit, sem banco nem fila)
test:
	@go test $$(go list ./... | grep /tests/unit)

## test-integration: testes de integração (tests/integration), com o Postgres e o RabbitMQ do Compose
test-integration: up
	@go test -count=1 -p 1 $$(go list ./... | grep /tests/integration)

## test-e2e: testes de ponta a ponta (tests/e2e), a API inteira e o sistema com relay e worker
test-e2e: up
	@go test -count=1 -p 1 $$(go list ./... | grep /tests/e2e)

## test-inter: testes contra o sandbox do Banco Inter (precisa das variáveis GATEWAY_INTER_* no .env; o sandbox só funciona das 8h às 20h, em dia útil)
test-inter:
	@GATEWAY_INTER_SANDBOX=1 GATEWAY_INTER_CERT_FILE="$(abspath $(GATEWAY_INTER_CERT_FILE))" GATEWAY_INTER_KEY_FILE="$(abspath $(GATEWAY_INTER_KEY_FILE))" go test -count=1 -v ./internal/bank/inter/tests/integration/

## itest: todos os testes, com o Postgres e o RabbitMQ do Compose (um pacote por vez, cada um recria o banco de teste)
itest: up
	@go test -count=1 -p 1 ./...

## vet: análise estática e formatação
vet:
	@test -z "$$(gofmt -l .)" || (echo "Arquivos fora do gofmt:"; gofmt -l .; exit 1)
	@go vet ./...

## clean: apaga os binários e a saída do air
clean:
	@rm -rf bin tmp build-errors.log

.PHONY: help build run run-api run-relay run-worker run-scheduler ctl watch up down docker-run docker-down logs test test-integration test-e2e itest vet clean
