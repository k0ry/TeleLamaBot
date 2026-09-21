# TeleLamaBot

Простой Telegram-бот на Go, который отправляет каждое текстовое сообщение локальной языковой модели через Ollama или vLLM и возвращает ответ в Telegram.

Бот работает без памяти: каждый запрос содержит только текущее сообщение пользователя. Telegram Bot API вызывается напрямую через `net/http`, без Telegram SDK и сторонних Go-библиотек.

## Возможности

- Telegram long polling через `getUpdates`;
- Ollama `/api/chat`;
- OpenAI-совместимый Chat Completions API vLLM;
- настраиваемый список моделей и модель по умолчанию;
- выбор модели командами `/models` и `/model`;
- ограниченная очередь и настраиваемое число параллельных LLM-запросов;
- автоматическое разбиение ответов длиннее 4096 символов;
- таймауты, повтор Telegram-запроса после HTTP 429 и graceful shutdown;
- только стандартная библиотека Go.

Подробные требования и решения описаны в [SPECIFICATION.md](SPECIFICATION.md).

## Требования

- Go 1.22 или новее;
- аккаунт Telegram;
- работающий сервер Ollama или vLLM;
- доступ к `api.telegram.org` с компьютера, на котором запускается бот;
- доступ этого компьютера к адресу LLM-сервера.

## 1. Создание бота в Telegram

