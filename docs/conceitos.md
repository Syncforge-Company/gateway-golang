# Conceitos

Notas de estudo: uma seção por tarefa do plano, com a decisão tomada e o porquê. As tasks citam os pacotes como eram na época; o mapa para a organização atual em módulos está na última seção.

## Task 1: esqueleto, configuração e infraestrutura local

- **`cmd/` + `internal/`:** cada programa tem o seu `main.go` em `cmd/`, e todo o resto fica em `internal/`, que o compilador não deixa outro módulo importar. O `main` só monta as peças.
- **Configuração 12-factor:** tudo vem de variáveis de ambiente, lidas uma vez em `config.Load()`. Faltou uma obrigatória ou veio um valor quebrado, o programa para na partida com uma mensagem que diz qual variável, sem mostrar segredo.
- **`errors.Join`:** a validação junta todos os erros de uma vez, para quem configura ver tudo o que falta numa rodada só.
- **`Makefile` como porta única:** `make up`, `make itest`, `make run-api`, `make ctl` escondem os comandos longos do Docker e do Go.

## Task 2: dinheiro, plano, período e datas

- **Tipos nomeados:** `Cents`, `PlanCode` e `Period` são `int64`/`string` por baixo, mas o compilador não deixa passar um `int` qualquer onde se espera `Cents`. Dinheiro nunca é `float`: `0.1 + 0.2` não dá `0.3`.
- **O plano é um dado:** o gateway só valida o formato do código (`^[a-z0-9][a-z0-9_-]{0,39}$`); quem sabe quais planos existem é a aplicação.
- **Dia âncora:** a data de vencimento guarda o dia original (31) e cai no último dia dos meses menores, voltando ao 31 quando o mês tem.
- **`time/tzdata`:** embute o banco de fusos no binário, porque a imagem distroless não tem `/usr/share/zoneinfo`.

## Task 3: máquinas de estados

- **Cada transição é um método** que confere o estado de origem e devolve `ErrInvalidTransition` quando não pode. Nenhum código fora do pacote muda `Status` na mão.
- **`Version`** sobe a cada mudança: serve de trava otimista no banco (`UPDATE … WHERE version = $old`) e deixa a aplicação descartar um evento mais velho que chegou depois.
- **Transições idempotentes na recorrência:** repetir `Authorize` devolve `false, nil`. Um aviso do banco que chega duas vezes não gera dois eventos.
- **Regra de terceiros como dado:** os prazos do Pix Automático (2 a 10 dias, 3 tentativas em 7 dias) são constantes com a origem no comentário. O domínio decide quando tentar de novo; o banco só executa.
- **Pagamento confirmado nunca se perde:** uma fatura cancelada que o banco diz que foi paga vira paga. Ignorar dinheiro recebido seria o pior erro de um sistema de cobrança.

## Task 4: Postgres, migrations e repositório

- **Migrations embutidas (`embed` + goose):** o binário carrega o próprio schema e aplica o que falta na partida da api.
- **A transação é de quem chama:** cada método do `store` recebe o `pgx.Tx`. Quem decide o que vai junto num commit é o caso de uso, não o repositório.
- **`WithTx`:** abre, roda a função e faz commit; num erro ou num panic, desfaz. O panic continua depois do rollback, para não esconder o bug.
- **Trava otimista:** `UPDATE … WHERE id = $1 AND version = $old`. Zero linhas afetadas quer dizer que outra transação mudou a assinatura primeiro (`ErrConflict`).
- **Regra no banco:** um índice único parcial (`WHERE status IN ('pending','authorized')`) garante uma recorrência viva por assinatura mesmo com duas chamadas ao mesmo tempo.
- **Isolamento:** toda consulta de cliente leva o `application_id` no `WHERE`; o cliente de outra aplicação simplesmente não existe para quem pergunta.

## Task 5: aplicações, segredo cifrado e a gatewayctl

- **Multilocação:** cada aplicação da SyncForge é um "inquilino". Tudo no gateway pende de uma aplicação.
- **Segredo cifrado em repouso (AES-256-GCM):** o segredo de cada aplicação fica cifrado com a chave mestra, que só existe na VPS. Quem rouba um dump não leva os segredos. O nonce aleatório vai no começo do valor; o GCM também detecta qualquer byte alterado.
- **O segredo aparece uma vez:** na criação e na troca. Depois disso, nem o `apps list` mostra.
- **Uma linha de comando testável:** `cli.Run(ctx, args, stdout, stderr, reg) int`. O `main` só monta as peças e chama `os.Exit` com o código (0 ok, 1 erro, 2 uso errado), e os testes chamam `Run` com buffers.
- **Antecedência entre 2 e 10 dias:** no Pix Automático a cobrança vai ao banco no mesmo dia em que a fatura nasce, então a política de cada aplicação herda a janela do regulamento.

