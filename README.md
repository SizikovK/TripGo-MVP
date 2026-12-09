# TripGo — лабораторная работа 4

Сервис поездок поддерживает HTTP и gRPC, публикует события завершения
и принимает команды создания поездок из Kafka. Дополнительные задания
со сквозной трассировкой и потоковой подпиской не выполнялись.

## Запуск

Нужны Go версии из `go.mod`, Make, `protoc` и установленный `tripgoctl`.
Для ручной проверки gRPC нужен `grpcurl`. Go-плагины protobuf закреплены в `go.mod`.

```bash
tripgoctl cluster start
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

`environment.toml` выбирает лабораторную 4 с PostgreSQL, observability, Push Service и Redpanda.
Адреса БД, коллектора, Jaeger, Prometheus и Grafana берутся из `tripgoctl connect`.
Используйте сгенерированный `.env`; `.env.example` показывает остальные параметры.
Не заменяйте свои адреса и секреты примерами из репозитория.
Порты примера соответствуют проверенному локальному окружению и могут отличаться.

Если `.env` остался от предыдущих работ, обновите `DATABASE_URL`,
`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_PROTOCOL`, `PUSH_GRPC_ADDR` и `BROKER_BROKERS`
по данным `connect`.
Для OTLP endpoint используется URL `http://localhost:<порт>`.
`PUSH_GRPC_ADDR` и `BROKER_BROKERS` задаются как `host:port`, без схемы.
Переменные процесса имеют приоритет над `.env` при запуске Go-приложения.

По умолчанию HTTP слушает `:8080`, gRPC — `:9091`. PostgreSQL проверяется перед запуском сервера.
Недоступность настроенного коллектора не мешает обслуживать запросы.
Ctrl+C и SIGTERM запускают graceful shutdown в пределах `SHUTDOWN_TIMEOUT`.

## Команды

| Команда | Действие |
|---|---|
| `make build` | Сборка всех пакетов |
| `make run` | Запуск сервиса |
| `make generate` | Генерация OpenAPI, protobuf и моков |
| `make test` | Unit-тесты с `-race`, двумя запусками и отчётом покрытия |
| `make test-integration` | Тесты с тегом `integration`, реальной БД и брокером, `-race` и двумя запусками |
| `make lint` | Обязательные линтеры и ограничения зависимостей |
| `make migrate` | Применение существующих миграций |
| `make migrate-status` | Состояние миграций |
| `make migrate-down` | Откат одной последней миграции с удалением её таблицы |
| `make docker-run` | Сборка и запуск контейнера на порту 8001 |

Makefile читает `.env` как набор присваиваний Make. Для значений со специальными
символами Make используйте подходящее экранирование или аргументы команды.
`coverage.out`, `.env` и `.tripgo/` не коммитятся.

## Архитектура

```text
cmd/trip-service        конфигурация, запуск, ожидание остановки
internal/container      создание и связывание зависимостей
internal/domain/trip    поездка, валидация, переход статуса, ошибки
internal/model          типы обмена между слоями
internal/usecase/trip    create, get, finish
internal/usecase/position create, list
internal/http/trip       create, get, finish и преобразование моделей
internal/http/position   create, list
internal/http/domainerror преобразование ошибки в Problem
internal/http/middleware  recover, tracing, logging, metrics
internal/repository/trip  параметризованные SQL-запросы
internal/infra/postgres   пул и инструментирование pgx
internal/infra/postgres/transaction менеджер транзакций
internal/infra/telemetry  OTLP, логгер и бизнес-метрики
internal/infra/clock      часы и адаптер тикера для подмены в тестах
internal/worker/positions сканер, очередь и фиксированный пул воркеров
internal/grpc/trip       пять gRPC-методов и преобразование моделей
internal/grpc/domainerror единый перевод ошибок в gRPC-коды
internal/grpc/middleware recover, tracing, logging, metrics
internal/consumer/tripcommands обработка команд и DLQ
internal/infra/kafka     producer, consumer, ручной коммит и лаг группы
internal/gateway/events  JSON-событие завершения поездки
internal/gateway/push    gRPC-клиент Push Service
internal/generated      OpenAPI и protobuf
```

