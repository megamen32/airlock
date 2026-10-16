# ADK pilot v0.1.0

## Base and scope

Public upstream: airlockrun/airlock, v0.7.0,
commit e605529334a250d3158d546b5702c7651eb052c6.
Branch: feat/adk-runtime-pilot. Annotated tag: adk-pilot-v0.1.0.
This branch starts directly at that public release, not at the fork main or
internal history. It contains only the native ADK pilot, its necessary chat
fixes, focused tests and this note. No deployment scripts, browser setup,
example app, extra CI or private operational data are included.

## Changes and activation

Google ADK Go v2.6.0 performs the model/tool loop through the existing Airlock
prepared model, authenticated broker and durable history. Sol types remain at
the compatibility boundary; the pilot does not run Sol or silently fall back.
Only four existing production source files change: service/chat/service.go,
frontend/src/stores/chat.ts, frontend/src/utils/messageGroup.ts and
frontend/src/views/AgentChatView.vue. With go.mod, go.sum and regenerated
THIRD_PARTY_NOTICES.md, seven existing upstream files change in total.
The engine adapter lives in service/adkchat. Startup routing and engine bindings
live in the new service/chat/runtime*.go files; frontend helpers live in new
requestEpoch.ts and visibleAssistantText.ts files. Existing call sites stay small.

Set AIRLOCK_ADK_PILOT_AGENT_ID in the backend to the canonical nonzero UUID of
one new test app. Empty keeps stock routing; invalid input is rejected.
The app must provide the reviewed read-only adk_echo, adk_sum and
adk_runtime_info handlers. Names alone do not make arbitrary handlers safe.
Existing authorization remains mandatory. No shell, JavaScript, external sends
or other-app tools are added. Other app chats, system agent, app builder and
long-running task agents retain their existing runtime.

Select the execution model through the app's native Models settings.
The accepted live setup used glm-5.3-flash through an existing Z.AI Coding
provider. That is deployment configuration, not a hard-coded provider/key or
an automatic effect of checking out this branch. Build/system defaults remain
unchanged. Credentials, network rules, accounting and run ownership stay with
Airlock. Calls are serial and persisted before invocation; results are stored
before display. Unknown/duplicate calls, unsupported metadata, truncation,
limits and cancellation are explicit, not silently converted to success.

Cancel is available before first output once the run ID is admitted. Late
responses from a cancelled request cannot claim the next run. Typed reasoning
is not reintroduced through the transcript text fallback. A narrow MiniMax
adapter uses the existing goai reasoning middleware and preserves model history.

## Small extension boundary and mixed runtimes

`service/chat/runtime.go` defines the narrow adapter contract and selects one
adapter from the admitted app scope before catalog/history preparation. That
same value performs the run. `runtime_bindings.go` is the only engine registration
site. `runtime_config.go` parses a private startup snapshot, not a mutable global.
No engine name, user ID or authority is accepted from prompt text.

The default remains stock Sol. The legacy single-app environment variable still
works. For several applications, optionally configure a JSON object (example IDs):

```sh
AIRLOCK_CHAT_RUNTIME_ROUTES='{"00000000-0000-4000-8000-000000000001":"adk","00000000-0000-4000-8000-000000000002":"sol"}'
```

Unlisted apps use Sol. Only registered `sol` and `adk` names ship here. Invalid or
noncanonical UUIDs, duplicate keys, unknown engines, trailing input and conflicting
legacy assignments fail startup; a selected engine failure never falls back to
another engine. Multiple ADK apps still have the same read-only pilot restrictions.
Operators must review their actual tool handlers: matching names are not a sandbox.

To add another engine, implement its preflight and Run adapter and register it
in runtime_bindings.go. Auth, API, service preparation, execution origins,
leases and settlement do not need engine-specific branches. Model/tool/history/
event translation and capability tests are still required for each new SDK.
The compatibility contract still uses agentsdk/chatruntime.Input and sol.RunResult,
including Sol-shaped history/checkpoint types; it is not an independent universal
wire protocol. Extracting the adapter into a versioned module later may require
a small public contract, but does not require scattering engine checks through
Airlock. No new module/service/plugin loader is introduced just for this seam.