## Task 6: outbox, topologia e relay

- **Transactional outbox:** a mudança e a mensagem que a anuncia são gravadas na mesma transação. Ou as duas existem, ou nenhuma. O `relay` entrega depois; se o RabbitMQ cair, a mensagem espera no Postgres.
- **Publisher confirms:** o relay só marca a linha como publicada depois de o broker confirmar. Se algo falhar no meio, a transação desfaz e o lote volta no próximo ciclo. Uma linha pode sair duas vezes, e por isso os consumidores são idempotentes (Task 7).
- **`FOR UPDATE SKIP LOCKED`:** dois relays ligados pegam linhas diferentes, sem esperar um pelo outro.
- **Topologia como código:** exchange `gateway.events` (topic), uma fila por responsabilidade, quatro filas de espera por fila (1 min, 5 min, 30 min, 2 h) com TTL que devolvem a mensagem para a fila principal (*dead-letter*), e uma DLQ. A `Topology` é um valor: os testes declaram uma de mentira, com TTL de 100 ms e nomes únicos.
- **Interface onde é usada:** o pacote `outbox` declara `Publisher` com o único método de que precisa; o `rabbitmq.Publisher` a satisfaz sem saber disso.

## Task 7: consumidor idempotente, tentativas e DLQ

- **"Pelo menos uma vez" + idempotência = efeito uma vez só:** o RabbitMQ pode entregar a mesma mensagem duas vezes. O consumidor grava `(consumidor, message_id)` no `inbox` na mesma transação do efeito; uma repetida é reconhecida e só confirmada (ack).
- **O handler roda dentro da transação do consumidor:** se ele falhar, tudo o que gravou é desfeito junto, inclusive o que pôs no outbox.
- **Tentativas sem travar a fila:** em erro, a mensagem é republicada numa fila de espera (1 min, 5 min, 30 min, 2 h) com `x-attempt` +1, e a original é confirmada. A fila principal segue com as outras mensagens. O TTL devolve a mensagem depois.
- **A chave original viaja num cabeçalho** (`x-routing-key`), porque a fila de espera devolve a mensagem com o nome da fila.
- **Erro permanente** (`ErrPermanent`) ou tentativas esgotadas: vai para a DLQ com `x-error`, e o `Alert` avisa a equipe.
- **Encerramento gracioso:** ao receber o sinal, o consumidor para de pedir mensagens e termina a que está em andamento (`context.WithoutCancel`).

## Task 8: o banco como porta, o banco simulado e o relógio

- **Portas e adaptadores:** os casos de uso só conhecem a interface `bank.Provider`. O banco simulado e, depois, o Inter são adaptadores que a implementam; trocar um pelo outro não muda nada na aplicação.
- **O simulado é um adaptador de verdade:** guarda o estado em memória, recusa o que o banco recusaria (cobrança fora da janela de 2 a 10 dias, tentativa no mesmo dia da falha, quarta tentativa, depois dos 7 dias) e manda os mesmos avisos que um webhook mandaria. Os testes provam as regras do gateway contra ele.
- **Avisos fora da trava:** o simulado solta o mutex antes de chamar `notify`, porque quem recebe o aviso pode consultar o banco de volta (evita deadlock).
- **Idempotência do lado do banco:** a recorrência nasce com o nosso id; pedir de novo com o mesmo id devolve a mesma. Agendar a mesma fatura duas vezes devolve a mesma cobrança.
- **Tempo como dependência:** `clock.Manual` deixa um teste andar 7 dias em uma linha (`Advance`), sem `time.Sleep`.

## Task 9: casos de uso

- **Um caso de uso, uma transação:** trava a assinatura (`FOR UPDATE`), chama o domínio, grava e põe o evento no outbox. Ou tudo acontece, ou nada.
- **A aplicação da chamada entra em todo caso de uso:** quem chama já foi autenticado, e toda busca de cliente leva o id dela. Pedir o cliente de outra aplicação dá `ErrNotFound`, igual a um cliente que não existe.
- **Interfaces mínimas onde são usadas:** `app.Repo` e `app.Apps` listam só os métodos que os casos de uso chamam. `store.Store` e `apps.Registry` as satisfazem sem saber.
- **O webhook não é confiável, o banco é:** `VerifyCharge` consulta a cobrança na API do banco antes de dar baixa, e uma segunda verificação da mesma cobrança não muda nada (`MarkPaid` idempotente).
- **Rotinas por aplicação e por item:** cada rotina percorre as aplicações com a política de cada uma, e cada assinatura roda na própria transação; a falha de uma não para as outras (`errors.Join`).
- **Pagou atrasado, volta:** a assinatura cancelada por falta de pagamento deixa a fatura aberta. Se o cliente paga depois, ela é reativada, com o novo ciclo começando no dia do pagamento.
- **Ordem no outbox:** `created_at` é o mesmo para toda a transação (`now()`), então a ordem de publicação vem de uma coluna `seq` (identity).