Путь запроса: HTTP → usecase → доменная модель и интерфейсы → репозиторий → БД.
Домен и usecase не импортируют HTTP, pgx, squirrel или сгенерированный API.
API-модели преобразуются только в транспорте. `model` переиспользует доменные
типы через алиасы, чтобы не дублировать одинаковые структуры.
HTTP-обработчик реализует сгенерированный `api.ServerInterface`; соответствие
проверяется компилятором. Маршруты подключаются через `api.HandlerWithOptions`,
запросы и ответы используют DTO из OpenAPI.

Интерфейсы объявлены в `contract.go` у потребителя и не экспортируются.
Usecase получает только необходимые методы репозитория и менеджера транзакций.
Хендлер получает интерфейс своего usecase. Моки генерируются рядом с тестами
через `go:generate`, отдельного пакета mocks нет.

Конкретные зависимости создаёт только `container.New`. В `main` остаются конфиг,
вызов контейнера, запуск HTTP/gRPC и ожидание ошибки или сигнала. Существующий путь
`cmd/trip-service` сохранён, чтобы команды запуска и Dockerfile не менялись.
Логгер передаётся зависимостью; глобального бизнес-логгера и глобального пула нет.
Правила зависимостей проверяет `depguard` в `.golangci.yml`.

Переход `active → completed` описывает доменный метод `Trip.Finish`.
Репозиторий сохраняет его условным `UPDATE ... WHERE status = 'active'`:
два одновременных завершения дают один успех и один конфликт.
Частичный уникальный индекс запрещает две активные поездки одному водителю.

Создание и завершение записывают историю в том же `TxManager.Do`.
Транзакция хранится в контексте; вложенный `Do` использует её повторно.
Ошибка или паника вызывают откат. Вне `Do` репозиторий использует пул.
Изоляция `Read Committed` достаточна, поскольку конкурентные изменения защищены
индексом и условным UPDATE, а не проверкой состояния только в Go.
Уровень `Serializable` потребовал бы дополнительной обработки ошибок сериализации
и повторов транзакций без необходимости для этих операций.

Индекс `trips_one_active_per_driver_idx` по `driver_id` для `status = 'active'`
проверяет уникальность и при конкурентных INSERT. Нарушение этого ограничения
возвращается клиенту как `409 driver_busy`.

При конкурентном завершении PostgreSQL блокирует изменяемую строку: второй
UPDATE ждёт окончания первой транзакции. После её коммита условие
`status = 'active'` проверяется повторно и уже не выполняется. Репозиторий
проверяет число обновлённых строк и возвращает `409 trip_completed`, если поездка
существует, или `404 trip_not_found`, если её нет. Если первая транзакция откатилась,
второй запрос может успешно завершить поездку. История добавляется только после
успешного UPDATE в той же транзакции, поэтому повторной записи о завершении нет.

