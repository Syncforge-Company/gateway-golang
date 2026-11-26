# Arquitetura hexagonal no gateway

Nota de estudo: o que é a arquitetura hexagonal e onde ela aparece no código, seguindo um caso de uso inteiro, a assinatura com Pix Automático (`SubscribeAutomatic`).

## A ideia

A arquitetura hexagonal (Alistair Cockburn, 2005, também chamada de **Portas e Adaptadores**) separa o sistema em duas partes:

- **O núcleo:** as regras do negócio. Por exemplo, o que acontece com uma assinatura quando a fatura vence, ou quando o primeiro débito do Pix Automático cai.
- **O mundo de fora:** banco de dados, HTTP, fila, e-mail, o banco de pagamento.

A regra é uma só: **as dependências apontam para dentro**. O núcleo não importa nada do mundo de fora. Quando ele precisa de algo de fora, declara uma **porta** (uma interface com o que precisa) e alguém de fora entrega um **adaptador** (o código que cumpre a interface com uma tecnologia concreta). Quem liga um ao outro é o `main`.

```text
          ADAPTADORES DE ENTRADA                       ADAPTADORES DE SAÍDA
          (chamam o núcleo)                            (o núcleo chama, pela porta)

  httpapi (HTTP)     ──┐                            ┌──► store (Postgres)      porta app.Repo
  cli (gatewayctl)   ──┤    ┌────────────────────┐  ├──► apps.Registry          porta app.Apps
  worker (fila)      ──┼──► │  app     (casos de │──┼──► simulated / Inter     porta bank.Provider
  scheduler (rotinas)──┘    │           uso)     │  └──► clock.Real            porta clock.Clock
                            │  billing (domínio) │
                            └────────────────────┘

                       cmd/<programa>/main.go monta tudo
```

A fila e o e-mail não passam pelo núcleo: o caso de uso só grava o evento no outbox, na mesma transação da mudança. Quem publica no RabbitMQ (o relay) e quem manda o e-mail (o worker) ficam do lado de fora, e eles mesmos usam a mesma ideia em escala menor: `outbox.Publisher` e `notify.Sender` são interfaces, e os testes entregam versões falsas no lugar do RabbitMQ e do SMTP.

Há dois tipos de adaptador:

- **De entrada (driving):** recebem um estímulo de fora e chamam um caso de uso. HTTP, linha de comando, mensagem da fila, relógio do agendador.
- **De saída (driven):** fazem o que o núcleo pediu pela porta. Gravar no Postgres, criar a cobrança no banco, mandar o e-mail.

## O ganho, e o custo

- **Trocar a tecnologia sem mexer na regra.** O banco simulado e o Inter cumprem a mesma porta, `bank.Provider`. Passar de um para o outro é escrever um adaptador e mudar uma linha no `main`; os casos de uso não mudam.
- **Testar a regra sem infraestrutura.** O teste entrega ao núcleo um relógio que ele mesmo avança (`clock.Manual`) e o banco simulado. Testar "o trial acaba em 3 dias" não exige esperar 3 dias.
- **A regra fica legível.** Quem abre `internal/billing` lê o negócio, não SQL nem HTTP.
- **O custo:** mais interfaces e um salto a mais para achar a implementação. Num CRUD simples isso só atrapalha; num gateway de pagamento, em que o banco vai mudar e a regra é delicada, compensa.

## O caso de uso, de fora para dentro

A aplicação pede: "assine este cliente no plano `pro`, mensal, R$ 49,90, com Pix Automático".

### 1. Adaptador de entrada: `internal/httpapi/handlers.go`

`(*Server).subscribe` (linha 124) é **só tradução**: lê o JSON, valida o formato (o plano tem o formato certo? o valor é maior que zero? a forma de pagamento existe?), converte para os tipos do núcleo e chama o caso de uso:

