---
title: Development
description: "Make targets, tests and CI"
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

| Target | What it does |
| --- | --- |
| `make run` | `go run main.go` |
| `make test` | The full test suite: `-tags testtools -race`, coverage, result gate |
| `make test-postgres-integrity` | PostgreSQL-only integrity tests (needs `DATABASE_URL` and `XENOBOT_TEST_DATABASE=true`) |
| `make lint` · `make check-duplicates` | golangci-lint v2; duplicate-code check |
| `make check-translations` | Report locale keys missing from any language |
| `make generate-docs` · `make check-docs` | Regenerate the docs pages, or fail on drift |
| `make docs-dev` | Run the Blume docs dev server (needs Bun) |
| `make psql-migrate` · `make psql-status` · `make psql-reset` | Apply migrations with `psql`, show their status, or **drop the whole schema** |
| `make validate-db` · `make backup-db` | Look for orphaned rows; `pg_dump` backup of `DATABASE_URL` |
| `make build` | GoReleaser snapshot build (needs GoReleaser v2 and Docker) |
| `make bump-version TAG=vX.Y.Z` | The only supported way to change version strings |
| `make tidy` · `make vendor` | `go mod tidy` and `go mod vendor` |

```bash
make test                                                               # always use the Makefile target
go test -tags testtools -race -count=1 -run '^TestName$' ./xenobot/db/warns   # a single test
CGO_ENABLED=0 go build ./...                                            # quick compile check
```

- Tests need `CGO_ENABLED=1` (SQLite). Production builds use `CGO_ENABLED=0`. Without `-tags testtools`, test files are silently left out.
- What only real Telegram can show is on the [live checks](/contributing/live-checks/) page: 25 steps to walk through by hand.
- Tests run on SQLite and miniredis by default. Set `DATABASE_URL` and `XENOBOT_TEST_DATABASE=true` to use real PostgreSQL.
- Before adding a module, a migration or a command, read [AGENTS.md](https://github.com/uasneppy/Xenobot-72/blob/main/AGENTS.md). It covers migration naming and checksums, cache invalidation, handler groups, the locale rule (every new key goes into all 8 files) and Conventional Commits.
- [`.github/workflows/ci.yml`](https://github.com/uasneppy/Xenobot-72/blob/main/.github/workflows/ci.yml) runs gosec and govulncheck, lint, build, tests with a 78 percent coverage floor, docs and translation drift checks, and a Docker build. On pushes to `main` it also publishes a `dev` image.
