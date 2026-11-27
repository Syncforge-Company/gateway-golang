# Checkout

O checkout é a tela onde o cliente paga uma assinatura: a aplicação manda o cliente para lá, ele escolhe Pix, boleto ou Pix Automático, paga e volta para a aplicação. O gateway guarda uma **sessão de checkout**; a tela (em Angular, num projeto à parte) só mostra a sessão e escolhe a forma de pagamento.

## Por que sessão, e não os dados na URL

Uma URL como `/checkout?plano=plus&preco=45000&email=...` deixaria o cliente trocar o preço na barra do navegador, e o CPF e o e-mail ficariam no histórico, nos logs e no Referer. Com a sessão, quem define plano e preço é o **backend** da aplicação, numa chamada assinada com HMAC, e a URL só leva um id aleatório: `https://<checkout>/c/<id>`.

## Fluxo

```text
cliente        aplicação (backend)              gateway                     tela de checkout
   │ clica "Assinar" │                              │                              │
   │────────────────►│ POST /v1/checkout/sessions   │                              │
   │                 │ (HMAC: cliente, plano, preço)│                              │
   │                 │─────────────────────────────►│ grava a sessão               │
   │                 │◄──────── { id, url } ────────│                              │
   │◄── redireciona para url ─────────────────────────────────────────────────────►│
   │                                                │◄── GET /checkout/sessions/id │
   │                                                │─── plano, preço, formas ────►│
   │ escolhe a forma ──────────────────────────────────────────────────────────────►│
   │                                                │◄── POST .../id/pay {method}  │
   │                                                │─── QR, linha do boleto ─────►│
   │ paga no app do banco                            │                              │
   │                                                │◄── GET .../id (a cada 3 s)   │
   │                                                │─── status: completed ───────►│
   │◄─────────────────────────── volta para success_url ───────────────────────────│
```

A aplicação fica sabendo do pagamento pelos eventos de sempre (`invoice.paid`, `subscription.activated`), não pela volta do cliente: ele pode fechar a aba antes.

## Rotas

### Para a aplicação (assinada com HMAC, como as outras de `/v1`)

`POST /v1/checkout/sessions`

```json
{
  "customer": {
    "ref": "42", "name": "Loja Exemplo", "document": "12345678000190", "email": "financeiro@loja.example",
    "address": { "street": "Av. Djalma Batista", "number": "1200", "complement": "sala 3", "district": "Chapada",
                 "city": "Manaus", "state": "AM", "zip": "69050-010" }
  },
  "plan": "plus",
  "period": "yearly",
  "price_cents": 45000,
  "methods": ["pix", "boleto", "automatic"],
  "success_url": "https://app.exemplo.com.br/plano?checkout=ok",
  "cancel_url": "https://app.exemplo.com.br/plano"
}
```

- `methods` é opcional. São as formas que a tela oferece; o padrão são as três, ou só Pix e Pix Automático quando o cliente não tem endereço.
- `customer.address` é opcional, mas o **boleto exige**: o banco imprime o endereço do pagador no título. Obrigatórios nele: `street`, `city`, `state` (UF) e `zip` (CEP, com ou sem hífen); `number`, `complement` e `district` são opcionais. Pedir `boleto` sem endereço é 400 `address_required`.
- `success_url` e `cancel_url` precisam estar no **mesmo host do `panel_url`** da aplicação, em https. Assim ninguém usa o checkout para mandar o cliente a um site falso.
- Cliente com assinatura **ativa** recebe 409 `invalid_transition`: ele já paga.

Resposta `201`:

```json
{ "id": "6f1c…", "url": "https://<checkout>/c/6f1c…", "expires_at": "2027-03-02T12:00:00Z" }
```

### Para a tela de checkout (públicas, sem assinatura)

Sem segredo: quem tem o id da sessão pode ver e pagar. O id é um UUID aleatório (122 bits), impossível de adivinhar. As respostas trazem o nome do cliente e o e-mail mascarado; o documento nunca.

`GET /checkout/sessions/{id}`

```json
{
  "id": "6f1c…",
  "status": "open",
  "application": { "name": "Exemplo" },
  "customer": { "name": "Loja Exemplo", "email": "fi********@loja.example" },
  "plan": "plus",
  "period": "yearly",
  "price_cents": 45000,
  "price": "R$ 450,00",
  "methods": ["pix", "boleto", "automatic"],
  "expires_at": "2027-03-02T12:00:00Z",
  "payment": null,
  "success_url": "https://app.exemplo.com.br/plano?checkout=ok",
  "cancel_url": "https://app.exemplo.com.br/plano"
}
```

`POST /checkout/sessions/{id}/pay` com `{ "method": "pix" }` (ou `boleto`, `automatic`) devolve a mesma sessão, agora com `status: "pending"` e o `payment`:

```json
"payment": {
  "method": "pix",
  "pix_copy_paste": "000201…",
  "boleto_line": "",
  "boleto_url": "",
  "due_date": "2027-03-01T00:00:00-04:00",
  "authorization_expires_at": null
}
```

No Pix Automático, `pix_copy_paste` é o QR de autorização, e `authorization_expires_at` diz até quando ele vale.

### Situações da sessão

| `status` | Quando | O que a tela faz |
|---|---|---|
| `open` | ainda sem forma de pagamento | mostra as formas |
| `pending` | forma escolhida, esperando o pagamento ou a autorização | mostra o QR ou o boleto e consulta de 3 em 3 s |
| `completed` | pago, ou o Pix Automático autorizado | volta para `success_url` |
| `expired` | passou de `expires_at` sem forma escolhida, ou o pagamento escolhido não vale mais (fatura cancelada, Pix Automático recusado ou revogado) | avisa e oferece voltar para `cancel_url` |

### Regras

- **Validade:** 24 h para escolher a forma. Depois de escolhida, o pagamento continua valendo pelas regras de sempre da fatura e do Pix Automático.
- **Uma fatura que já estava em aberto:** se o cliente já tem uma fatura avulsa em aberto, ela é usada quando tem o mesmo plano, período e valor do checkout (e `payment.method` mostra a forma dela, Pix ou boleto); com outro valor, o pagamento responde 409, para a tela nunca mostrar um preço e cobrar outro.
- **A escolha vale para a sessão:** pedir de novo a mesma forma devolve o mesmo pagamento. Trocar do Pix Automático para Pix ou boleto é permitido (o pedido de Pix Automático é cancelado); as outras trocas respondem 409, e o cliente volta à aplicação para um checkout novo.
- **Por baixo, os mesmos casos de uso:** pagar com `pix` ou `boleto` é o `Subscribe`, e com `automatic` é o `SubscribeAutomatic`. O checkout não tem regra de cobrança própria.
- **Aplicação desativada:** quando a SyncForge desativa uma aplicação, os checkouts dela respondem 404 na tela, como as rotas assinadas já recusam a aplicação.
- **CORS:** as rotas públicas só respondem ao navegador que vem do endereço da tela (`GATEWAY_CHECKOUT_URL`).

## Configuração

| Variável | Para quê | Padrão |
|---|---|---|
| `GATEWAY_CHECKOUT_URL` | endereço da tela: monta a `url` da sessão e libera o CORS | `http://localhost:4200` (o `ng serve`) |

## O que não entra agora

- Limite de chamadas nas rotas públicas: fica no Caddy, na frente da api.
- O cliente editar nome, documento ou e-mail na tela: os dados vêm da aplicação.