## Конфигурация

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `DATABASE_URL` | Обязательна | PostgreSQL |
| `HTTP_ADDR` | `:8080` | HTTP-сервер |
| `LOG_LEVEL` | `info` | Уровень логов |
| `SHUTDOWN_TIMEOUT` | `30s` | Общий бюджет остановки |
| `DATABASE_MAX_CONNS` / `DATABASE_MIN_CONNS` | `25` / `5` | Размер пула |
| `DATABASE_CONNECT_TIMEOUT` | `5s` | Подключение и стартовый Ping |
| `DATABASE_QUERY_TIMEOUT` | `3s` | Операция БД, readiness и cleanup транзакции |
| `DATABASE_MAX_CONN_LIFETIME` | `30m` | Срок жизни соединения |
| `HTTP_READ_TIMEOUT` | `10s` | Чтение запроса |
| `HTTP_READ_HEADER_TIMEOUT` | `5s` | Чтение заголовков |
| `HTTP_WRITE_TIMEOUT` | `15s` | Запись ответа |
| `HTTP_IDLE_TIMEOUT` | `60s` | Keep-alive |
| `OTEL_SERVICE_NAME` | `trip-service` | Имя сервиса |
| `SERVICE_VERSION` | `local` | Версия сборки в ресурсе OTel |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Обязательна | URL коллектора |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` | `grpc` или `http/protobuf` |
| `OTEL_TRACES_SAMPLER` | `parentbased_always_on` | Стратегия сэмплирования |
| `OTEL_TRACES_SAMPLER_ARG` | `1` | Доля для `traceidratio` / `parentbased_traceidratio` |
| `OTEL_METRIC_EXPORT_INTERVAL` | `5000` | Период экспорта в миллисекундах |
| `OTEL_RESOURCE_ATTRIBUTES` | Стандартные env OTel | Дополнительные атрибуты ресурса |
| `POSITION_CHECK_INTERVAL` | `30s` | Период проверки и повторного запроса координаты |
| `POSITION_STALE_AFTER` | `60s` | Сколько времени координата считается свежей |
| `POSITION_WORKERS` | `4` | Число воркеров |
| `POSITION_QUEUE_SIZE` | `100` | Вместимость FIFO-канала |
| `GRPC_ADDR` | `:9091` | Адрес gRPC-сервера |
| `PUSH_GRPC_ADDR` | Обязателен | gRPC-адрес Push Service из `connect` |
| `BROKER_BROKERS` | Обязателен | Адреса брокеров через запятую |
| `TRIP_EVENTS_TOPIC` | `trip.events.v1` | События завершения |
| `TRIP_COMMANDS_TOPIC` | `trip.commands.v1` | Команды создания |
| `TRIP_COMMANDS_DLQ_TOPIC` | `trip.commands.v1.dlq` | Необработанные команды |
| `CONSUMER_GROUP` | `trip-service` | Группа потребителя |
| `CONSUMER_WORKERS` | `4` | Максимум одновременно обрабатываемых партиций |
| `BROKER_REQUEST_TIMEOUT` | `3s` | Таймаут публикации, коммита и запроса лага, не меньше 1s |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Таймаут одной попытки отправки |

По умолчанию ресурс содержит `service.namespace=tripgo` и
`deployment.environment=local`. Самплеры `always_on`, `always_off` и их
`parentbased`-варианты также поддерживаются. Длительности должны быть
положительными, размер пула — `0 <= min <= max`, `max > 0`.

## Опрос устаревших поездок

```text
тикер → SQL-выборка → ограниченный FIFO-канал → фиксированные воркеры → Push Service
                         ↑
              отмена после сохранения координаты
