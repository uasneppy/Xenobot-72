---
title: Розробка
description: "Цілі make, тести й CI"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

| Ціль | Що робить |
| --- | --- |
| `make run` | `go run main.go` |
| `make test` | Повний набір тестів: `-tags testtools -race`, покриття, перевірка результатів |
| `make test-postgres-integrity` | Тести цілісності лише для PostgreSQL (потрібні `DATABASE_URL` і `XENOBOT_TEST_DATABASE=true`) |
| `make lint` · `make check-duplicates` | golangci-lint v2; перевірка дублювання коду |
| `make check-translations` | Показати ключі локалей, яких бракує в будь-якій мові |
| `make generate-docs` · `make check-docs` | Згенерувати сторінки документації заново або впасти при розходженні |
| `make docs-dev` | Запустити dev-сервер документації Blume (потрібен Bun) |
| `make psql-migrate` · `make psql-status` · `make psql-reset` | Застосувати міграції через `psql`, показати їхній стан або **видалити всю схему** |
| `make validate-db` · `make backup-db` | Шукати осиротілі рядки; резервна копія `pg_dump` для `DATABASE_URL` |
| `make build` | Знімкова збірка GoReleaser (потрібні GoReleaser v2 і Docker) |
| `make bump-version TAG=vX.Y.Z` | Єдиний підтримуваний спосіб змінити рядки версій |
| `make tidy` · `make vendor` | `go mod tidy` і `go mod vendor` |

```bash
make test                                                               # always use the Makefile target
go test -tags testtools -race -count=1 -run '^TestName$' ./xenobot/db/warns   # a single test
CGO_ENABLED=0 go build ./...                                            # quick compile check
```

- Тести потребують `CGO_ENABLED=1` (SQLite). Робочі збірки використовують `CGO_ENABLED=0`. Без `-tags testtools` файли тестів мовчки виключаються.
- Те, що покаже лише справжній Telegram, зібрано на сторінці [Живі перевірки](/uk/live-checks/): 26 кроків, які проходять вручну.
- Типово тести йдуть на SQLite і miniredis. Задайте `DATABASE_URL` і `XENOBOT_TEST_DATABASE=true`, щоб використати справжній PostgreSQL.
- Перш ніж додавати модуль, міграцію чи команду, прочитайте [AGENTS.md](https://github.com/uasneppy/Xenobot-72/blob/main/AGENTS.md). Він описує іменування міграцій і контрольні суми, скидання кешу, групи обробників, правило локалей (кожен новий ключ іде в усі 8 файлів) і Conventional Commits.
- [`.github/workflows/ci.yml`](https://github.com/uasneppy/Xenobot-72/blob/main/.github/workflows/ci.yml) запускає gosec і govulncheck, лінтер, збірку, тести з порогом покриття 78 відсотків, перевірки розходжень документації та перекладів і збірку Docker. При пушах у `main` він також публікує образ `dev`.
