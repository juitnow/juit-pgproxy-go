# CLAUDE.md: working state for juit-pgproxy-go

Claude's own notes for continuing this work in this or a new session. Keep
it current: update it at the end of every task that changes the state below.

## What this is

A Go rewrite of `@juit/pgproxy-server`, the HTTP/WebSocket proxy in front of
PostgreSQL. The original TypeScript monorepo is
`/Users/pier/Developer/juitnow/juit-pgproxy` (v1.5.14, commit `123033d`):
- server: `workspaces/server/src` (`server.ts`, `token.ts`)
- pool: `workspaces/pool/src` (`pool.ts`, `connection.ts`)
- CLI: `workspaces/cli/src/cli.mts`
- clients: `workspaces/client*`

Stack: Go 1.27 (`go 1.27` in `go.mod`), `github.com/jackc/pgx/v5` v5.13.0 (`pgconn` + `pgxpool`),
`github.com/coder/websocket`, `github.com/pelletier/go-toml/v2`. Built with
`CGO_ENABLED=0`.

## Files and who they're for

| File | Audience | Rule |
|---|---|---|
| `DESIGN.md` | Pier and Claude | Living design document: agreed decisions and the reasons for them. Record each new decision here when it's made |
| `README.md` | People running the proxy | Describe only behaviour as the user sees it. Pier reads it as a pretend user to spot things to change. Update it in the same change as the behaviour |
| `SKILL.md` | AI agents using the proxy | Task-oriented: how to run it, configure it, and talk to it. Update it whenever README.md or the wire protocol changes. Check it against README.md for contradictions |
| `CLAUDE.md` | Claude | This file |