## Task 10: Pix Automático

- **Chamada externa idempotente dentro da transação:** a recorrência é gravada primeiro, e o id dela vai para o banco. Se o commit falhar depois da chamada, a próxima tentativa manda o mesmo id e o banco devolve a mesma recorrência.
- **Ordem que protege o cliente:** numa mudança de valor, a recorrência antiga é cancelada no banco **antes** de a nova ser criada. Um erro no meio deixa o cliente sem débito automático (o período sai como fatura avulsa), nunca cobrado no valor velho.
- **Savepoint para degradar:** a fatura automática é tentada dentro de um *savepoint* (`tx.Begin` numa transação já aberta). Se o banco recusar a janela ou a autorização, só o savepoint é desfeito e a fatura avulsa é criada na mesma transação.
- **O domínio decide, o banco executa:** quando tentar de novo (dia seguinte, até 3 vezes, até 7 dias) é regra da fatura (`CanRetry`, `RetriesExhausted`); o banco só recebe o pedido.
- **Um aviso, um efeito:** `VerifyRecurrence` consulta o banco, aplica só o que mudou e não publica nada quando o aviso é repetido.

## Task 11: API HTTP, autenticação e webhook do banco

- **Handlers finos:** decodificam, validam, chamam o serviço e respondem. Regra de negócio nenhuma mora no handler.
- **Middleware de autenticação:** acha a aplicação pelo `X-App`, confere o `X-Signature` com o segredo dela e guarda a aplicação no `context`. Aplicação desconhecida, desativada ou assinatura errada recebem o mesmo 401, para a resposta não revelar qual foi.
- **HMAC com carimbo de tempo:** `t=<unix>,v1=<hex>` assina `"<t>.<corpo>"`. Uma requisição capturada não serve depois de 5 minutos, e a comparação é em tempo constante (`hmac.Equal`).
- **O webhook só enfileira:** o corpo do aviso do banco nunca dá baixa. Ele vira `charge.verify` ou `recurrence.verify` no outbox, e o worker confere na API do banco.
- **Erros sem vazamento:** os erros conhecidos viram códigos (`not_found`, `trial_used`, `invalid_transition`…); o resto vira 500 com "Erro interno." e o detalhe só vai para o log.
- **Padrões de rota do `net/http`:** `POST /v1/customers/{ref}/trial` já traz o método, e `r.PathValue("ref")` lê o parâmetro, sem biblioteca de roteamento.

## Task 12: worker, eventos para as aplicações e e-mails

- **Um consumidor por responsabilidade:** `gateway.billing` (rotinas), `gateway.charges` (conferências no banco), `gateway.webhooks` (eventos para as aplicações) e `gateway.emails`. Cada fila tem um dono, e o `errgroup` derruba o processo se um deles morrer, para o Docker reiniciar.
- **4xx é permanente, 5xx tenta de novo:** uma aplicação que responde 422 nunca vai aceitar aquele evento; uma que respondeu 503 pode voltar. 408 e 429 também tentam de novo.
- **Uma aplicação fora do ar não segura as outras:** o evento dela vai para a fila de espera, e a fila principal segue entregando os eventos das outras.
- **Eventos assinados com o segredo de cada aplicação:** `X-App`, `X-Event-Id` e `X-Signature`, o mesmo formato das chamadas que a aplicação faz.
- **Templates embutidos (`embed` + `html/template`):** os e-mails vão dentro do binário, e o `html/template` escapa o que vem dos dados (nome do cliente) contra injeção de HTML.
- **O banco simulado é um só:** a api guarda o simulado em memória e o expõe por HTTP (`/dev/bank/api`); o worker usa um cliente que implementa a mesma `bank.Provider`. É exatamente como os dois processos vão falar com o Inter.

## Task 13: scheduler com trava distribuída

- **Rotinas sem cron do sistema:** um processo que acorda a cada minuto e vê quais rotinas venceram (`scheduler_runs` guarda a última vez de cada uma).
- **`pg_try_advisory_xact_lock`:** uma trava do Postgres por rotina, só durante a transação. Dois schedulers ligados: um pega a trava, o outro pula, e ninguém espera.
- **O scheduler só publica comandos** (`job.<nome>` no outbox). Quem trabalha é o worker. Se o worker estiver parado, o comando espera na fila; se o RabbitMQ estiver parado, espera no outbox.