```go
input := app.SubscribeInput{Customer: c, Plan: plan, Period: period, Price: billing.Cents(in.PriceCents)}

if payMethod == billing.PayAutomatic {
    auth, err := s.Service.SubscribeAutomatic(r.Context(), a, input)
    ...
    writeJSON(w, http.StatusCreated, map[string]any{"authorization": authorizationOf(auth)})
```

Nenhuma regra de cobrança mora aqui. Se amanhã a assinatura também vier por gRPC ou por uma mensagem na fila, nasce outro adaptador de entrada que chama o mesmo `SubscribeAutomatic`.

Repare na direção: o `httpapi` importa o `app`. O `app` nunca importa o `httpapi`.

### 2. O caso de uso: `internal/app/usecases_autopay.go`

`SubscribeAutomatic` (linha 96) é a orquestração. Ele não sabe que existe HTTP, Postgres de verdade ou o Inter; usa apenas o que o `Service` recebeu:

```go
type Service struct {
    Pool     *pgxpool.Pool
    Repo     Repo           // porta: o que os casos de uso precisam do banco de dados
    Apps     Apps           // porta: o cadastro de aplicações
    Bank     bank.Provider  // porta: o banco de pagamento
    Clock    clock.Clock    // porta: o tempo
    Defaults billing.Policy
}
```

O fluxo:

1. Abre a transação (`s.tx`), carrega ou cria a assinatura (`loadOrCreate`).
2. Se já existe uma recorrência viva: autorizada, responde `ErrAlreadyAutomatic`; pendente, devolve o mesmo QR (`pendingAuthorization`). Pedir duas vezes não cria duas recorrências.
3. Assinatura ativa ou em atraso não entra por aqui (`ErrInvalidTransition`).
4. **Pergunta ao domínio** quando começa o débito: `billing.PlanAutopay(sub, in.Period, s.now())`.
5. Cria a recorrência (`newRecurrence`): grava pela porta `Repo`, pede ao banco pela porta `Bank`, e, se o QR também paga o primeiro período, cria a fatura e põe o evento `invoice.created` no outbox, tudo na mesma transação.

```go
br, err := s.Bank.CreateRecurrence(ctx, bank.RecurrenceRequest{ ... })
```

`s.Bank` é uma `bank.Provider`. O caso de uso não sabe, e não precisa saber, se do outro lado está o banco simulado ou o Inter.

### 3. O domínio: `internal/billing/autopay.go`

`PlanAutopay` (linha 37) é a regra pura: recebe a assinatura, o período e a hora, e devolve a decisão.

```go
func PlanAutopay(sub Subscription, period Period, now time.Time) AutopayStart {
    today := LocalDate(now)
    switch sub.Status {
    case StatusTrialing:
        end := LocalDate(sub.TrialEndsAt)
        if DaysBetween(today, end) >= AutoAuthorizeOnlyMinTrialDays {
            return AutopayStart{FirstAutoDue: end}            // o QR só autoriza
        }
        return AutopayStart{PayNow: true, ...}                // o QR já paga o primeiro período
    ...
```

Sem banco, sem rede, sem `context`, e a hora entra como parâmetro: o pacote `billing` não lê o relógio sozinho. Por isso o teste dessa regra (`internal/billing/autopay_test.go`) é uma tabela de entradas e saídas que roda em milissegundos.

Esse é o centro do hexágono: quanto mais regra mora aqui, mais fácil testar e mais difícil quebrar.

### 4. A porta: `internal/bank/bank.go`

```go
// Provider is everything the gateway asks of a bank.
type Provider interface {
    CreateCharge(ctx context.Context, req ChargeRequest) (Charge, error)
    ...
    CreateRecurrence(ctx context.Context, req RecurrenceRequest) (Recurrence, error)
    GetRecurrence(ctx context.Context, id string) (Recurrence, error)
    ...
}
```

A porta fala a língua do gateway (`RecurrenceRequest`, `billing.Cents`), não a do banco. Quando o Inter chamar o valor de `valor` em reais com vírgula, a conversão fica no adaptador do Inter; o núcleo continua em centavos.

