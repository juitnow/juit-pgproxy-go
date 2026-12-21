---
name: pgproxy-server
description: Run, configure or talk to pgproxy-server, the Go HTTP/WebSocket proxy that runs PostgreSQL queries for clients that can't hold database connections (for example AWS Lambda). Use when deploying or configuring the proxy (TOML file, environment variables, systemd, health checks), when writing or debugging code that sends queries through it (POST, WebSocket, authentication tokens), or when reading its responses, errors and logs.
---

# pgproxy-server

`pgproxy-server` puts PostgreSQL behind HTTP. One process serves one
database and user:

- **`POST`**: one query, on any free connection from the pool.
- **WebSocket**: one dedicated connection for as long as the socket is open.
  Use it for transactions and anything else that needs the same session.

> If something here disagrees with `README.md`, the README is right.

## Choose your task

| You need to… | Read |
|---|---|
| Start the proxy or write its configuration | [Run it](#run-it) |
| Query through it from TypeScript | [Use the TypeScript clients](#use-the-typescript-clients) |
| Query through it from anything else | [Wire protocol](#wire-protocol) |
| Understand an error or a status code | [Responses and errors](#responses-and-errors) |
| Monitor it | [Health check and logs](#health-check-and-logs) |

## Run it

```sh
PGPROXYSECRET='at least 8 characters' PGPASSWORD='db password' \
  pgproxy-server [-debug] [-version] [-show-config] [/path/to/config.toml]
```

To check a configuration without starting anything, add `-show-config`: it
prints the effective settings as TOML (file, `PGURL` and environment merged)
and exits with code `0`, or prints `[ERROR] <reason>` and exits with code `1`.
The secret and the password always print as `"***"`.

The file is optional. Without one, the database comes from `PGURL` and the
`PG*` variables, and everything else keeps its default:

```sh
PGPROXYSECRET='at least 8 characters' \
PGURL='psql://app:pw%40ss@db.example.com/myapp?max_conns=20' \
  pgproxy-server
```

At startup it connects once and runs `SELECT now()`; if that fails it exits
with code `1`. Exit code `2` means a bad command line. `SIGTERM` stops it
gracefully. There's no reload: restart to apply changes.

### Configuration (TOML)

```toml
address      = ""              # default: all interfaces
port         = 54321           # default
health_check = "/health/<random>"   # optional; unauthenticated GET path
ping_interval = 5              # WebSocket ping, seconds
slow_query    = 30             # log requests slower than this, seconds
# secret = "..."               # prefer PGPROXYSECRET

[pool]
max_conns       = 20           # ALWAYS set; default depends on CPU count
min_conns       = 10
acquire_timeout = 30           # wait for a free connection, then 500
borrow_timeout  = 120          # max time one request/WebSocket holds a connection
# min_idle_conns, max_conn_idle_time (1800), max_conn_lifetime (3600),
# max_conn_lifetime_jitter, health_check_period (60), ping_timeout

[postgres]                     # libpq keywords
host   = "db.example.com"
dbname = "myapp"
user   = "myapp"
# password: prefer PGPASSWORD
# sslmode, sslrootcert, connect_timeout, application_name, ...
# any other key is a server setting, e.g. statement_timeout = "60s"
```

Rules an agent gets wrong easily:

- **All durations are numbers of seconds**, fractions allowed. Not `"30s"`
  and not milliseconds. The one exception is a value inside `[postgres]` that
  goes to the PostgreSQL server: those use PostgreSQL's own syntax
  (`statement_timeout = "60s"`).
- **Unknown keys are fatal** at the top level and in `[pool]`.
- **In `[postgres]`, unknown keys are sent to the server as settings.** A typo
  there makes startup fail with `unrecognized configuration parameter`.
- **Precedence, first match wins:** the file, then `PGURL`, then the
  individual `PG*` variables, then defaults. To use `PGPASSWORD` or
  `PGPROXYSECRET`, leave `password` and `secret` out of the file (and the
  password out of `PGURL`).
- Not supported: `hostaddr`, `keepalives*`, `sslcrl`, `sslcompression`,
  `gsslib`, `krbsrvname` (no Kerberos/GSSAPI).
- The keep-alive timeout is fixed at 65 s, for an AWS ALB with its default
  60 s idle timeout. There's no key for it.

### Environment variables

| Variable | Meaning |
|---|---|
| `PGPROXYSECRET` | Token secret, if `secret` isn't in the file |
| `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD` | Connection settings missing from `[postgres]` |
| Other libpq variables (`PGSSLMODE`, `PGAPPNAME`, …) | Also read |
| `PGURL` | The database as `psql://user:password@host:port/database?key=value` (see below) |

`PGURL` rules:

- **Only `psql:` is accepted**; an `https:` proxy URL stops startup. The
  TypeScript clients read the same variable, so one URL can serve both.
- Every part is optional; missing parts come from the `PG*` variables.
  A relative value is resolved against `psql:///` (`PGURL=myapp` is database
  `myapp`).
- Percent-encode the user name and password (`@` → `%40`).
- Query parameters are any `[pool]` or `[postgres]` key, pool durations in
  seconds. The old Node.js names (`minimumPoolSize`, `borrowTimeout`, …) don't
  work: they're sent to PostgreSQL as settings and startup fails.

## Use the TypeScript clients

The `@juit/pgproxy-client-*` packages already implement the protocol. Prefer
them to writing your own.

```ts
import { PGClient } from '@juit/pgproxy-client'
import '@juit/pgproxy-client-node' // registers http: and https:

// The secret goes in the URL's user info: https://secret@host/ or https://user:secret@host/
const client = new PGClient('https://my-secret@pgproxy.example.com/')
// or: new PGClient() with PGURL=https://my-secret@pgproxy.example.com/

await client.query('SELECT 1')         // POST, any pooled connection

await client.connect(async (conn) => {  // WebSocket, one connection
  await conn.begin()
  // ... conn.query(...)
  await conn.commit()                   // or conn.rollback()
})
```

- `@juit/pgproxy-client-node`: Node.js.
- `@juit/pgproxy-client-whatwg`: `fetch` and `WebSocket` (browsers, workers).
- `psql:` URLs connect to PostgreSQL directly, without the proxy.

Transactions need `connect()`. Two `client.query()` calls can run on
different connections.

## Wire protocol

### Authentication token

Every `POST` and every WebSocket upgrade needs a **fresh token** in the `auth`
query parameter. A token is 48 bytes:

| Bytes | Content |
|---|---|
| 0–7 | Current time in milliseconds since the epoch, signed 64-bit little-endian |
| 8–15 | Random bytes |
| 16–47 | HMAC-SHA-256 of bytes 0–15, keyed with the UTF-8 secret |

Encode it as base64, either alphabet (standard or URL-safe), without padding:
always 64 characters.

```js
import { createHmac, randomBytes } from 'node:crypto'

function token(secret) {
  const buf = randomBytes(48)
  buf.writeBigInt64LE(BigInt(Date.now()), 0)
  createHmac('sha256', Buffer.from(secret, 'utf8'))
    .update(buf.subarray(0, 16)).digest().copy(buf, 16)
  return buf.toString('base64url')
}
```

- **One token per request.** A token is accepted once; reusing it gets a
  `403`.
- **Clocks must agree within 10 seconds**, or the token gets a `403`.
- Missing token, or `auth` given twice: `401`. Bad, stale or reused token:
  `403`. Both have an empty body.
- Percent-encode the token in the URL, or use the URL-safe alphabet: in a
  query string a literal `+` decodes to a space.

### POST: one query

```http
POST /?auth=<token> HTTP/1.1
Content-Type: application/json

{"id": "req-1", "query": "SELECT $1::int + 1 AS n", "params": [41]}
```

- `Content-Type` must be **exactly** `application/json`, with no `charset`.
  Otherwise you get `415`.
- The path doesn't matter. Any method other than `POST` gets a `405`, after
  the token has been used up. `GET` is reserved for the health check.
- `id` is optional; it's echoed back. If missing, the server generates one.
- `query` is required, and must be a string.
- `params` is optional: an array of strings, numbers, booleans or `null`.
  Numbers and booleans are sent as their text (`41` → `"41"`). Objects and
  arrays are rejected; send them as JSON strings and cast (`$1::jsonb`).
- **With no `params`, `query` may contain several statements** separated by
  `;`. Only the last statement's result is returned. With `params`, only one
  statement is allowed.
- A query or parameter containing a NUL character (`\u0000`) is rejected.

### WebSocket: one connection

Connect to `ws://host:port/?auth=<token>` (`wss://` behind TLS). Then:

- Send one JSON request per text message, in the same shape as the POST body.
  Always set a unique `id`.
- Each request gets exactly one response message, with the same JSON as a POST
  response. **Match responses to requests by `id`**, not by order.
- You can send many requests without waiting. Valid ones run **one at a time,
  in the order sent**, on the same connection, and their responses come back
  in that order. A request that fails validation (bad JSON, missing query) is
  answered immediately, so it may arrive ahead of earlier responses.
- Answer pings with pongs; every WebSocket library does this automatically.
  After about three missed pings the server drops the socket (close code
  `1006`).
- Closing the socket returns the connection to the pool. If a transaction was
  still open, the connection is closed, so the transaction rolls back.
- After `borrow_timeout` seconds (default 120) the server closes the
  database connection but **keeps the socket open**. Every later request then
  fails with a `400`. Open a new WebSocket for long jobs, or raise the
  timeout.
- If no database connection is available, the socket is closed with code
  `1011`.

## Responses and errors

Every response is `application/json`, and its HTTP status equals `statusCode`
in the body.

**`200`:**

```json
{
  "id": "req-1", "statusCode": 200,
  "command": "SELECT", "rowCount": 1,
  "fields": [["n", 23]],
  "rows": [["42"]]
}
```

- `command`: the first word of the command tag (`SELECT`, `INSERT`,
  `UPDATE`…).
- `rowCount`: rows returned or affected.
- `fields`: `[name, type OID]` for each column. For example 23 = `int4`,
  25 = `text`, 1043 = `varchar`, 16 = `bool`, 3802 = `jsonb`.
- `rows`: arrays of **strings in PostgreSQL's text format**, or `null` for
  SQL NULL. Convert them using the type OID: `"t"`/`"f"` for booleans, JSON
  text for `json`/`jsonb`, `{a,b}` for arrays.

**`400`:** the request was invalid, or PostgreSQL returned an error.

```json
{ "id": "req-1", "statusCode": 400,
  "error": "ERROR: duplicate key value violates unique constraint \"users_pkey\" (SQLSTATE 23505)\nDETAIL:  Key (id)=(1) already exists." }
```

The first line is `<severity>: <message> (SQLSTATE <code>)`. `DETAIL:`,
`HINT:` and `CONTEXT:` lines follow when PostgreSQL sends them. Validation
errors are plain text: `Error parsing JSON`, `Invalid payload (or query
missing)`, `Query is not a string`, `Parameters are not an array`.

**`500`** (POST only): no connection was free within `acquire_timeout`, or
the database couldn't be reached. Retrying later may succeed.

| Status | Meaning | Body |
|---|---|---|
| 200 | Query ran | Result |
| 400 | Bad request or SQL error | `error` |
| 401 | No token, or `auth` given twice | empty |
| 403 | Invalid, expired or reused token | empty |
| 404 | Unknown `GET` path | empty |
| 405 | Method other than `POST` | empty |
| 415 | `Content-Type` isn't exactly `application/json` | empty |
| 500 | No database connection | `error` |
| 503 | Health check failed | `error` |

## Health check and logs

If `health_check` is set, `GET <path>` (exact path, no query string, no
token) runs `SELECT now()` and returns `200` with the pool state:

```json
{
  "available": 9,
  "borrowed": 1,
  "connecting": 0,
  "total": 10,
  "latency": 1.23,
  "rss": 23453696,
  "heapTotal": 7766016,
  "heapUsed": 3150624,
  "external": 0,
  "arrayBuffers": 0
}
```

It returns `503` with `{ "error": "..." }` if the database can't be reached.
`latency` is in milliseconds; memory figures are in bytes.

Logs go to stdout, prefixed `[DEBUG]` (only with `-debug`), `[INFO]`, `[WARN]`
or `[ERROR]`, without timestamps. Useful patterns:

- `Long running query detected (<ms> ms): <query>`: slower than `slow_query`.
- `Attempted to reuse an existing token`: a client is reusing tokens.
- `Error acquiring connection`: the pool is exhausted, or the database is
  unreachable.
- `WebSocket did not respond to ping`: a client went away without closing.
