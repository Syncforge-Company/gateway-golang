# Conceitos

Notas de estudo: uma seção por tarefa do plano, com a decisão tomada e o porquê.

## Task 1: esqueleto, configuração e infraestrutura local

- **`cmd/` + `internal/`:** cada programa tem o seu `main.go` em `cmd/`, e todo o resto fica em `internal/`, que o compilador não deixa outro módulo importar. O `main` só monta as peças.
- **Configuração 12-factor:** tudo vem de variáveis de ambiente, lidas uma vez em `config.Load()`. Faltou uma obrigatória ou veio um valor quebrado, o programa para na partida com uma mensagem que diz qual variável, sem mostrar segredo.
- **`errors.Join`:** a validação junta todos os erros de uma vez, para quem configura ver tudo o que falta numa rodada só.
- **`Makefile` como porta única:** `make up`, `make itest`, `make run-api`, `make ctl` escondem os comandos longos do Docker e do Go.