Em Go, a interface é cumprida **sem declarar** (`implements` não existe): qualquer tipo com esses métodos serve. Por isso uma porta custa pouco em Go, e o costume é declarar a interface **onde ela é usada**, como `app.Repo` em `internal/app/service.go`.

### 5. Os adaptadores de saída: `internal/bank/simulated/`

A mesma porta já tem **dois** adaptadores, o que mostra a ideia na prática:

- `simulated.Bank` (`simulated.go`): o banco simulado na memória, dentro da api. `CreateRecurrence` (linha 123) gera o id, o QR `SIMULADO-AUT-…` e, se for o caso, a primeira cobrança.
- `simulated.Client` (`remote.go`): o mesmo banco, alcançado por HTTP pelo worker e pelo scheduler, que rodam em outros processos. `CreateRecurrence` (linha 159) vira um `POST /recurrences`.

Na fase do Inter nasce o terceiro, `internal/bank/inter`, cumprindo a mesma `bank.Provider`.

### 6. Quem liga tudo: `cmd/api/main.go`

O `main` é o único lugar que conhece as peças concretas. Linhas 69 a 86:

```go
sim := simulated.New(clock.Real{}, ...)          // adaptador de saída: banco
svc := &app.Service{
    Pool: pool, Repo: store.Store{},             // adaptador de saída: Postgres
    Apps: reg, Bank: sim,                        // a porta bank.Provider recebe o simulado
    Clock: clock.Real{},                         // adaptador de saída: relógio de verdade
    Defaults: defaults,
}
api := &httpapi.Server{Service: svc, ...}       // adaptador de entrada: HTTP
```

Trocar o banco é trocar `Bank: sim` por `Bank: inter`. Nada mais muda.

### 7. O teste troca os adaptadores

Em `internal/app/service_test.go` (linha 56) o mesmo `Service` é montado com `clock.NewManual(...)`, um relógio que o teste avança, e com o banco simulado. O caso de uso é o mesmo da produção; só os adaptadores mudaram. É assim que os testes atravessam um trial inteiro, o vencimento e as tentativas do Pix Automático sem esperar dias.

## Onde o gateway não segue o livro

**A porta do banco de dados vaza o Postgres.** Os métodos de `app.Repo` recebem um `pgx.Tx`, e o `app` importa `pgx`, `pgxpool` e `platform/postgres` para abrir a transação (`s.tx`). O núcleo sabe que o banco de dados é o Postgres.

Para ficar "de livro", a transação viraria uma porta também, algo como:

```go
type UnitOfWork interface {
    Do(ctx context.Context, fn func(repo Repo) error) error
}
```

e o `pgx` ficaria só dentro do `store`.

**Por que ficou assim, de propósito:** a garantia do outbox é que a mudança e a mensagem são gravadas no mesmo commit. Passar o `pgx.Tx` deixa isso explícito em cada caso de uso, com menos código. Trocar o Postgres é improvável; trocar o banco de pagamento é certo, e esse está atrás de uma porta.

Um sistema não precisa ser hexagonal por inteiro. A porta compensa onde a troca é provável ou onde o teste fica muito mais fácil, e não compensa onde só acrescenta uma camada.

## Resumo de onde está cada parte

| Papel | Onde |
|---|---|
| Domínio (regra pura) | `internal/billing` |
| Casos de uso | `internal/app` |
| Portas do núcleo | `app.Repo`, `app.Apps`, `bank.Provider`, `clock.Clock` |
| Interfaces das peças de fora | `outbox.Publisher` (relay), `notify.Sender` (e-mails) |
| Adaptadores de entrada | `internal/httpapi`, `internal/cli`, `internal/worker`, `internal/scheduler` |
| Adaptadores de saída | `internal/store`, `apps.Registry`, `internal/bank/simulated`, `clock.Real` |
| Entrega, fora do núcleo | `internal/outbox` (relay → `internal/platform/rabbitmq`), `internal/notify` (SMTP), `internal/webhooks` |
| Montagem | `cmd/<programa>/main.go` |