```

Один сканер раз в `POSITION_CHECK_INTERVAL` выбирает активные поездки,
у которых `COALESCE(last_position_at, started_at)` старше `POSITION_STALE_AFTER`.
Условие времени и сортировка по давности находятся в SQL. Выборка без `LIMIT`:
батчи относятся к дополнительному заданию. Индекс и результат проверки
на 5000 поездках описаны в [docs/lab03-explain.md](docs/lab03-explain.md).

Очередь вмещает `POSITION_QUEUE_SIZE` задач. Постановка неблокирующая:
при заполнении задача получает `dropped` и лог Warn. Поездка остаётся в БД
и снова попадёт в выборку на следующем тике. Отдельного времени отправки пуша
не храним: паузой между повторными запросами служит период сканера.

Map ожидающих и обрабатываемых задач защищена mutex. Пока задача не завершена,
повторная постановка даёт `duplicate`. После коммита координаты usecase
вызывает отмену через интерфейс очереди. Из канала физически извлечь произвольную
задачу нельзя: воркер пропускает её, если запись в map уже удалена или заменена.
Проверяется именно экземпляр задачи, поэтому старая отменённая задача не затронет
новую задачу той же поездки. Уже начавшийся gRPC-вызов отменой ожидающей задачи
не прерывается.

Воркеров ровно `POSITION_WORKERS`, они не создают горутину на каждую задачу.
Одна попытка ограничена `PUSH_REQUEST_TIMEOUT`; ошибки Push Service не останавливают
воркер. gRPC-соединение создаётся один раз, запросы строятся сгенерированным клиентом.
HTTP-реализация Push-гейтвея удалена; интерфейс и пул не менялись при замене транспорта.
Коды `UNAVAILABLE`, `DEADLINE_EXCEEDED`, `RESOURCE_EXHAUSTED` различаются
в сообщениях ошибок и атрибуте `rpc.grpc.status_code` метрики клиента.
Ретраев и rate limiter в этой работе нет.

Задача хранит SpanContext проверки. Воркер создаёт отдельный корневой спан
со span link на проверку, а исходящий gRPC-вызов становится его дочерним спаном.
Контекст сканера не используется как контекст жизни задачи.

При остановке одновременно прекращается приём HTTP и gRPC, активные запросы
дожидаются завершения (`Shutdown` и `GracefulStop`). Затем consumer заканчивает
текущее сообщение, сканер прекращает постановку задач, воркеры дорабатывают очередь.
После фоновых компонентов закрываются клиенты, телеметрия и БД. Бюджет
`SHUTDOWN_TIMEOUT` общий; по истечении процесс завершается принудительно.
Для сканера и валидации доступны подменяемые тикер и часы.

Дашборд пула: [deploy/grafana/positions.json](deploy/grafana/positions.json).
После импорта в Grafana откройте `/d/tripgo-lab03`.
Он показывает размер очереди, занятых воркеров, сохранённые координаты,
`queued/duplicate/dropped`, результаты пушей и их длительность.

Проверка третьей работы под нагрузкой: 200 активных поездок, 2 воркера, очередь на 10 задач.
Задержка Push Service — 5 с, таймаут отправки — 1 с. На скриншоте заняты
2 воркера, в очереди 6 задач, растёт `dropped`, а вызовы завершаются
по таймауту примерно через секунду. HTTP-ручки при этом продолжают работать.

![Метрики пула под нагрузкой](docs/images/lab03-pool.png)

## Телеметрия

Данные идут через OTLP в коллектор, затем в Jaeger и Prometheus/Grafana.
Порядок middleware: Recover → Tracing → Logging → Metrics → роутер.
HTTP-спаны называются по методу и шаблону маршрута. В атрибутах и метриках
используется `/api/v1/trips/{tripId}`, а не конкретный UUID.
W3C TraceContext принимается из HTTP-заголовков.

SQL инструментируется на уровне пула через `otelpgx`. Обёртка tracer добавляет
имя таблицы и DB-гистограмму с нужными атрибутами. Репозиторий не знает про OTel.
Бизнес-счётчики увеличиваются только после успешного Commit, активные поездки
измеряются по БД при сборе gauge.

Метрики: `http.server.request.duration`, `http.server.active_requests`,
`db.client.operation.duration`, `tripgo.trips.created`, `tripgo.trips.completed`,
`tripgo.trips.active`. Prometheus преобразует точки в подчёркивания и добавляет
суффиксы единиц измерения, histogram и counter.

Логи — JSON с `service`, `trace_id` и `span_id`. На запрос пишется одна access-запись:
2xx/4xx — Info, 5xx — Error. Бизнес-события пишутся отдельно после успешной операции.
Тела и секреты не логируются. Recover возвращает безопасный `500 internal_error`
и записывает панику со стеком.

Готовый дашборд: `deploy/grafana/tripgo.json`. Его можно импортировать в Grafana
через Dashboards → New → Import. Используется datasource `prometheus` окружения курса.
Адреса интерфейсов и учебные реквизиты печатает `tripgoctl connect`.

![Трейс HTTP и PostgreSQL](docs/images/jaeger.png)

![Метрики TripGo](docs/images/grafana.png)

## API

POST `/api/v1/trips` создаёт поездку и возвращает 201 и Location.
GET `/api/v1/trips/{tripId}` возвращает поездку, POST на `/finish` завершает её.
Ошибки 400/404/409/500 имеют формат `application/problem+json`.
`/health` отвечает без БД, `/ready` проверяет Ping и отдаёт 200 или 503.

POST `/api/v1/trips/{tripId}/positions` сохраняет точку и возвращает `201`.
GET по тому же пути возвращает `200` и все точки в порядке `recorded_at`, `id`.
У существующей поездки без координат ответ — `{"positions":[]}`.
Сохранение в завершённую поездку даёт `409`, отсутствующая поездка — `404`.
Координаты вне диапазона, пропущенные поля и время более чем на минуту
в будущем дают `400`. Старые координаты принимаются.

INSERT точки и обновление `last_position_at` находятся в одной транзакции.
Сначала условный UPDATE блокирует активную поездку, поэтому завершение
не может вклиниться между проверкой статуса и записью точки.
`GREATEST(last_position_at, recorded_at)` сравнивает времена в SQL:
опоздавшая точка сохраняется в маршрут, но не уменьшает `last_position_at`.

```bash
curl -i localhost:8080/ready
curl -i -X POST localhost:8080/api/v1/trips \
  -H 'Content-Type: application/json' \
  -d '{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c","driver_id":"8860b315-ec86-42eb-a17c-7c163d721ff5","start_point":{"latitude":59.9398,"longitude":30.3146},"end_point":{"latitude":59.929,"longitude":30.3626},"price":1450}'