## Task 14: imagem, Compose e ponta a ponta

- **Uma imagem, vários processos:** o Dockerfile compila os seis programas numa imagem distroless (95 MB), e cada serviço do Compose escolhe o seu `entrypoint`. A mesma versão do código roda em todos.
- **Healthcheck sem shell:** a imagem não tem `curl`, então a própria api responde `api healthcheck` consultando o `/healthz`.
- **Perfis do Compose:** `make up` sobe só a infraestrutura; o perfil `app` traz os programas, `dev` o devapp e `prod` o Caddy com HTTPS.
- **O ponta a ponta prova o sistema, não as peças:** relay, consumidores, banco simulado e duas aplicações rodam juntos num teste. Ele mostra que nenhum evento cruza de aplicação e que o ciclo do Pix Automático (autorizar, debitar, falhar, tentar de novo, pagar) chega inteiro à aplicação. As filas do teste têm um prefixo próprio, para não tocar nas do ambiente de desenvolvimento.

## Refatoração: módulos como no NestJS

- **Separar por módulo:** cada assunto tem a sua pasta em `internal/modules/` com os arquivos pelo papel (`service.go`, `usecase_*.go`, `repository.go`, `controller.go`, `consumer.go`). Quem vem do Nest acha cada coisa pelo nome do arquivo.
- **Uma pasta é um pacote, e o nome dele aparece em todo uso:** `subscription.Service`, `invoice.Repository`, `utils.Cents`. Por isso não existe uma pasta `types/` com tudo dentro: viraria `types.Subscription` em todo lugar.
- **O Go proíbe import circular, e não há `forwardRef`:** os módulos têm uma ordem (desenhada em `arquitetura.md`). Quando um de baixo precisa de um de cima, declara uma interface com o que precisa (`autopay.Subscriptions`) e o módulo raiz entrega o repositório. É a injeção de dependência do Nest feita à mão.
- **As entidades ficam fora dos módulos (`entities/`):** vários módulos usam a mesma assinatura. Se ela morasse dentro de `subscription`, o Pix Automático teria que importar `subscription`, que por sua vez importa o Pix Automático: ciclo.
- **`utils/` só com o que 2 ou mais módulos usam**, a mesma regra do front do Operis. Ela não importa nenhum módulo, então qualquer um pode importá-la.
- **O módulo raiz (`internal/app`) é o `AppModule`:** monta os módulos de baixo para cima, junta as rotas e roda os consumidores. Os programas em `cmd/` só leem a configuração e chamam `app.New`.

Mapa do que mudou de lugar:

| Antes | Agora |
|---|---|
| `internal/billing` | `internal/entities` (assinatura, fatura, recorrência) e `internal/utils` (dinheiro, plano, período, datas, regras do Pix Automático, erros) |
| `internal/apps`, `internal/cli` | `internal/modules/application` (`service.go`, `repository.go`, `cli.go`) e `internal/entities/application.go` |
| `internal/app` (todos os casos de uso) | `service.go` e `usecase_*.go` de `subscription`, `autopay`, `payment` e `jobs` |
| `internal/store` | o `repository.go` de cada módulo |
| `internal/httpapi` | `internal/server` (base) e o `controller.go` de `subscription` e `payment` |
| `internal/worker` | `internal/app/worker.go` e o `consumer.go` de `jobs` e `payment` |
| `internal/scheduler` | `internal/modules/jobs/scheduler.go` |
| `internal/notify`, `internal/webhooks` | `internal/modules/notification`, `internal/modules/delivery` |
| `internal/platform/postgres` | `internal/database` |
| `internal/outbox`, `internal/inbox`, `internal/platform/rabbitmq` | `internal/messaging/...` |
| `internal/secretbox`, `internal/hmacsig` | `internal/crypto/...` |

## Testes em pastas separadas

- **`tests/unit`, `tests/integration` e `tests/e2e` em cada pacote:** o tipo do teste fica visível pela pasta, e `make test` roda só os de unidade, que não precisam de banco nem fila. Os de ponta a ponta do sistema inteiro ficam em `tests/e2e`, na raiz.
- **Uma pasta de teste é um pacote separado:** em Go, o teste numa outra pasta só enxerga o que o pacote exporta (nome com maiúscula), como qualquer código que usa o pacote. Por isso os testes chamam `utils.NextDueDate` e `entities.NewTrial`, e não `NextDueDate` direto. O lado bom: o teste usa o pacote do jeito que o resto do código usa.
- **O costume do Go é o teste ao lado do arquivo** (`arquivo.go` + `arquivo_test.go`), que deixa testar também as funções internas. Aqui a escolha foi separar por tipo; quando um teste precisar de uma função interna, ela é testada pela função pública que a usa.
- **Cobertura:** como os testes estão em outro pacote, a medida precisa dizer qual pacote cobrir: `go test -coverpkg=./internal/... ./...`.

