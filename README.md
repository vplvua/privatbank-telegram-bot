# privatbank-telegram-bot

Однокористувацький бот: кожні 5 хвилин опитує PrivatBank API (проміжна виписка ФОП) і надсилає нові транзакції в Telegram. Раз на добу шле heartbeat «💚 Бот працює».

Go-бінарник (лише стандартна бібліотека) у distroless-образі, запускається як **Railway Cron Service**: стартує, робить один прохід і завершується. Стан — один JSON-файл на Railway Volume (`STATE_FILE`). Формат той самий, що й у ключі `last_processed_txns` в Upstash Redis у попередньої TS-версії, тож переїзд проходить без cold start.

## Локальний запуск

```bash
brew install go            # Go 1.27+
cp .env.example .env       # заповнити значення
make test lint
DRY_RUN=true make run      # прохід без надсилання в Telegram і без запису стану
make docker-build && make docker-run
```

Змінні середовища: `PRIVATBANK_TOKEN`, `PRIVATBANK_ACCOUNT`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, `STATE_FILE` (локально, наприклад, `./state/state.json`; директорію треба створити заздалегідь) або `KV_REST_API_URL` + `KV_REST_API_TOKEN`, а також необов'язкова `DRY_RUN` (`true`/`false`).

Порада: в `KV_REST_API_TOKEN` можна підставити `KV_REST_API_READ_ONLY_TOKEN`. Для DRY_RUN і для одноразового зчитування стану з Upstash запис не потрібен.

Код виходу: `0` — успіх або skip (банк не в робочій фазі), `1` — помилка проходу (зокрема недоставлені повідомлення), `2` — невалідна конфігурація.

## Налаштування Railway

Railway визнав `railway.json` (Config as Code) застарілим: нові сервіси його не підтримують, а з 2027-01-01 він не читається взагалі. Тому все задається в дашборді сервісу:

| Налаштування | Значення |
|---|---|
| Source | цей GitHub-репозиторій, гілка `feat/go-rewrite` (після мерджу — `main`) |
| Builder | Dockerfile (Railway обирає його сам, якщо в корені є `Dockerfile`) |
| Settings → Cron Schedule | `*/5 * * * *` |
| Restart Policy | Never |
| Volume | один volume, Mount Path `/data` |
| Backups (вкладка сервісу) | увімкнути Daily: для сервісів, що не є базами даних, вони за замовчуванням вимкнені |
| Networking | публічний домен не потрібен |

Змінні:

| Змінна | Значення |
|---|---|
| `PRIVATBANK_TOKEN`, `PRIVATBANK_ACCOUNT`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID` | як зараз у Vercel |
| `STATE_FILE` | `/data/state.json` |
| `RAILWAY_RUN_UID` | `0`. Railway монтує volume від root, а образ працює як `nonroot`. Без цієї змінної бот завершиться з помилкою `state dir /data is not writable` ще до будь-якого надсилання |
| `KV_REST_API_URL`, `KV_REST_API_TOKEN` | лише на час переїзду (див. нижче). Як токен достатньо `KV_REST_API_READ_ONLY_TOKEN` |
| `DRY_RUN` | `true` на час тесту, потім `false` |

Як бот вибирає, де зберігати стан:
- задано `STATE_FILE` → стан у файлі. Якщо директорії немає (volume не змонтовано) або вона недоступна для запису, прохід завершується помилкою. Тихого cold start не буде;
- задано `STATE_FILE`, а також `KV_REST_API_*` → поки файлу ще немає, стан **один раз** зчитується з Upstash. Далі бот працює тільки з файлом і в Upstash нічого не пише;
- задано лише `KV_REST_API_*` → стан в Upstash (стара схема).

Особливості Railway Cron:
- розклад задається в UTC. Для `*/5` це неважливо, бо heartbeat відраховує 24 год від попереднього, а не від годинника;
- поки попередній запуск ще працює, наступний пропускається. Прохід обмежений 2 хвилинами, тож процес завжди завершується;
- час запуску не гарантується з точністю до хвилини.
- поєднання volume і cron-сервісу документація Railway явно не описує. Тому крок 3 нижче перевіряє, що файл справді зберігається між запусками.

## План переключення з Vercel (і відмови від Upstash)

Вихідна точка: стан зараз у Upstash, його пише TS-версія. Мета: стан у файлі на Railway volume, без Vercel і без Upstash, без cold start і без дублів.

1. **Паралельний тест.** Створити сервіс на Railway з налаштуваннями вище: `DRY_RUN=true`, `STATE_FILE=/data/state.json`, `RAILWAY_RUN_UID=0`, Upstash з read-only токеном. У кожному проході в логах має бути `state seeded from secondary store`, далі `deduplicated` з `new: 0`, а для нових транзакцій — `dry run: telegram message not sent` з тим самим текстом, що прийшов від Vercel-версії. У DRY_RUN файл не пишеться, тому «seeded» з'являється в кожному проході, і це нормально.
2. **Перемикання.** Вимкнути cron на Vercel: прибрати `crons` з `vercel.json` у `main` або поставити проєкт на паузу. Після цього стан в Upstash більше не змінюється. На Railway виставити `DRY_RUN=false`.
3. **Перевірка volume.** Перший бойовий прохід логує `state seeded from secondary store` і створює `/data/state.json`. **Другий прохід цього рядка вже не має логувати.** Якщо логує, файл між запусками не зберігся: одразу ввімкнути `DRY_RUN=true` і повернути cron на Vercel. Дочекатися реальної транзакції або heartbeat.
4. **Відмова від Upstash.** Після кількох днів стабільної роботи видалити з Railway змінні `KV_REST_API_URL` і `KV_REST_API_TOKEN`. У лозі `state backend` після цього має бути `type: file` без `seed`.
5. **Прибирання.** Змерджити `feat/go-rewrite` у `main`, перемкнути Railway на `main`. Видалити Vercel-проєкт і інтеграцію Upstash у Vercel (це видалить і базу). Окремим PR можна видалити `internal/storage/upstash.go` і `Seeded`.

**Відкат:**
- до кроку 3: `DRY_RUN=true` на Railway, знову ввімкнути cron на Vercel. Стан в Upstash актуальний;
- після кроку 3 стан в Upstash застарів, і Vercel повторно надішле транзакції за час роботи Railway. Щоб цього уникнути, перед поверненням треба скопіювати файл назад: `railway ssh` або `railway volume files download` → `curl -H "Authorization: Bearer $TOKEN" "$URL" -d "$(jq -c '["SET","last_processed_txns",tojson]' state.json)"`. Для цього потрібен повний, не read-only токен.

## Чому не варто лишатися на Upstash з Vercel

Довідково, станом на грудень 2026. База, створена через Vercel Marketplace, належить команді Vercel, а не проєкту; оплата теж іде через Vercel. Видалення інтеграції видаляє базу разом з даними («Uninstalling an integration automatically removes all associated products and their data»). Що станеться при видаленні лише проєкту, документація не описує, і офіційного переносу у власний акаунт Upstash немає. Після переходу на файл (кроки 1–4) ці питання знімаються: Upstash просто видаляється.

## Документація

- `docs/privatbank-api-reference.md` — API ПриватБанку
- `docs/PRD-privatbank-telegram-bot.md` — продуктові вимоги
- `docs/ADR-privatbank-telegram-bot.md` — архітектурні рішення (ADR-008 — переїзд на Go і Railway, ADR-009 — стан у файлі замість Upstash)
