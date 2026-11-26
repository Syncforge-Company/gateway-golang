# Arquitetura

## Visão geral

```text
  Aplicação A ─┐
  Aplicação B ─┼─ HTTPS + HMAC ─► api ──┐                 ┌─► worker ── eventos assinados ─► aplicações
  ...         ─┘                        │                 │     │      e-mails
                  banco ── webhook ─────┤                 │     └── conferência no banco
                                        ▼                 │
                                   PostgreSQL ── relay ── RabbitMQ
                                        ▲
                                    scheduler (job.<nome> a cada hora)
```

Uma imagem, seis programas:

| Programa | Papel |
|---|---|
| `api` | Recebe as aplicações e os avisos do banco. Valida, grava e põe mensagens no outbox. Roda as migrations na partida. Com o banco simulado, guarda o simulado e o expõe em `/dev/bank`. |
| `relay` | Publica o outbox no RabbitMQ, com confirmação do broker. |
| `worker` | Um consumidor por fila: rotinas, conferências no banco, eventos para as aplicações, e-mails. |
| `scheduler` | Publica `job.<nome>` quando uma rotina vence, uma vez só mesmo com várias instâncias. |
| `gatewayctl` | Linha de comando da SyncForge para cadastrar e gerir as aplicações. |
| `devapp` | Faz o papel de uma aplicação em desenvolvimento: confere o HMAC e registra os eventos. |

O código segue a arquitetura hexagonal (portas e adaptadores): o domínio e os casos de uso não importam HTTP nem o banco de pagamento, e cada programa monta as peças no seu `main`. Passo a passo com um caso de uso inteiro em [`hexagonal.md`](hexagonal.md).

## Aplicações e isolamento

- Cada aplicação é um inquilino: `slug`, segredo (cifrado com AES-256-GCM pela chave mestra), endereço dos eventos, marca dos e-mails e política.
- Toda chamada se identifica com `X-App` e é assinada com o segredo da aplicação. Desconhecida, desativada ou com a assinatura errada: o mesmo 401.
- Toda consulta de cliente leva o `application_id` no `WHERE`. O cliente de outra aplicação responde 404, como se não existisse.
- Os eventos de um cliente só vão para o endereço da aplicação dele, assinados com o segredo dela.

## Filas e routing keys

Exchange `gateway.events` (topic). Cada fila tem quatro filas de espera (`.retry.1m`, `.5m`, `.30m`, `.2h`), que devolvem a mensagem por TTL, e uma `.dlq`.

| Fila | Routing keys | Dono |
|---|---|---|
| `gateway.billing` | `job.*` | as rotinas (`generate_invoices`, `send_reminders`, `expire_trials`, `mark_overdue`, `cancel_overdue`, `end_canceled_periods`, `retry_charges`, `expire_authorizations`, `reconcile`) |
| `gateway.charges` | `charge.verify`, `recurrence.verify` | conferência no banco |
| `gateway.webhooks` | `subscription.*`, `invoice.*` | entrega às aplicações |
| `gateway.emails` | `subscription.*`, `invoice.*` | e-mails |

## Ciclo de vida

```text
trialing ──autorizou o Pix Automático / pagou──► active ──fatura vencida / débito falhou──► past_due
   │                                              ▲  │                                       │
   └─fim do teste─► trial_expired ──assinou───────┘  └─cancelou─► (fim do período) canceled ◄┘ tolerância ou
                                                                        │                       tentativas esgotadas
                                                                        └──pagou atrasado / reassinou──► active
```

A fatura é `open`, `paid` ou `canceled`. Uma fatura cancelada que o banco diz que foi paga vira paga: dinheiro recebido nunca é ignorado.

## Pix Automático

- A recorrência (`pending`, `authorized`, `declined`, `revoked`, `canceled`) autoriza um **valor fixo**. Só uma viva por assinatura, garantido por um índice único parcial.
- No teste, com 3 dias ou mais, o QR só autoriza e o primeiro débito cai no fim do teste. Com menos, ou fora do teste, o mesmo QR paga o primeiro período.
- A fatura de cada período vai ao banco com a antecedência da política (2 a 10 dias). Sem autorização, ou tarde demais, o período sai como fatura avulsa.
- Débito sem saldo: `past_due` e até 3 novas tentativas, uma por dia, em até 7 dias. Esgotadas, `canceled`.
- Mudar o valor cancela a recorrência antiga no banco antes de criar a nova: o valor velho nunca é cobrado.
- **A conferir na fase do Inter:** os prazos (2 a 10 dias, 3 tentativas em 7 dias) vêm do regulamento como era conhecido quando isto foi escrito e estão em constantes em `internal/billing/autopay.go`.

## Garantias de entrega

1. **Outbox:** toda mudança grava a mensagem na mesma transação. O relay publica em ordem (`seq`) e só marca depois da confirmação do broker.
2. **Consumidor idempotente:** `inbox (consumidor, message_id)` na transação do efeito. Mensagem repetida só é confirmada.
3. **Tentativas e DLQ:** erro passageiro vai para a fila de espera; erro permanente, ou tentativas esgotadas, vai para a DLQ com alerta.
4. **Conferência diária:** `reconcile` pede a conferência de toda cobrança aberta e recorrência viva, corrigindo um aviso perdido.
5. **O aviso do banco nunca dá baixa:** vira `charge.verify` ou `recurrence.verify`, e o worker consulta a API do banco.