## Checkout

- **Sessão em vez de dados na URL:** o preço e o cliente vão do backend da aplicação para o gateway numa chamada assinada; a URL que o cliente vê só leva o id. Se o preço estivesse na URL, o cliente poderia trocá-lo na barra do navegador. É o mesmo desenho do Stripe Checkout.
- **Rota pública protegida pelo id:** as rotas da tela não têm assinatura, porque a tela roda no navegador e não pode guardar segredo. Quem protege é o id, um UUID aleatório de 122 bits. Por isso a resposta mostra só o nome e o e-mail mascarado do cliente, nunca o documento.
- **Open redirect:** se o checkout aceitasse qualquer `success_url`, um golpista poderia criar um checkout que, depois do pagamento, manda o cliente para um site falso. A URL de volta só é aceita no mesmo host do painel da aplicação (`Application.CheckReturnURL`).
- **CORS:** o navegador só deixa a tela (em outro domínio) ler a resposta da api se a api disser que aquela origem pode (`Access-Control-Allow-Origin`). Antes de um POST com JSON, o navegador manda um OPTIONS (o "preflight") para perguntar.
- **Situação calculada na leitura:** só `open` e `pending` são gravados; `completed` e `expired` saem da fatura e da recorrência na hora da consulta. Assim a sessão nunca fica desatualizada em relação ao pagamento, e não precisa de evento para se atualizar.
- **Sem regra nova de cobrança:** pagar no checkout chama os mesmos `Subscribe` e `SubscribeAutomatic` da API. O checkout só guarda a escolha e confere que a fatura devolvida tem o mesmo plano, período e valor da sessão.

## Banco Inter

- **mTLS:** no TLS comum só o servidor mostra certificado. No mTLS (TLS mútuo) o cliente também mostra o dele, e o Inter só aceita a conexão de quem tem o certificado da integração. Em Go, é o `tls.Config{Certificates: ...}` do `http.Transport`. O Client Secret sozinho não basta: sem a chave privada do certificado, nem o token sai.
- **Token com cache:** o token OAuth (`client_credentials`) vale uma hora, e o Inter limita os pedidos de token por minuto. Por isso o cliente guarda o token e só pede outro 5 minutos antes de vencer, com um mutex para que duas chamadas ao mesmo tempo não peçam dois. Um 401 descarta o token e tenta uma vez com um novo.
- **Escopos:** o token pede só o que o gateway usa (`cobv.write`, `cobv.read`, `pix.read`, `boleto-cobranca.write`, `boleto-cobranca.read`, `webhook.write`, `webhook.read`). O `pix.write`, que paga uma cobrança, só é pedido no sandbox.
- **Boleto assíncrono:** a emissão do boleto devolve só um `codigoSolicitacao`; a linha digitável e o Pix aparecem depois. O cliente consulta a cada segundo, até 15 segundos, e trata `FALHA_EMISSAO` como erro. Uma emissão repetida em 30 minutos é recusada como duplicada: aí o boleto que já existe é achado pelo `seuNumero` (os 15 primeiros caracteres do id da fatura), e a fatura não ganha dois boletos.
- **Id com prefixo:** o id que o gateway guarda diz de onde veio a cobrança (`pix:<txid>` ou `bol:<código>`), e consultar ou cancelar escolhe a API do Inter pelo prefixo, sem uma coluna a mais.
- **Webhook só pede conferência:** o Inter não assina o corpo do aviso. Quem garante que o aviso veio do Inter é o mTLS no Caddy, e o token no caminho é uma segunda barreira. Mesmo assim o aviso não muda nada sozinho: ele só enfileira um `charge.verify`, e a fatura muda pelo que a consulta ao Inter responde. Um aviso falso vira, no máximo, uma consulta a mais.
- **Interface opcional:** nem todo banco faz tudo. `bank.MethodSupporter` diz as formas que o banco oferece (o Inter, por enquanto, não faz Pix Automático) e `bank.BoletoPDFer` diz que ele entrega o PDF. Quem usa pergunta com um type assertion; o banco simulado, que faz tudo, não precisa implementar nada a mais.

