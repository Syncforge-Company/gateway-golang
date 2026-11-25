<div align="center">

# gateway-golang

**O gateway de cobrança da SyncForge.**
Assinaturas das aplicações da SyncForge por Pix, Pix Automático e boleto,
direto com o banco, sem intermediário.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![RabbitMQ](https://img.shields.io/badge/RabbitMQ-3.13-FF6600?logo=rabbitmq&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)

</div>

---

## O que é

Um serviço único de cobrança para todos os produtos da SyncForge. Cada aplicação cuida do produto dela, e o gateway cuida de **receber**:

- **Assinaturas recorrentes,** mensais ou anuais, com teste grátis quando a aplicação quiser. Os planos e os valores são definidos por cada aplicação.
- **A fatura chega sozinha,** por **Pix Automático** (o cliente autoriza uma vez e o débito cai no dia) ou por Pix com vencimento e boleto.
- **O pagamento é reconhecido na hora** pelo aviso do banco, sempre conferido na API do banco antes da baixa.
- **Quem não paga** recebe lembretes, passa por tentativas e é cancelado automaticamente. Pagando, volta como estava.
- **A aplicação é avisada de tudo** por eventos assinados (ativou, pagou, atrasou, cancelou) e decide o que liberar ou restringir.
- **Nota fiscal automática (NFS-e)** emitida pelo Sistema Nacional a cada pagamento, quando habilitada.

## Arquitetura

```mermaid
flowchart LR
    apps["Aplicações<br/>da SyncForge"]
    banco["Banco<br/>Pix · Pix Automático · boleto"]
    nfse["Sistema Nacional<br/>NFS-e"]

    subgraph gateway["gateway (Docker Compose)"]
        api["cmd/api<br/>HTTP"]
        relay["cmd/relay<br/>outbox → fila"]
        worker["cmd/worker<br/>consumidores"]
        scheduler["cmd/scheduler<br/>rotinas"]
        pg[("PostgreSQL")]
        mq{{"RabbitMQ"}}
    end

    apps -- "HTTPS + HMAC" --> api
    banco -- "webhook" --> api
    api --> pg
    scheduler --> pg
    pg --> relay --> mq --> worker
    worker --> pg
    worker -- "mTLS + OAuth" --> banco
    worker -- "mTLS (e-CNPJ)" --> nfse
    worker -- "eventos assinados" --> apps
```

Cada programa tem o seu ponto de entrada em `cmd/`, e todos compartilham os pacotes de `internal/`:

| Programa | Papel |
|---|---|
| `cmd/api` | Recebe os pedidos das aplicações e os avisos do banco. Só valida e registra; nada pesado acontece aqui. |
| `cmd/relay` | Lê o *outbox* no Postgres e publica no RabbitMQ, com confirmação do broker. |
| `cmd/worker` | Consome as filas: confere pagamentos, gera faturas, envia e-mails e entrega os eventos às aplicações. |
| `cmd/scheduler` | Dispara as rotinas periódicas (faturas a vencer, lembretes, fim de teste, atrasos), uma vez só mesmo com várias instâncias. |
| `cmd/gatewayctl` | Linha de comando da SyncForge para cadastrar e gerir as aplicações. |

### Aplicações

Cada produto da SyncForge é uma **aplicação** cadastrada no gateway, com:

- o seu segredo, usado para assinar as chamadas nos dois sentidos e guardado cifrado no banco;
- o endereço que recebe os eventos;
- a marca dos e-mails (nome do remetente, responder-para e link do painel);
- a sua política: dias de teste, antecedência da fatura e tolerância, com os padrões do gateway quando não definida.

Uma aplicação só enxerga os próprios clientes: pedir o cliente de outra responde como se ele não existisse.

### Nada se perde, nada se repete

Num sistema de cobrança, "o banco confirmou, mas o aviso sumiu" e "cobrou duas vezes" são os dois piores erros. A entrega de mensagens segue três padrões:

1. **Transactional outbox:** a mudança na fatura e a mensagem a publicar são gravadas na **mesma transação** do Postgres. O `relay` publica depois. Se o RabbitMQ cair, nada se perde: a mensagem espera no banco.
2. **Consumidor idempotente:** cada mensagem tem um id, e cada consumidor anota o que já processou (*inbox*). Reentrega não gera efeito duplicado.
3. **Tentativas com espera e DLQ:** em erro, a mensagem vai para filas de espera com TTL crescente (1 min, 5 min, 30 min, 2 h) e volta para a fila principal. Depois de N falhas, ou num erro permanente, vai para a *dead letter queue* e a equipe recebe um alerta.

### Ciclo de vida da assinatura

```mermaid
stateDiagram-v2
    [*] --> trialing: início do teste
    trialing --> active: pagou ou autorizou
    trialing --> trial_expired: fim do teste
    trial_expired --> active: assinou
    active --> active: renovação paga
    active --> past_due: fatura vencida
    past_due --> active: pagou
    past_due --> canceled: tolerância esgotada
    active --> canceled: cancelou (no fim do período)
    canceled --> active: reassinou ou pagou atrasado
```

## Rodando localmente

Requer **Go 1.26+** e **Docker** com Compose.

```bash
cp .env.example .env   # configuração local (não vai para o git)
make up                # Postgres e RabbitMQ no Docker
make watch             # API em localhost:8080, recompilando a cada mudança
```

```bash
curl http://localhost:8080/healthz
# {"database":"up","status":"ok"}
```

O `/healthz` responde **503** quando o banco não responde.

| Comando | O que faz |
|---|---|
| `make run` | Roda a API uma vez, sem recarga |
| `make test` | Testes de unidade |
| `make itest` | Todos os testes, com o Postgres e o RabbitMQ do Compose |
| `make docker-run` | Sobe tudo no Docker, com a API compilada na imagem |
| `make down` | Para os containers (os dados ficam nos volumes) |
| `make help` | Lista todos os comandos |

O painel do RabbitMQ fica em [localhost:15672](http://localhost:15672). O usuário e a senha de desenvolvimento estão em `deploy/docker-compose.yml`.

## Estrutura

```text
cmd/                 pontos de entrada: um main.go por programa
  api/  relay/  worker/  scheduler/  gatewayctl/  devapp/
internal/            pacotes do projeto (não importáveis de fora)
  billing/           domínio puro: dinheiro, períodos, datas, assinatura e fatura
  apps/  secretbox/  aplicações cadastradas e o segredo cifrado de cada uma
  app/               casos de uso: domínio + transação + outbox
  store/             repositório no PostgreSQL
  outbox/  inbox/    garantias de entrega
  bank/              porta do banco e os seus adaptadores
  notify/            e-mails
  webhooks/          entrega dos eventos às aplicações
  httpapi/  hmacsig/ API HTTP e assinatura das chamadas
  scheduler/         rotinas periódicas com trava distribuída
  platform/          infraestrutura: postgres, rabbitmq, logging
migrations/          SQL versionado
deploy/              Dockerfile e Compose
docs/                arquitetura e notas de estudo
```

Cada pacote tem os testes ao lado do código (`arquivo.go` + `arquivo_test.go`).

## Stack

**Go** (`net/http`, `log/slog`) · **PostgreSQL** (`pgx`) · **RabbitMQ** (`amqp091-go`) · migrations com `goose` · **Docker Compose** · **Caddy** para HTTPS.

## Segurança

Este repositório é público. Nenhum segredo entra no git: credenciais, certificados (`.pfx`, `.pem`, `.key`) e `.env` são bloqueados pelo `.gitignore`, e os exemplos usam valores falsos. Se encontrar uma vulnerabilidade, avise a SyncForge de forma privada em vez de abrir uma issue pública.

---

<div align="center">
Feito pela <b>SyncForge</b> · Manaus, AM
</div>