```

Подставьте ID созданной поездки в `TRIP_ID`:

```bash
TRIP_ID='<id>'
curl -i -X POST "localhost:8080/api/v1/trips/$TRIP_ID/positions" \
  -H 'Content-Type: application/json' \
  -d "{\"coordinates\":{\"latitude\":59.93,\"longitude\":30.33},\"recorded_at\":\"$(date -u +%FT%TZ)\"}"
curl -i "localhost:8080/api/v1/trips/$TRIP_ID/positions"
```

Для проверки опроса создайте поездку и не отправляйте координаты.
После `POSITION_STALE_AFTER` команда появится в логах:

```bash
tripgoctl environment logs push-service
```

## Docker

Сохранена многостадийная сборка и запуск не от root. Для Docker Desktop укажите
в `.env` `DOCKER_DATABASE_URL`, `DOCKER_OTEL_EXPORTER_OTLP_ENDPOINT` и
`DOCKER_PUSH_GRPC_ADDR`, `DOCKER_BROKER_BROKERS` с хостом
`host.docker.internal` и портами БД/коллектора из `connect`, затем `make docker-run`.
Локальный Go-процесс использует `DATABASE_URL` и `OTEL_EXPORTER_OTLP_ENDPOINT`
с адресами, доступными компьютеру. Секреты не копируются в образ.
Проверка контейнера: `curl -i localhost:8001/ready`.


## gRPC

Сервис `tripgo.trip.v1.TripService` использует те же usecase, что и HTTP:

| Метод | Действие |
|---|---|
| `CreateTrip` | Создать поездку |
| `GetTrip` | Получить поездку |
| `FinishTrip` | Завершить поездку |
| `AddPosition` | Сохранить координату |
| `ListPositions` | Получить маршрут; доступны `from`, `to`, `limit` |

Proto: [contracts/proto/trip/v1/trip_service.proto](contracts/proto/trip/v1/trip_service.proto).
Времена — `Timestamp`, деньги — `int64`, статус — enum с нулевым `UNSPECIFIED`.
Включены стандартный health check и reflection.

| Ошибка | gRPC | HTTP |
|---|---|---|
| Валидация | `INVALID_ARGUMENT` | 400 |
| Поездка не найдена | `NOT_FOUND` | 404 |
| Поездка завершена | `FAILED_PRECONDITION` | 409 |
| Водитель занят | `ALREADY_EXISTS` | 409 |
| Внутренняя ошибка | `INTERNAL` | 500 |

Внутренние детали попадают только в логи. В interceptor создаётся спан,
записывается `rpc.server.duration` с методом и кодом результата, паника
превращается в `INTERNAL`. Для Push Service записывается `rpc.client.duration`.
Сквозной проброс контекста через сеть относится к дополнительному заданию.

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"service":"tripgo.trip.v1.TripService"}' localhost:9091 grpc.health.v1.Health/Check
grpcurl -plaintext -d '{"trip_id":"UUID_ПОЕЗДКИ"}' localhost:9091 tripgo.trip.v1.TripService/GetTrip
```