Side-by-side means different admitted app runs in the same process, not concurrent
writers in one conversation. Do not change a populated app's engine while work or
suspended runs exist; prefer a new app and new conversations for migration. This
patch does not migrate old histories, pin an engine in the database, translate
suspended checkpoints, orchestrate a multi-engine DAG or promise safe automatic
failover. Those are separate contracts, not a registry feature.

Frontend lifecycle counters are per-store helpers, never cross-user globals.
visibleAssistantText projects existing typed parts without deleting durable
reasoning. The Cancel markup keeps its small local hook: replacing two lines
with a new component layer would increase the maintenance burden.

## Проверено на живом стенде

Приёмка: 17 октября 2026 Europe/Berlin, 16 октября 22:08–22:12 UTC.
Штатный авторизованный чат, затем сверка статусов, tool results, модельного
ledger и журнала выбора runtime.

| Проверка | Результат | Время run |
| --- | --- | --- |
| adk_sum(31,53) | 84, контрольное слово принято | 12,718 с |
| Продолжение из истории | adk_sum(84,16)=100, слово вспомнено | 9,173 с |
| Отмена до первого текста | Серверный cancelled | 1,048 с |
| Новый запрос после отмены | 15, эхо слова, серверное время | 11,609 с |

Все семь модельных вызовов выполнены на glm-5.3-flash, все четыре runs
подтверждают Google ADK v2.6.0. Пять tool results имеют разные call ID.
История и результат сохранились после reload. Рассуждения хранятся отдельно
от видимого ответа. Системные назначения и остальные 13 приложений не менялись.
Health после проверки: db=true, s3=true. Это одиночные замеры, не бенчмарк.
Ранее новый отдельный диалог не получил слово из другой беседы и не имитировал
отсутствующий shell. Это не полный межпользовательский аудит.

## Tests and provenance

Before the original deployment, focused ADK and stock-dispatch/draining checks,
static backend build, 29 frontend tests, typecheck and production build passed.
Real installed provider SSE parsers were tested with local fake transport,
store and broker: lifecycle, history, tool ordering, duplicate calls, limits,
redaction, cancellation and exactly-once usage. MiniMax reasoning was checked
by local fixtures, not by the live GLM calls.

The live results above belong to the deployed pilot before this publication-only
routing/helper refactor. Its ADK execution/translation code is retained; obsolete
single-engine configuration was removed from the ADK package. New routing and
helper contracts are verified separately below. This branch was not redeployed
over that live instance, so local tests are not presented as a new live canary.
Only our focused tests are exported, without private integration suites.

The first exported-tree check was refused by the resource guard; that historical
failure is retained. The publication review uses the ordinary bounded native
runner with a project-local receipt, not changed guard/cgroup limits. No new CI
workflow or infrastructure-starting broad integration suite is added.

### Fresh publication checks, 17 October 2026

The current routing/helper code passed `gofmt -s`, whitespace checks, the focused
Go tests in service/adkchat and service/chat, `go vet` for those packages and the
full public `airlockvet ./...` scan. The production Go source also compiled into
a static backend binary. The new tests exercise real Sol and ADK runners with
local prepared-model fixtures concurrently, separate histories/events, a third
injected adapter, immutable startup config, strict rejection and no fallback.
They also compare stream-disconnect cancellation with direct stock Sol: a
buffered stock answer may return nil while its host context is cancelled; no
Sol behavior was changed just to satisfy an incorrect test expectation.

Frontend verification used a fresh ordinary dependency installation in a bounded
stage whose 144 source files matched the worktree by SHA-256. All 5 test files /
12 tests passed, as did typecheck, license checks and the production build.
Earlier package-store relocation/setup failures and the initial overstrict Sol
test expectation remain in the private evidence, not relabelled as passes.
The successful frontend run recorded native cleanup with no swap or OOM.

