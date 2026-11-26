# Arquitetura hexagonal no gateway

Nota de estudo: o que é a arquitetura hexagonal e onde ela aparece no código, seguindo um caso de uso inteiro, a assinatura com Pix Automático (`SubscribeAutomatic`). A organização das pastas (módulos como no NestJS) está em [`arquitetura.md`](arquitetura.md#organização-do-código).

## A ideia

A arquitetura hexagonal (Alistair Cockburn, 2005, também chamada de **Portas e Adaptadores**) separa o sistema em duas partes:

- **O núcleo:** as regras do negócio. Por exemplo, o que acontece com uma assinatura quando a fatura vence, ou quando o primeiro débito do Pix Automático cai.
- **O mundo de fora:** banco de dados, HTTP, fila, e-mail, o banco de pagamento.

A regra é uma só: **as dependências apontam para dentro**. O núcleo não importa nada do mundo de fora. Quando ele precisa de algo de fora, declara uma **porta** (uma interface com o que precisa) e alguém de fora entrega um **adaptador** (o código que cumpre a interface com uma tecnologia concreta). Quem liga um ao outro é o módulo raiz, `internal/app`.

```text
       ADAPTADORES DE ENTRADA                           ADAPTADORES DE SAÍDA
       (chamam o núcleo)                                (o núcleo chama, pela porta)

  controller.go (HTTP)  ──┐   ┌──────────────────────┐   ┌──► simulated / Inter   porta bank.Provider
  cli.go (gatewayctl)   ──┤   │ services e usecase_* │   ├──► clock.Real          porta clock.Clock
  consumer.go (filas)   ──┼──►│   dos módulos        │───┤
  scheduler.go (rotinas)──┘   │ entities/ (regras)   │   └──► repository.go (Postgres), usado direto
                              └──────────────────────┘

                       internal/app monta tudo (module.go)
```

A fila e o e-mail não passam pelo núcleo: o caso de uso só grava o evento no outbox, na mesma transação da mudança. Quem publica no RabbitMQ (o relay) e quem manda o e-mail (o worker) ficam do lado de fora. Eles usam a mesma ideia em escala menor: `outbox.Publisher` e `notification.Sender` são interfaces, e os testes entregam versões falsas no lugar do RabbitMQ e do SMTP.

Há dois tipos de adaptador:

- **De entrada (driving):** recebem um estímulo de fora e chamam um caso de uso. HTTP, linha de comando, mensagem da fila, relógio do agendador.
- **De saída (driven):** fazem o que o núcleo pediu pela porta. Criar a cobrança no banco, mandar o e-mail.

## O ganho, e o custo

- **Trocar a tecnologia sem mexer na regra.** O banco simulado e o Inter cumprem a mesma porta, `bank.Provider`. Passar de um para o outro é escrever um adaptador e mudar uma linha na montagem; os casos de uso não mudam.
- **Testar a regra sem infraestrutura.** O teste entrega ao núcleo um relógio que ele mesmo avança (`clock.Manual`) e o banco simulado. Testar "o trial acaba em 3 dias" não exige esperar 3 dias.
- **A regra fica legível.** Quem abre `internal/entities` lê o negócio, não SQL nem HTTP.
- **O custo:** mais interfaces e um salto a mais para achar a implementação. Num CRUD simples isso só atrapalha; num gateway de pagamento, em que o banco vai mudar e a regra é delicada, compensa.

## O caso de uso, de fora para dentro

A aplicação pede: "assine este cliente no plano `pro`, mensal, R$ 49,90, com Pix Automático".

### 1. Adaptador de entrada: `internal/modules/subscription/controller.go`

`(*Controller).subscribe` (linha 56) é **só tradução**: lê o JSON, valida o formato (o plano tem o formato certo? o valor é maior que zero? a forma de pagamento existe?), converte para os tipos do núcleo e chama o caso de uso. Com `pay_method: automatic`, chama o módulo do Pix Automático (linha 91):

```go
auth, err := ctl.Service.Autopay.SubscribeAutomatic(r.Context(), a, autopay.SubscribeInput{
    Customer: input.Customer, Plan: input.Plan, Period: input.Period, Price: input.Price,
})
...
server.WriteJSON(w, http.StatusCreated, map[string]any{"authorization": authorizationOf(auth)})
```

Nenhuma regra de cobrança mora aqui. Se amanhã a assinatura também vier por gRPC ou por uma mensagem na fila, nasce outro adaptador de entrada que chama o mesmo `SubscribeAutomatic`.

Repare na direção: o controller importa o service. O service nunca importa o controller nem o `net/http`.

### 2. O caso de uso: `internal/modules/autopay/usecase_subscribe.go`

`SubscribeAutomatic` (linha 15) é a orquestração. Ele não sabe que existe HTTP nem se do outro lado está o banco simulado ou o Inter; usa apenas o que o `Service` do módulo recebeu (`internal/modules/autopay/service.go`, linha 37):

```go
type Service struct {
    Pool          *pgxpool.Pool
    Repo          Repository        // SQL das recorrências
    Subscriptions Subscriptions     // porta: carregar e salvar a assinatura
    Invoices      *invoice.Service
    Apps          *application.Service
    Bank          bank.Provider     // porta: o banco de pagamento
    Events        *event.Publisher
    Clock         clock.Clock       // porta: o tempo
    Defaults      utils.Policy
}
```

O fluxo:

1. Abre a transação (`s.tx`), carrega ou cria a assinatura (`loadOrCreate`).
2. Se já existe uma recorrência viva: autorizada, responde `utils.ErrAlreadyAutomatic`; pendente, devolve o mesmo QR (`pendingAuthorization`). Pedir duas vezes não cria duas recorrências.
3. Assinatura ativa ou em atraso não entra por aqui (`utils.ErrInvalidTransition`).
4. **Pergunta à entidade** quando começa o débito: `entities.PlanAutopay(sub, in.Period, s.now())`.
5. Cria a recorrência (`newRecurrence`, em `service.go`): grava pelo repositório, pede ao banco pela porta `Bank`, e, se o QR também paga o primeiro período, cria a fatura e põe o evento `invoice.created` no outbox, tudo na mesma transação.

```go
br, err := s.Bank.CreateRecurrence(ctx, bank.RecurrenceRequest{ ... })
```

`s.Bank` é uma `bank.Provider`. O caso de uso não sabe, e não precisa saber, se do outro lado está o banco simulado ou o Inter.

### 3. A regra: `internal/entities/autopay.go`

`PlanAutopay` (linha 25) é a regra pura: recebe a assinatura, o período e a hora, e devolve a decisão.

```go
func PlanAutopay(sub Subscription, period utils.Period, now time.Time) AutopayStart {
    today := utils.LocalDate(now)
    switch sub.Status {
    case StatusTrialing:
        end := utils.LocalDate(sub.TrialEndsAt)
        if utils.DaysBetween(today, end) >= utils.AutoAuthorizeOnlyMinTrialDays {
            return AutopayStart{FirstAutoDue: end}            // o QR só autoriza
        }
        return AutopayStart{PayNow: true, ...}                // o QR já paga o primeiro período
    ...
```

Sem banco, sem rede, sem `context`, e a hora entra como parâmetro: o pacote `entities` não lê o relógio sozinho. Por isso o teste dessa regra (`internal/entities/tests/unit/autopay_test.go`) é uma tabela de entradas e saídas que roda em milissegundos.

Esse é o centro do hexágono: quanto mais regra mora em `entities`, mais fácil testar e mais difícil quebrar.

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

A porta fala a língua do gateway (`RecurrenceRequest`, `utils.Cents`), não a do banco. Quando o Inter chamar o valor de `valor` em reais com vírgula, a conversão fica no adaptador do Inter; o núcleo continua em centavos.

Em Go, a interface é cumprida **sem declarar** (`implements` não existe): qualquer tipo com esses métodos serve. Por isso uma porta custa pouco em Go, e o costume é declarar a interface **onde ela é usada**, como `autopay.Subscriptions` em `internal/modules/autopay/service.go`.

### 5. Os adaptadores de saída: `internal/bank/simulated/`

A mesma porta já tem **dois** adaptadores, o que mostra a ideia na prática:

- `simulated.Bank` (`simulated.go`): o banco simulado na memória, dentro da api. `CreateRecurrence` (linha 124) gera o id, o QR `SIMULADO-AUT-…` e, se for o caso, a primeira cobrança.
- `simulated.Client` (`remote.go`): o mesmo banco, alcançado por HTTP pelo worker e pelo scheduler, que rodam em outros processos. `CreateRecurrence` (linha 159) vira um `POST /recurrences`.

Na fase do Inter nasce o terceiro, `internal/bank/inter`, cumprindo a mesma `bank.Provider`.

### 6. Quem liga tudo: `internal/app/module.go` e `cmd/api/main.go`

O `main` lê a configuração, escolhe os adaptadores e entrega ao módulo raiz (`cmd/api/main.go`, linha 81):

```go
sim := simulated.New(clock.Real{}, ...)            // adaptador de saída: banco
gw := app.New(app.Deps{Pool: pool, Bank: sim,     // a porta bank.Provider recebe o simulado
    Clock: clock.Real{}, Defaults: defaults, ...}) // adaptador de saída: relógio de verdade
handler := gw.Handler(app.HTTPOptions{...})        // adaptadores de entrada: os controllers
```

`app.New` (linha 52) monta os módulos de baixo para cima e entrega a cada um o que ele pede. Trocar o banco é trocar `Bank: sim` por `Bank: inter`. Nada mais muda.

### 7. O teste troca os adaptadores

Em `internal/app/tests/integration/usecases_test.go` (linha 47) o mesmo `app.New` é chamado com `clock.NewManual(...)`, um relógio que o teste avança, e com o banco simulado. Os casos de uso são os mesmos da produção; só os adaptadores mudaram. É assim que os testes atravessam um trial inteiro, o vencimento e as tentativas do Pix Automático sem esperar dias.

## Onde o gateway não segue o livro

**O banco de dados não fica atrás de uma porta.** Cada service usa o `Repository` do seu módulo direto, como um service do Nest usa o repositório injetado. Os repositórios recebem um `pgx.Tx`, que é um tipo do driver do Postgres. O núcleo sabe que o banco de dados é o Postgres.

Para ficar "de livro", o repositório viraria uma interface e a transação viraria uma porta também, algo como:

```go
type UnitOfWork interface {
    Do(ctx context.Context, fn func(repos Repositories) error) error
}
```

e o `pgx` ficaria só dentro dos `repository.go`.

**Por que ficou assim, de propósito:** a garantia do outbox é que a mudança e a mensagem são gravadas no mesmo commit. Passar o `pgx.Tx` deixa isso explícito em cada caso de uso, com menos código, e os testes já rodam contra um Postgres de verdade. Trocar o Postgres é improvável; trocar o banco de pagamento é certo, e esse está atrás de uma porta.

Um sistema não precisa ser hexagonal por inteiro. A porta compensa onde a troca é provável ou onde o teste fica muito mais fácil, e não compensa onde só acrescenta uma camada.

## Resumo de onde está cada parte

| Papel | Onde |
|---|---|
| Regras puras | `internal/entities` (e as funções de data em `internal/utils`) |
| Casos de uso | `service.go` e `usecase_*.go` de cada módulo em `internal/modules` |
| Portas | `bank.Provider`, `clock.Clock`, `autopay.Subscriptions`, `event.Recurrences` |
| Interfaces das peças de fora | `outbox.Publisher` (relay), `notification.Sender` (e-mails) |
| Adaptadores de entrada | `controller.go`, `consumer.go`, `application/cli.go`, `jobs/scheduler.go` |
| Adaptadores de saída | `internal/bank/simulated`, `clock.Real`, `notification.SMTPSender` |
| Banco de dados (usado direto) | `repository.go` de cada módulo |
| Montagem | `internal/app/module.go`, chamado pelos `cmd/<programa>/main.go` |