## Kafka

| Топик | Ключ | Назначение |
|---|---|---|
| `trip.events.v1` | `trip_id` | JSON `TripCompletedEvent` |
| `trip.commands.v1` | `driver_id` | JSON `CreateTripCommand` |
| `trip.commands.v1.dlq` | Исходный ключ | Необработанные команды |

Схемы и готовые примеры: [contracts/events/README.md](contracts/events/README.md).
Топики создаёт окружение, сервис их не создаёт. Событие содержит заголовки
`event_type=trip.completed`, `event_id`, `content-type=application/json`.
UUID `event_id` одинаковый в теле и заголовке.

Usecase завершения дополнен публикацией события после транзакции — это
изменение для Kafka. Перевод Push Service на gRPC не менял usecase и их тесты.

Событие публикуется после коммита завершения поездки. При ошибке публикации
клиент всё равно получает успешный ответ: поездка уже завершена. Ошибка
логируется на уровне Error и увеличивает `tripgo.events.published{result="error"}`.
**Событие может потеряться между коммитом БД и публикацией**, например при
падении процесса, а также при недоступном брокере. Outbox в этой работе не реализуется.

Consumer использует группу `trip-service`, автокоммит отключён. В одной
партиции сообщения обрабатываются последовательно; разные партиции могут
работать параллельно, максимум — `CONSUMER_WORKERS`. Ключ `driver_id` сохраняет
порядок команд одного водителя. Партиция приостанавливается на время обработки своей порции, остальные
продолжают читаться. При отзыве партиции consumer заканчивает текущее сообщение
и только затем возвращает её группе.

Идемпотентность обеспечивается таблицей `processed_commands`. Внутри `TxManager`
берётся транзакционная advisory-блокировка по `command_id`, проверяется его наличие,
вызывается существующий usecase создания и сохраняется идентификатор команды.
Блокировка защищает от одновременных повторов; все записи коммитятся вместе.
При повторе поездка не создаётся, результат — `duplicate`. Новый `command_id`
при занятом водителе является ошибкой и уходит в DLQ.

```text
сообщение → JSON и валидация → транзакция создания → коммит оффсета
                      ошибка ↘ DLQ → коммит оффсета
```

Неизвестные JSON-поля игнорируются. Ошибки разбора, валидации и БД сразу
отправляются в DLQ, без повторов бизнес-обработки. Исходные тело, ключ и заголовки
сохраняются; добавляются `dlq.reason`, `dlq.error`, `dlq.original_topic`,
`dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at`.
Отправка логируется уровнем Error. Если сама публикация DLQ или коммит оффсета
не удались, оффсет не подтверждается и позиция чтения возвращается к сообщению:
это предотвращает потерю команды. При повторной доставке успешной команды
срабатывает inbox. Гарантия обработки — at-least-once.

Метрики: `messaging.publish.duration`, `tripgo.events.published` (`ok/error`),
`tripgo.commands.consumed` (`ok/duplicate/dlq`), `tripgo.consumer.lag`.
Лаг вычисляется по состоянию группы в брокере при сборе метрики.

Для ручной проверки откройте Redpanda Console по адресу из `tripgoctl connect`:

1. Опубликуйте валидную команду из контракта с ключом `driver_id`.
2. Отправьте её повторно с тем же `command_id`: второй поездки не будет.
3. Отправьте битый JSON, затем валидную команду: битое сообщение попадёт в DLQ,
   следующая команда обработается.
4. Завершите поездку через HTTP или gRPC и проверьте событие в `trip.events.v1`.
5. Для PR сделайте скриншот DLQ-сообщения с телом и заголовками.

Интеграционные тесты используют БД и брокер из `.env`; для отдельного тестового
окружения можно задать `TEST_DATABASE_URL` и `TEST_BROKER_BROKERS`.
Тесты создают отдельные схемы БД, временные топики и группу.