1. Откройте официальный аккаунт [@BotFather](https://t.me/BotFather) в Telegram. Проверяйте точное имя и синюю отметку верификации.
2. Отправьте команду `/newbot`.
3. Укажите отображаемое имя, например `TeleLama`.
4. Укажите уникальное имя пользователя. Обычно оно должно заканчиваться на `bot`, например `my_telelama_bot`.
5. BotFather выдаст токен вида `123456789:AA...`. Скопируйте его в безопасное место. Токен даёт полный контроль над ботом.

Рекомендуется также настроить меню команд:

1. Отправьте BotFather команду `/setcommands`.
2. Выберите созданного бота.
3. Отправьте:

```text
start - справка
models - доступные модели
model - текущая модель или выбор модели
usage - статистика ваших запросов
```

Официальная инструкция Telegram: [From BotFather to Hello World](https://core.telegram.org/bots/tutorial).

### Работа в группах

В личном чате дополнительных настроек не требуется. По умолчанию Privacy Mode ограничивает обычные сообщения, которые бот получает в группе.

Если бот должен отправлять в LLM все текстовые сообщения группы:

1. В BotFather выполните `/setprivacy`.
2. Выберите бота.
3. Выберите `Disable`.
4. Если бот уже добавлен в группу, удалите и добавьте его повторно.

Отключайте Privacy Mode только осознанно: после этого сообщения участников группы будут передаваться вашему LLM-серверу. Подробнее: [Telegram Bot Features — Privacy Mode](https://core.telegram.org/bots/features#privacy-mode).

## 2. Запуск LLM

Нужно выбрать один провайдер на каждый запуск приложения.

### Вариант A: Ollama

Установите Ollama по [официальной инструкции](https://docs.ollama.com/quickstart), затем загрузите модель:

```bash
ollama pull llama3.2
```

Проверьте список локальных моделей:

```bash
ollama ls
```

Если сервер ещё не запущен отдельным приложением или сервисом:

```bash
ollama serve
```

По умолчанию API доступно по адресу `http://127.0.0.1:11434`. Проверить его можно так:

```bash
curl http://127.0.0.1:11434/api/chat -d '{
  "model": "llama3.2",
  "messages": [{"role": "user", "content": "Привет"}],
  "stream": false
}'
```

Если Ollama запущена на другом компьютере, настройте её прослушивание сетевого интерфейса через `OLLAMA_HOST`, ограничьте доступ межсетевым экраном и укажите в `.env` полный адрес, например:

```dotenv
LLM_BASE_URL=http://192.168.1.50:11434
```

Ollama по умолчанию слушает только `127.0.0.1`. Инструкция для доступа по сети: [Ollama FAQ](https://docs.ollama.com/faq#how-can-i-expose-ollama-on-my-network).

> Ollama API по умолчанию не требует токен. Не публикуйте порт `11434` напрямую в интернет.

### Вариант B: vLLM

Установите vLLM по документации вашей платформы. Типовой вариант с виртуальным окружением Python:

```bash
python3 -m venv .venv
source .venv/bin/activate
python -m pip install vllm
```

Запустите OpenAI-совместимый сервер, подставив подходящую chat-модель:

```bash
vllm serve NousResearch/Meta-Llama-3-8B-Instruct \
  --host 127.0.0.1 \
  --port 8000 \
  --api-key local-secret
```

В `LLM_MODELS` и `LLM_DEFAULT_MODEL` нужно указать имя, под которым модель обслуживает vLLM. При необходимости задайте отдельное имя параметром vLLM `--served-model-name`.

Официальная инструкция: [vLLM OpenAI-Compatible Server](https://docs.vllm.ai/en/latest/serving/online_serving/openai_compatible_server/).

## 3. Установка приложения

Клонируйте репозиторий:

```bash
git clone https://github.com/k0ry/TeleLamaBot.git
cd TeleLamaBot
```

Проверьте Go:

```bash
go version
```

Проект не использует внешние Go-модули, поэтому дополнительная установка зависимостей не требуется.

## 4. Конфигурация

Создайте локальный `.env`:

```bash
cp .env.example .env
chmod 600 .env
```

Откройте `.env` в редакторе и замените значения.

### Пример для Ollama

```dotenv
TELEGRAM_BOT_TOKEN=токен_из_BotFather

LLM_PROVIDER=ollama
LLM_BASE_URL=http://127.0.0.1:11434
LLM_API_KEY=
LLM_DEFAULT_MODEL=llama3.2
LLM_MODELS=llama3.2,qwen2.5,mistral

TELEGRAM_POLL_TIMEOUT=30s
LLM_REQUEST_TIMEOUT=90s
MAX_CONCURRENT_REQUESTS=5
LOG_LEVEL=info
```

Все модели из `LLM_MODELS` должны быть заранее загружены в Ollama. `LLM_DEFAULT_MODEL` должна входить в этот список.

### Пример для vLLM

```dotenv
TELEGRAM_BOT_TOKEN=токен_из_BotFather

LLM_PROVIDER=vllm
LLM_BASE_URL=http://127.0.0.1:8000
LLM_API_KEY=local-secret
LLM_DEFAULT_MODEL=NousResearch/Meta-Llama-3-8B-Instruct
LLM_MODELS=NousResearch/Meta-Llama-3-8B-Instruct

TELEGRAM_POLL_TIMEOUT=30s
LLM_REQUEST_TIMEOUT=90s
MAX_CONCURRENT_REQUESTS=5
LOG_LEVEL=info
```

`LLM_BASE_URL` задаётся без `/api`, `/v1` или завершающего `/`: приложение само добавляет путь нужного API.

### Переменные

| Переменная | Обязательная | По умолчанию | Назначение |
|---|---:|---|---|
| `TELEGRAM_BOT_TOKEN` | да | — | токен, выданный BotFather |
| `LLM_PROVIDER` | да | — | `ollama` или `vllm` |
| `LLM_BASE_URL` | да | — | URL LLM со схемой и портом |
| `LLM_API_KEY` | только при защите vLLM | пусто | Bearer-токен vLLM |
| `LLM_DEFAULT_MODEL` | да | — | модель по умолчанию |
| `LLM_MODELS` | да | — | разрешённые модели через запятую |
| `TELEGRAM_POLL_TIMEOUT` | нет | `30s` | Telegram long-poll timeout, 1–50 секунд |
| `LLM_REQUEST_TIMEOUT` | нет | `90s` | максимальное время генерации |
| `MAX_CONCURRENT_REQUESTS` | нет | `5` | число параллельных генераций |
| `LOG_LEVEL` | нет | `info` | `debug`, `info`, `warn` или `error` |

Значения, уже заданные в окружении процесса, имеют приоритет над `.env`.

## 5. Запуск

Запуск из исходного кода:

```bash
go run ./cmd/bot
```

Или сборка бинарного файла:

```bash
mkdir -p bin
go build -o bin/telelamabot ./cmd/bot
./bin/telelamabot
```

Файл `.env` читается из текущего рабочего каталога, поэтому запускайте приложение из корня проекта либо передавайте конфигурацию системными переменными окружения.

После строки `bot started`:

1. Найдите бота в Telegram по имени пользователя.
2. Нажмите `Start` или отправьте `/start`.
3. Отправьте обычный текст.
4. Проверьте модели командой `/models`.
5. Смените модель: `/model qwen2.5`.

Остановить приложение можно сочетанием `Ctrl+C`. Активные запросы будут отменены, приложение завершит работу корректно.

## Команды Telegram

| Команда | Действие |
|---|---|
| `/start` | показать справку |
| `/models` | показать разрешённые модели и текущий выбор |
| `/model` | показать текущую модель |
| `/model <имя>` | выбрать модель из списка |
| `/usage` | статистика ваших запросов к модели (только личный чат) |

Выбор модели хранится только в памяти. После перезапуска для всех пользователей снова применяется `LLM_DEFAULT_MODEL`.

## Проверка проекта

```bash
go test ./...
go test -race ./...
go vet ./...
```

## Диагностика

### `Telegram rejected the bot token` или HTTP 401

Проверьте `TELEGRAM_BOT_TOKEN`. Убедитесь, что в значение не попали пробелы и что токен не был отозван в BotFather.

### HTTP 409 при `getUpdates`

Обычно одновременно запущен второй экземпляр бота с тем же токеном или для бота настроен webhook. Остановите второй процесс. Если ранее использовался webhook, удалите его через Telegram Bot API перед запуском long polling.

### `connection refused` при обращении к LLM

- проверьте, что Ollama или vLLM запущены;
- проверьте IP, порт и схему в `LLM_BASE_URL`;
- с удалённого компьютера проверьте firewall и адрес прослушивания LLM;
- не добавляйте к `LLM_BASE_URL` путь `/api` или `/v1`.

### Модель не найдена

Для Ollama сравните `LLM_MODELS` с выводом `ollama ls`. Для vLLM сравните имя с моделью, переданной в `vllm serve`, или со значением `--served-model-name`.

### Бот отвечает на команды, но не видит обычный текст в группе

Это ожидаемо при включённом Telegram Privacy Mode. Используйте личный чат либо настройте `/setprivacy` в BotFather, как описано выше.

## Безопасность

- `.env` уже добавлен в `.gitignore`; не используйте `git add -f .env`.
- Не публикуйте Telegram-токен в README, логах, скриншотах и сообщениях.
- Если токен раскрыт, немедленно отзовите его через BotFather и выпустите новый.
- Не выставляйте Ollama/vLLM без аутентификации в публичную сеть.
- По умолчанию приложение не пишет тексты запросов и ответов в лог, только технические метаданные и длины.

## Структура проекта

```text
cmd/bot/             точка входа и сборка зависимостей
internal/bot/        команды, обработка сообщений, очередь и polling
internal/config/     .env, переменные окружения и валидация
internal/llm/        Ollama/vLLM HTTP-клиенты
internal/modelstore/ выбор модели в памяти
internal/telegram/   Telegram Bot API через net/http
```

## Лицензия

[GNU General Public License v3.0](LICENSE).
