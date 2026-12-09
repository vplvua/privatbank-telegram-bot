# privatbank-telegram-bot

Однокористувацький бот: кожні 5 хвилин опитує PrivatBank API (проміжна виписка ФОП) і надсилає нові транзакції в Telegram. Раз на добу шле heartbeat «💚 Бот працює».

Go-бінарник (лише стандартна бібліотека) у distroless-образі, запускається як **Railway Cron Service**: стартує, робить один прохід і завершується. Стан зберігається в Upstash Redis (ключ `last_processed_txns`, формат сумісний із попередньою TS-версією).

## Локальний запуск

```bash
brew install go            # Go 1.27+
cp .env.example .env       # заповнити значення
make test lint
DRY_RUN=true make run      # прохід без надсилання в Telegram і без запису стану
make docker-build && make docker-run
```

Змінні середовища: `PRIVATBANK_TOKEN`, `PRIVATBANK_ACCOUNT`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, `KV_REST_API_URL`, `KV_REST_API_TOKEN`, а також необов'язкова `DRY_RUN` (`true`/`false`).

Порада: для тестового `DRY_RUN` можна підставити в `KV_REST_API_TOKEN` значення `KV_REST_API_READ_ONLY_TOKEN`. Тоді запис у Redis неможливий навіть теоретично.

Код виходу: `0` — успіх або skip (банк не в робочій фазі), `1` — помилка проходу (зокрема недоставлені повідомлення), `2` — невалідна конфігурація.

## Налаштування Railway

Railway визнав `railway.json` (Config as Code) застарілим: нові сервіси його не підтримують, а з 2027-01-01 він не читається взагалі. Тому налаштування задаються в дашборді сервісу:

| Налаштування | Значення |
|---|---|
| Source | цей GitHub-репозиторій, гілка `feat/go-rewrite` (після мерджу — `main`) |
| Builder | Dockerfile (Railway обирає його сам, якщо в корені є `Dockerfile`) |
| Settings → Cron Schedule | `*/5 * * * *` |
| Restart Policy | Never |
| Networking | публічний домен не потрібен |
| Variables | шість змінних вище + `DRY_RUN` |

Особливості Railway Cron:
- розклад задається в UTC. Для `*/5` це неважливо, бо heartbeat відраховує 24 год від попереднього, а не від годинника;
- поки попередній запуск ще працює, наступний пропускається. Прохід обмежений 2 хвилинами, тож процес завжди завершується;
- час запуску не гарантується з точністю до хвилини.

## План переключення з Vercel

Стан у Redis спільний для обох версій, тому переключення не спричиняє ні cold start, ні дублів.

1. **Паралельний тест.** Створити на Railway сервіс з гілки `feat/go-rewrite` з налаштуваннями вище і `DRY_RUN=true`. Можна підставити read-only токен Upstash. Дочекатися кількох проходів і звірити логи з тим, що надсилає Vercel-версія. У логах має бути `"deduplicated"` з `new: 0` для вже надісланих транзакцій, а коли з'явиться нова транзакція — запис `dry run: telegram message not sent` з тим самим текстом, що прийшов у Telegram.
2. **Перемикання.** Вимкнути cron на Vercel: прибрати `crons` з `vercel.json` у `main` або поставити проєкт на паузу. На Railway виставити `DRY_RUN=false` і повний `KV_REST_API_TOKEN`. Дочекатися реальної транзакції або heartbeat. Порядок саме такий, щоб обидві версії ніколи не писали стан одночасно.
3. **Завершення.** Змерджити `feat/go-rewrite` у `main` і перемкнути Railway на `main`. Перед видаленням проєкту на Vercel виконати пункт про Upstash нижче.

**Відкат:** на Railway виставити `DRY_RUN=true` (або видалити Cron Schedule), на Vercel знову ввімкнути cron. TS-версія читає стан, записаний Go. Нове поле `notifiedSinceHeartbeat` вона просто ігнорує.

## Upstash після видалення Vercel

Поточна база створена через Vercel Marketplace (нативна інтеграція). Що кажуть документи Vercel і Upstash станом на грудень 2026:

- інсталяція інтеграції і сама база належать **команді (акаунту) Vercel**, а не проєкту. Оплата теж іде через Vercel;
- «Uninstalling an integration automatically removes all associated products and their data». Тобто якщо видалити інтеграцію Upstash або Vercel-акаунт, база зникне;
- що відбувається з базою при видаленні **лише проєкту**, документація не описує. Найімовірніше, проєкт просто від'єднається від бази, а сама база лишиться в Storage команди. Але покладатися на це не варто;
- офіційного способу перенести Vercel-managed базу у власний акаунт Upstash не задокументовано. Є лише «Transfer a resource» між командами Vercel.

Тому залежність від Vercel краще прибрати до видалення проєкту. Даних мало, один ключ, тож простіше скопіювати його вручну.

### Варіант А (рекомендований): власний акаунт Upstash

Зміни в коді не потрібні.

1. Зареєструватися на upstash.com і створити Redis-базу (безкоштовного тарифу вистачає з запасом: бот робить приблизно 2 команди за прохід). Скопіювати її REST URL і token.
2. На Railway тимчасово видалити Cron Schedule, щоб під час копіювання ніхто не писав стан.
3. Скопіювати ключ (старі значення — з Vercel → Storage → база → `.env.local`):
   ```bash
   OLD_URL=...; OLD_TOKEN=...; NEW_URL=...; NEW_TOKEN=...
   curl -s -H "Authorization: Bearer $OLD_TOKEN" "$OLD_URL" -d '["GET","last_processed_txns"]' \
     | jq -c '["SET","last_processed_txns",.result]' \
     | curl -s -H "Authorization: Bearer $NEW_TOKEN" "$NEW_URL" -d @-
   # очікувано: {"result":"OK"}
   curl -s -H "Authorization: Bearer $NEW_TOKEN" "$NEW_URL" -d '["GET","last_processed_txns"]'
   ```
4. На Railway замінити `KV_REST_API_URL` і `KV_REST_API_TOKEN` на нові значення й повернути Cron Schedule `*/5 * * * *`.
5. Переконатися в логах, що прохід пройшов з `new: 0`, а не з `cold start`. Після цього можна видаляти базу й інтеграцію на Vercel.

Якщо стан загубиться, бот зробить cold start: збереже поточні ключі й нічого не надішле. Транзакція, що прийде саме в цей проміжок, може не потрапити в сповіщення, а дублів не буде.

### Варіант Б: Railway Redis

Тоді все працюватиме в одному місці. Але Railway Redis говорить протоколом RESP, а не REST. Знадобиться нова реалізація `storage.Store`: або мінімальний RESP-клієнт на stdlib (GET/SET — близько 100 рядків), або залежність на кшталт `go-redis`, а це вже відхід від принципу «тільки stdlib». Ключ переноситься так само: `GET` зі старої бази, `SET` у нову через `redis-cli`, з вимкненим cron. Це варто робити окремим PR.

## Документація

- `docs/privatbank-api-reference.md` — API ПриватБанку
- `docs/PRD-privatbank-telegram-bot.md` — продуктові вимоги
- `docs/ADR-privatbank-telegram-bot.md` — архітектурні рішення (ADR-008 — переїзд на Go і Railway)