**README.md style** (Pier's request): it must read well as plain text.
Lines ≤ 80 columns. Use few tables: only narrow ones, with every column
padded so the `|` line up, separator rows included (`| --- |` the full column
width). Anything wider becomes a list:

```
* `address` _(default: all interfaces)_:
  * Address to listen on, for example `"127.0.0.1"`.
```

**Sync rule:** any change to CLI, configuration, environment variables,
protocol, health check, logs or signals touches DESIGN.md (decision),
README.md (user view) and SKILL.md (agent view) together.

## Pier's working rules (from `~/.claude/CLAUDE.md`, always apply)

- **Write no code** until Pier explicitly says to ("fix it", "do it", "go
  ahead"). Docs in this repo were explicitly requested.
- "Check", "look at", "WDYT?" mean: investigate and give an opinion, no edits.
- Pier edits files in parallel: **re-read a file before saying anything about
  it.** Never trust memory or summaries.
- **Less code is always better.** No speculative options, helpers or exports.
  Propose the smallest version first.

## State (2026-12-21)

- Design for phase 1 (drop-in for clients) is agreed: see DESIGN.md §2.
- README.md and SKILL.md describe phase 1 as if it's built (docs first).
- Go 1.27.5 is installed (`/opt/homebrew/bin/go`). `native/` has `go.mod`
  (`go 1.27`, pgx v5.13.0, go-toml v2.4.3), `main.go` (flags: `-show-config`
  and the optional file; nothing else yet, no server) and `config.go`
  (`loadConfig`: defaults, then `PGURL`, then the file, then `PGPROXYSECRET`;
  `pgxpool()` builds the `pgxpool.Config`; `show()` prints TOML with the
  secret and password as `***`). `config_test.go` covers the file, the
  environment, `PGURL`, precedence, errors and redaction (each case runs
  `show()` and checks lines). Run the tests with `npx plug test_native`
  (PlugJS task in `build.ts`, runs `go test -count=1 ./...` in `native/`,
  never cached; a failing test fails the task; `default` runs it before the
  build), or directly with `go -C native test ./...`.
- To check that a test really catches a bug without touching the sources, use
  `go test -overlay` with a mutated copy of the file in the scratchpad.
- Type-checking `build.ts` (TypeScript isn't installed) is on hold until the
  TypeScript sources exist: Pier's call.
- Build: `npm run build` (PlugJS, `build.ts` at the root, written by Pier and
  fixed by Claude) cross-compiles darwin/linux × arm64/x64 into
  `dist/native/<os>-<arch>/pgproxy-server` (static, `-trimpath`, `-s -w`).
  PlugJS's `exec()` returns a Promise: always `await` it. Its `env` option is
  merged over `process.env`. The earlier `native/build.sh` was deleted.
- Git: we work on branch `initial` (pushed to `origin/initial`). Pier
  committed README.md, SKILL.md and CLAUDE.md in `f144cb9`; the Go skeleton
  and PlugJS build are in `25c8a20`.
  **DESIGN.md is git-ignored on purpose** (it's in `.gitignore`), so it stays
  local. Pier commits; don't commit unless asked.

## Decisions agreed with Pier (details in DESIGN.md)

- Language: Go + pgconn/pgxpool. Rust and libpq were rejected.
- Layout: Go module in `native/` (`go.mod` there, module
  `github.com/juitnow/juit-pgproxy-go/native`, flat `package main`). Builds go
  to `dist/native/<os>-<arch>/pgproxy-server` using Node's names (`x64`, not
  `amd64`). The root holds the Node side (`package.json`, `tsconfig.json`,
  PlugJS `build.ts`). The TypeScript wrapper's layout is still undecided.
- One process per database/user, under systemd, behind an AWS ALB. This stays.
- Phase 1 keeps the wire protocol (POST, WebSocket, token, health check). The
  CLI and config are new.
- Config: one TOML file with sections `[pool]` (pgxpool's own keys plus
  `acquire_timeout` and `borrow_timeout`) and `[postgres]` (libpq keywords;
  unknown keys become run-time parameters). Every duration is **in seconds**.
  The file wins over the environment.
- Environment: `PGPROXYSECRET`, `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`,
  `PGPASSWORD`. Other `PG*` variables are read by pgconn; we don't block them.
- `PGURL` (`psql:` only) is supported **from phase 1, in every mode**. Pier:
  "we use this everywhere". The config file is optional. Precedence: file >
  `PGURL` > individual `PG*` variables > defaults. Relative values resolve
  against `psql:///`. Query parameters become `[pool]` or `[postgres]` keys.
- Docs describe what we want to build, as if it exists: no "planned" labels
  for phase 1 features.
- Keep-alive fixed at 65 s (above the ALB's 60 s default). Not configurable.
- No SIGHUP reload. SIGTERM: graceful stop within 25 s; WebSockets closed with 1001.
- Errors: pgconn's `PgError.Error()`, plus `DETAIL:  `, `HINT:  ` and
  `CONTEXT:  ` lines when present. No `SQL Fatal Error:` prefix, no `LINE n:`.
- NUL bytes in a query or parameter → 400. Object or array parameters → 400.
- Release: pgxpool destroys any connection that isn't idle (`TxStatus` ≠ `I`).
  This fixes the TS bug where read-only transactions leaked back into the pool.
- The health check returns 503 on failure. The TS server crashes instead.
- Multi-statement queries stay supported (last result wins). Migrations in
  `workspaces/utils/src/migrate.ts` depend on it.
- Tokens: accept both base64 alphabets.

## Open questions (also in DESIGN.md §4)

1. Does anything read the health check's memory fields (`rss`, `heapTotal`, …)?
2. Token header name (§3.1) and WebSocket v2 negotiation (§3.4).

## Next steps

Waiting on Pier. Likely next: review README.md as a user, then start the Go
implementation (only when told to). Phase 2 items are in DESIGN.md §3.

## Useful facts and gotchas

- pgx source for reading: download from
  `https://proxy.golang.org/github.com/jackc/pgx/v5/@v/v5.13.0.zip`. The
  scratchpad copy isn't durable.
- pgxpool defaults: `MaxConns` is the greater of 4 and NumCPU; `MaxConnIdleTime`
  30 min; `MaxConnLifetime` 1 h; `HealthCheckPeriod` 1 min. `ShouldPing` pings
  connections idle for more than 1 s.
- pgconn's environment variable list is in `pgconn/config.go` (`PGHOST` …
  `PGREQUIREAUTH`). `sslsni` defaults to `1`, `sslmode` to `prefer`.
- go-toml v2: `DisallowUnknownFields()`; TOML integers decode into `float64`.
- To probe libpq behaviour, run a small script with `@juit/libpq` from the
  juit-pgproxy repo (`require.resolve('@juit/libpq', { paths: [cwd +
  '/workspaces/pool'] })`) against the local Postgres (`dbname=postgres`).
  macOS ships bash 3.2: write scripts to files instead of inline heredocs with
  `$(...)`.
