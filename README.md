<div align="center">

# gateway-golang

**O gateway de cobrança da SyncForge.**
Assinaturas das aplicações da SyncForge por Pix, Pix Automático e boleto,
direto com o banco, sem intermediário.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![RabbitMQ](https://img.shields.io/badge/RabbitMQ-3.13-FF6600?logo=rabbitmq&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)
[![CI](https://github.com/Syncforge-Company/gateway-golang/actions/workflows/ci.yml/badge.svg)](https://github.com/Syncforge-Company/gateway-golang/actions/workflows/ci.yml)

</div>

---

## O que é

Um serviço único de cobrança para todos os produtos da SyncForge. Cada aplicação cuida do produto dela, e o gateway cuida de **receber**:

- **Assinaturas recorrentes,** mensais ou anuais, com teste grátis quando a aplicação quiser. Os planos e os valores são definidos por cada aplicação.
- **A fatura chega sozinha,** por **Pix Automático** (o cliente autoriza uma vez e o débito cai no dia) ou por Pix com vencimento e boleto.
- **O pagamento é reconhecido na hora** pelo aviso do banco, sempre conferido na API do banco antes da baixa.
- **Quem não paga** recebe lembretes, passa por tentativas e é cancelado automaticamente. Pagando, volta como estava.
- **A aplicação é avisada de tudo** por eventos assinados (ativou, pagou, atrasou, cancelou) e decide o que liberar ou restringir.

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

A api, o relay, o worker e o scheduler têm healthcheck no Compose. A api responde o `/healthz`. Os outros três gravam um batimento enquanto o laço deles anda, e `<programa> healthcheck` confere se ele é recente: a imagem não tem shell nem curl, então o próprio binário faz a conferência.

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
cp .env.example .env            # configuração local (não vai para o git)
openssl rand -base64 32         # cole em GATEWAY_MASTER_KEY no .env
openssl rand -hex 16            # cole em GATEWAY_BANK_WEBHOOK_SECRET no .env
make up                         # Postgres e RabbitMQ no Docker
make watch                      # API em localhost:8080, recompilando a cada mudança
```

```bash
curl http://localhost:8080/healthz
# {"database":"up","status":"ok"}
```

O `/healthz` responde **503** quando o banco não responde.

Para o fluxo inteiro (api, relay, worker, scheduler e um receptor de eventos de exemplo), suba tudo no Docker:

```bash
make docker-run
docker compose -f deploy/docker-compose.yml ps   # api, relay, worker e scheduler aparecem "healthy"
```

| Comando | O que faz |
|---|---|
| `make run-api` / `run-relay` / `run-worker` / `run-scheduler` | Roda um programa fora do Docker |
| `make ctl ARGS="apps list"` | A linha de comando das aplicações |
| `make test` | Testes de unidade (`tests/unit`), sem banco nem fila |
| `make test-integration` | Testes de integração (`tests/integration`), com o Postgres e o RabbitMQ do Compose |
| `make test-e2e` | Testes de ponta a ponta (`tests/e2e`) |
| `make itest` | Todos os testes, com o Postgres e o RabbitMQ do Compose |
| `make docker-run` | Sobe tudo no Docker |
| `make down` | Para os containers (os dados ficam nos volumes) |
| `make help` | Lista todos os comandos |

O painel do RabbitMQ fica em [localhost:15672](http://localhost:15672). O usuário e a senha de desenvolvimento estão em `deploy/docker-compose.yml`.

### Variáveis

| Variável | Para quê |
|---|---|
| `GATEWAY_DATABASE_URL`, `GATEWAY_AMQP_URL` | Postgres e RabbitMQ (obrigatórias) |
| `GATEWAY_MASTER_KEY` | Chave mestra (base64 de 32 bytes) que cifra os segredos das aplicações (obrigatória) |
| `GATEWAY_ENV` | `prod` (padrão) ou `dev`, que aceita endereços `http://` locais |
| `GATEWAY_BANK` | `simulated` (padrão) ou `inter` |
| `GATEWAY_BANK_WEBHOOK_SECRET` | Segredo do aviso do banco (`X-Webhook-Secret`); vazio recusa todo aviso |
| `GATEWAY_SIM_BANK_URL` | Onde o worker encontra o banco simulado da api |
| `GATEWAY_TRIAL_DAYS`, `GATEWAY_INVOICE_LEAD_DAYS`, `GATEWAY_GRACE_DAYS`, `GATEWAY_DUE_REMINDER_DAYS`, `GATEWAY_TRIAL_REMINDER_DAYS` | Política padrão (14, 5, 3, 3, `3,1`); a antecedência fica entre 2 e 10 dias |
| `GATEWAY_SMTP_*`, `GATEWAY_ALERT_EMAIL` | E-mails e o alerta da DLQ; sem SMTP, o worker só registra o assunto |
| `GATEWAY_CHECKOUT_URL` | Endereço da tela de checkout: monta a `url` das sessões e é a única origem que o CORS libera (padrão `http://localhost:4200`) |
| `GATEWAY_PUBLIC_URL` | Endereço público do gateway; monta o link do PDF do boleto do Inter (obrigatório com `inter`, `https` em produção) |
| `GATEWAY_INTER_*` | Credenciais e certificado do Banco Inter (veja [Banco Inter](#banco-inter)) |

## Cadastrando uma aplicação

```bash
make ctl ARGS="apps create --slug demo --name Demo --events-url https://demo.example/eventos \
  --sender-name 'Equipe Demo' --reply-to contato@demo.example --panel-url https://demo.example \
  --invoice-description 'Licença de uso do Demo'"
```

O segredo aparece **uma vez**. A aplicação usa essa string como chave do HMAC, nos dois sentidos. `apps rotate-secret demo` gera outro.

## Chamando a API

Toda chamada leva `X-App` e `X-Signature: t=<unix>,v1=<hex HMAC-SHA256(segredo, "<t>.<corpo>")>`, com 5 minutos de janela:

```bash
SECRET='...'; BODY='{"customer":{"name":"Loja","document":"12345678000190","email":"f@loja.example"},"plan":"plus"}'
T=$(date +%s); SIG=$(printf '%s.%s' "$T" "$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | sed 's/^.* //')
curl -X POST localhost:8080/v1/customers/1/trial -H "X-App: demo" -H "X-Signature: t=$T,v1=$SIG" -d "$BODY"
```

| Rota | O que faz |
|---|---|
| `POST /v1/customers/{ref}/trial` | Começa o teste grátis |
| `POST /v1/customers/{ref}/subscribe` | Assina: `pay_method` `invoice` devolve a fatura (Pix ou boleto), `automatic` devolve o QR do Pix Automático. Pedir a fatura com um Pix Automático pendente cancela o pedido pendente; em atraso no Pix Automático, o pedido é recusado (as novas tentativas já estão rodando) |
| `PUT /v1/customers/{ref}/pay-method` | Troca entre Pix Automático e fatura |
| `PUT /v1/customers/{ref}/price` | Preço especial (no Pix Automático, devolve o QR do novo valor) |
| `POST /v1/customers/{ref}/cancel` | Cancela no fim do período |
| `POST /v1/customers/{ref}/migrate` | Traz um cliente que já paga, ativo até `next_due_date` |
| `GET /v1/customers/{ref}/subscription` | Assinatura, faturas e Pix Automático |

O `customer` de qualquer rota pode levar `address` (`street`, `number`, `complement`, `district`, `city`, `state`, `zip`). É opcional, mas o **boleto exige**: pedir boleto sem endereço é 400 `address_required`. O endereço mandado depois (por exemplo, por um cliente em teste) passa a valer para a assinatura dele.

Os eventos chegam no endereço da aplicação, assinados do mesmo jeito, com `X-Event-Id`. A aplicação ignora um `event_id` repetido e descarta um `version` menor que o último que guardou.

### Checkout

Em vez de montar a cobrança na própria tela, a aplicação pode mandar o cliente para a tela de checkout: o backend dela abre uma sessão (assinada) e redireciona o cliente para a `url` devolvida. A tela lê a sessão e escolhe a forma de pagamento nas rotas públicas, que só levam o id aleatório da sessão.

| Rota | Quem chama | O que faz |
|---|---|---|
| `POST /v1/checkout/sessions` | backend da aplicação (HMAC) | Abre a sessão com o cliente, o plano, o preço, as formas e as URLs de volta; devolve `{ id, url, expires_at }` |
| `GET /checkout/sessions/{id}` | tela de checkout | Plano, preço, formas, situação (`open`, `pending`, `completed`, `expired`) e o pagamento |
| `POST /checkout/sessions/{id}/pay` | tela de checkout | Escolhe `pix`, `boleto` ou `automatic` e devolve o QR ou o boleto |

As URLs de volta precisam estar no domínio do painel da aplicação. O contrato completo, com os exemplos de JSON, está em [`docs/checkout.md`](docs/checkout.md).

### Simulando o banco

Com `GATEWAY_BANK=simulated`, a api expõe o que o cliente faria no banco:

```bash
curl -X POST localhost:8080/dev/bank/charges/<bank_charge_id>/pay          # ou /fail, /cancel-by-payer
curl -X POST localhost:8080/dev/bank/recurrences/<id da recorrência>/authorize   # ou /decline, /revoke
```

### Banco Inter

Com `GATEWAY_BANK=inter`, as cobranças saem pelo Banco Inter: o Pix é um Pix com vencimento (`cobv`) e o boleto é o boleto com Pix da Cobrança v3, que traz a linha digitável e um QR do Pix. O Pix Automático ainda não sai pelo Inter: com esse banco, o checkout e a API só oferecem `pix` e `boleto` (`automatic` é 400 `method_not_offered`).

1. No Internet Banking do Inter, em **Minhas integrações**, crie a integração (no sandbox, em [developers.inter.co](https://developers.inter.co), que só cria cobranças das 8h às 20h de Brasília, de segunda a sexta: fora disso o token ainda sai, mas criar uma cobrança fica sem resposta). No sandbox ela já vem com todos os escopos; a de produção passa por uma análise antes de funcionar.
2. Baixe o certificado e a chave e salve em `secrets/inter/inter.crt` e `secrets/inter/inter.key` (a pasta `secrets/` está no `.gitignore`). O Client Secret aparece uma vez só, no download. O certificado do sandbox vale 30 dias; o de produção, um ano. No Docker o gateway roda como o usuário `nonroot` da imagem (uid 65532), que precisa ler a chave: `sudo chown 65532:$(id -g) secrets/inter/inter.key && sudo chmod 640 secrets/inter/inter.key` (o seu grupo continua lendo, para o `make ctl` e o `make test-inter`). Se a pasta `secrets/inter` não existir quando o Compose subir, o Docker a cria como root: crie-a antes.
3. Preencha no `.env` as variáveis comentadas do `.env.example`:

| Variável | Para quê |
|---|---|
| `GATEWAY_INTER_ENV` | `sandbox` ou `prod`; com `GATEWAY_ENV=prod` (o padrão), só `prod`, então o sandbox roda com `GATEWAY_ENV=dev` |
| `GATEWAY_INTER_CLIENT_ID`, `GATEWAY_INTER_CLIENT_SECRET` | Credenciais da integração |
| `GATEWAY_INTER_CERT_FILE`, `GATEWAY_INTER_KEY_FILE` | Certificado e chave do mTLS |
| `GATEWAY_INTER_PIX_KEY` | Chave Pix da conta que recebe |
| `GATEWAY_INTER_ACCOUNT` | Número da conta corrente (só quando a integração tem mais de uma conta) |
| `GATEWAY_INTER_WEBHOOK_TOKEN` | Segredo no caminho do webhook (`openssl rand -hex 32`) |

4. Confira e cadastre os webhooks:

```bash
make ctl ARGS="inter token"                                   # o Inter aceita as credenciais e o certificado?
make ctl ARGS="inter webhooks https://inter.gateway.example"  # cadastra os webhooks do Pix e da Cobrança
make ctl ARGS="inter pagar pix:<txid>"                        # só no sandbox: paga a cobrança (bol:<código> [pix|boleto])
make test-inter                                               # Pix, boleto e cancelamento de verdade no sandbox
```

O Inter chama o webhook com o certificado dele (mTLS) e sem assinar o corpo. Por isso o webhook só pede uma conferência: o gateway consulta a cobrança no Inter e decide pelo que o banco responde, nunca pelo aviso. No Pix, se a cobrança ainda não consta como paga, ele confere também os Pix recebidos com o `txid` dela (pelo menos no valor cobrado), porque o Inter pode demorar a mudar a situação. Em produção, o webhook entra por um domínio próprio no Caddy, que exige o certificado do Inter (o bloco comentado em `deploy/Caddyfile`, com o `ca.crt` de **Certificado Webhook** em `secrets/inter/ca.crt`); o domínio principal responde 404 nesse caminho.

O PDF do boleto o Inter não entrega por link: o gateway o serve em `GET /boletos/<fatura>.pdf`, e é esse link que vai na fatura.

## Estrutura

```text
cmd/                    pontos de entrada: um main.go por programa
  api/  relay/  worker/  scheduler/  gatewayctl/  devapp/
internal/               pacotes do projeto (não importáveis de fora)
  app/                  módulo raiz: monta os módulos, junta as rotas e roda os consumidores
  modules/              um módulo por assunto, cada um com service, repository, controller...
    application/        aplicações cadastradas (inquilinos) e a gatewayctl
    subscription/       assinatura, teste, cancelar, preço, migração; rotas /v1/customers
    autopay/            Pix Automático
    invoice/            faturas e cobranças
    payment/            webhook do banco e a conferência das cobranças
    jobs/               rotinas periódicas e o scheduler
    event/              eventos no outbox
    notification/       e-mails
    delivery/           entrega dos eventos às aplicações
    checkout/           sessões de checkout: a rota da aplicação e as rotas públicas da tela
  entities/             entidades e suas regras: assinatura, fatura, recorrência, aplicação
  utils/                o que 2+ módulos usam: types, functions, constants, errors
  server/               base da API: JSON, erros, autenticação HMAC
  bank/                 porta do banco e os seus adaptadores (simulated/, inter/) e a escolha entre eles (provider/)
  database/             conexão, transação e migrations
  messaging/            outbox, inbox e RabbitMQ
  crypto/               segredo cifrado e assinatura HMAC
  config/  clock/  logging/
  health/               batimento e healthcheck do relay, do worker e do scheduler
  testdb/               apoio aos testes de integração (banco novo e migrado)
tests/e2e/              ponta a ponta: o gateway inteiro com relay, worker e fila
migrations/             SQL versionado
deploy/                 Dockerfile, Compose e Caddyfile
docs/                   arquitetura.md, hexagonal.md e conceitos.md (notas de estudo)
.github/workflows/      CI (ci.yml)
```

Os casos de uso de um módulo ficam em `usecase_*.go`, um arquivo por caso, quando o service ficaria grande. A organização e a ordem entre os módulos estão em [`docs/arquitetura.md`](docs/arquitetura.md#organização-do-código).

Os testes de cada pacote ficam na pasta `tests/` dele, separados pelo que precisam para rodar:

| Pasta | O que testa |
|---|---|
| `tests/unit/` | Só o código, sem banco nem fila. Roda em milissegundos. |
| `tests/integration/` | Com o Postgres ou o RabbitMQ do Compose (repositórios, filas, casos de uso). |
| `tests/e2e/` | De ponta a ponta: em `internal/app/tests/e2e` a API pelo HTTP; em `tests/e2e`, na raiz, o sistema inteiro com relay, worker e fila. |

Como cada pasta de teste é um pacote separado, os testes só enxergam o que o pacote exporta (nomes com maiúscula), como qualquer outro pacote que o usa.

## CI

Todo PR e todo push na `main` rodam o workflow [`.github/workflows/ci.yml`](.github/workflows/ci.yml), com três jobs em paralelo:

| Job | O que confere |
|---|---|
| gofmt, vet e testes de unidade | formatação, `go vet` e os testes de `tests/unit` |
| integração e ponta a ponta | todos os testes, com um Postgres e um RabbitMQ de verdade (as mesmas imagens do Compose) |
| imagem Docker | o build da imagem dos programas |

Para rodar o mesmo localmente: `make vet` e `make itest`.

## Stack

**Go** (`net/http`, `log/slog`) · **PostgreSQL** (`pgx`) · **RabbitMQ** (`amqp091-go`) · migrations com `goose` · **Docker Compose** · **Caddy** para HTTPS.

## Segurança

Este repositório é público. Nenhum segredo entra no git: credenciais, certificados (`.pfx`, `.pem`, `.key`) e `.env` são bloqueados pelo `.gitignore`, e os exemplos usam valores falsos. Se encontrar uma vulnerabilidade, avise a SyncForge de forma privada em vez de abrir uma issue pública.

---

<div align="center">
Feito pela <b>SyncForge</b> · Manaus, AM
</div>