`go mod tidy -diff` is deliberately NOT reported clean. It proposes a broad
cleanup of retained module entries; its output and compiled module graph match
the pre-refactor ADK commit, and this refactor did not alter go.mod/go.sum.
That comparison is against the prepared ADK commit, not proof that clean upstream
v0.7.0 has an identical tidy diff. Tests, vet and builds used readonly modules.
Mass deletion of unrelated module entries was left out of this minimal patch.
The root generated notices were checked against the compiled dependency graph,
including Google ADK and genai.

For independent verification in an appropriately bounded environment:

```sh
export GOWORK=off
go test -mod=readonly -count=1 -timeout=180s ./service/adkchat ./service/chat
go vet -mod=readonly ./service/adkchat ./service/chat
go run -mod=readonly ./cmd/airlockvet ./...
CGO_ENABLED=0 go build -mod=readonly ./cmd/airlock
cd frontend
pnpm install --frozen-lockfile
pnpm exec vitest run --maxWorkers=1 --no-file-parallelism
pnpm run typecheck
pnpm run check:licenses
pnpm run build
```

These Go commands target this public tree, not an internal checkout with an
infrastructure-starting TestMain. Frontend package versions/lockfile are unchanged.

## Repository conventions and release scope

CONTRIBUTING.md and airlockvet/README.md were read against the exact public
v0.7.0 source. The public-core analyzer is used, not the private enterprise
`check` mode. No new analyzer suppressions, inline role checks, origin factories,
query access in handlers or local protocol types are added. Authorization,
execution origins, broker enforcement, leases, settlement, API/proto and database
files remain unchanged. Boundary analysis is not a complete security proof.

The AGPL license and original notices are retained. THIRD_PARTY_NOTICES.md is
regenerated from the actual compiled module graph using the upstream generator's
LICENSE/NOTICE recipe; there are no missing-license placeholders or local paths.
Frontend package.json and its lockfile are unchanged. ADK/genai and the necessary
module versions are pinned. No unrelated dependency upgrade campaign is included.

The public tag's CONTRIBUTING.md mentions a version-check script/hook that is not
included in that export, and contains conflicting dev/main PR guidance. No new
hook is invented to stand in for it. This user-requested branch starts at v0.7.0;
main and the source Version are untouched. This is an experimental source tag,
not an upstream release: published-image smoke, full infrastructure integration,
vulnerability release gates and enterprise checks are not claimed.

No upstream PR is opened and no CLA is signed for the owner. Before an upstream
submission the owner must read/understand the diff, be able to defend its design
and fulfill the project's human review and CLA requirements.

## Что осталось

Ответ буферизуется до конца модельного шага; token streaming не подключён.
Нет вложений, мультимодальности, approvals/resume, signed continuation,
автоматической compaction, миграции старых сессий и write-tools.
Мгновенная отметка CANCELLED исчезает после reload, серверный статус сохраняется.
Полный аудит изоляции и сравнительный нагрузочный тест не выполнены.
Это проверенный read-only пилот, не полная production-замена Sol.

## Далее: готовые внешние компоненты

Сначала сохранить эту точку, довести отметку отмены, streaming, ограничения,
reconnect и восстановление. Затем отдельно сокращать адаптеры модели,
инструментов, истории и долгих задач, используя готовые ADK/goai-компоненты.
Не создавать второй собственный цикл агента или второй источник прав/истории.

Каждый перенос проверять на одном приложении: права, fencing, отмена,
восстановление, exactly-once effect/учёт и явный неизвестный исход внешнего
действия. Substrate/AgentExecutor оценивать отдельным экспериментом; этот тег
их не устанавливает и не доказывает снижение стоимости сопровождения.

Обновления закреплённых зависимостей: проверяемый PR, контрактные тесты,
canary, продвижение принятого артефакта. Непроверенный latest и массовый
автоматический переход в этом выпуске не внедрены.

## Rollback

Disable the UUID opt-in and restart the backend through the existing workflow.
To remove every pilot code/dependency/UI change, redeploy retained stock
backend/frontend artifacts. No new database migration is added: do not restore
an old database over new messages merely to switch runtimes. This publication
does not redeploy the working instance or publish production images.
