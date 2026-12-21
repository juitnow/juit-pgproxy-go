# juit-pgproxy-go
PostgreSQL Proxy over HTTP and WebSockets (Native Component)

`pgproxy-server` lets clients run PostgreSQL queries over plain HTTP:

* **`POST`** runs a single query on a connection from the pool.
* **WebSockets** hold one connection for as long as the socket is open, for
  transactions and anything else that needs the same session.

It's a single static binary with no runtime dependencies, and it speaks the
same protocol as the Node.js `@juit/pgproxy-server`, so the existing
`@juit/pgproxy-client-*` packages work with it unchanged.

* [Usage](#usage)
* [Configuration file](#configuration-file)
  * [Proxy settings](#proxy-settings)
  * [`[pool]`: the connection pool](#pool-the-connection-pool)
  * [`[postgres]`: the database connection](#postgres-the-database-connection)
* [Environment variables](#environment-variables)
  * [`PGURL`: the database as a URL](#pgurl-the-database-as-a-url)
* [Health check](#health-check)
* [Logs](#logs)
* [Stopping and reloading](#stopping-and-reloading)
* [Running with systemd](#running-with-systemd)

## Usage

```
pgproxy-server [-debug] [-version] [-show-config] [config.toml]
```

| Option          | Meaning                           |
| --------------- | --------------------------------- |
| `-debug`        | Also log `[DEBUG]` lines          |
| `-version`      | Print the version and exit        |
| `-show-config`  | Print the configuration and exit  |
| `config.toml`   | The configuration file (optional) |

Without a configuration file every setting has its default, and the database
comes from [`PGURL`](#pgurl-the-database-as-a-url) and the other
[environment variables](#environment-variables):

```sh
export PGPROXYSECRET='a long random string'
export PGURL='psql://myapp:the%20password@db.example.com/myapp'
pgproxy-server
```

Exit codes:

* `0`: stopped normally (`SIGINT` or `SIGTERM`), or after `-version` or
  `-show-config`.
* `1`: the configuration is invalid, or the database can't be reached at
  startup.
* `2`: wrong command line: an unknown option, or more than one file.

`-show-config` prints the configuration the proxy would run with, as TOML,
once the file, `PGURL` and the environment variables are all applied. It
doesn't connect to the database. The `[postgres]` section shows the
connection as it was resolved: `host`, `port`, `dbname`, `user`, `password`,
`connect_timeout` and every run-time parameter. **The secret and the password
are never printed:** they show as `"***"` when set, and `""` when not.

```sh
pgproxy-server -show-config /etc/pgproxy-dev.toml
```

At startup the proxy opens one connection to the database and runs
`SELECT now()`. If that fails, it logs the error and exits with code `1`, so a
wrong host, password or option shows up immediately.

## Configuration file

The configuration file is [TOML](https://toml.io/). A minimal one:

```toml
health_check = "/health/1b2c3d4e"

[pool]
min_conns = 10
max_conns = 20

[postgres]
host   = "db.example.com"
dbname = "myapp"
user   = "myapp"
```

With the secret and the database password kept out of the file:

```sh
export PGPROXYSECRET='a long random string'
export PGPASSWORD='the database password'
pgproxy-server /etc/pgproxy/myapp.toml
```

Rules that apply to the whole file:

* **Durations are numbers of seconds.** Fractions are allowed: `ping_interval
  = 0.5` is half a second.
* **Unknown keys are errors** in the top level and in `[pool]`, so a typo
  stops the proxy from starting instead of being ignored. In `[postgres]`,
  unknown keys mean something else: see
  [below](#postgres-the-database-connection).
* **Secrets can stay in environment variables.** The proxy secret and the
  database password can be left out of the file and set as
  [environment variables](#environment-variables) instead. A value in the
  file always takes precedence over the environment, `PGURL` included.

### Proxy settings

These keys go at the top of the file, before any `[section]`.

* `address` _(default: all interfaces)_:
  * Address to listen on, for example `"127.0.0.1"`.
* `port` _(default: `54321`)_:
  * Port to listen on.
* `secret` _(default: the `PGPROXYSECRET` environment variable)_:
  * Secret that clients sign their authentication tokens with, at least 8
    characters. Required, in the file or in the environment.
* `health_check` _(default: none, disabled)_:
  * Path of the unauthenticated [health check](#health-check). A leading `/`
    is added if missing.
* `ping_interval` _(default: `5`)_:
  * How often WebSocket clients are pinged. A client that misses about three
    pings in a row is disconnected.
* `slow_query` _(default: `30`)_:
  * Requests that take longer than this are logged as a warning, with their
    query.

The HTTP keep-alive timeout is fixed at 65 seconds, just above the 60-second
default idle timeout of an AWS Application Load Balancer.

### `[pool]`: the connection pool

* `max_conns` _(default: the greater of 4 and the number of CPUs)_:
  * Maximum number of connections to the database. Set it explicitly in
    production, since the default depends on the machine.
* `min_conns` _(default: `0`)_:
  * Connections kept open even when they're idle.
* `min_idle_conns` _(default: `0`)_:
  * Idle connections kept ready on top of the ones in use, to absorb bursts.
* `max_conn_idle_time` _(default: `1800`)_:
  * Idle connections above `min_conns` are closed after this long.
* `max_conn_lifetime` _(default: `3600`)_:
  * Every connection is closed and replaced after this long.
* `max_conn_lifetime_jitter` _(default: `0`)_:
  * Up to this much random extra lifetime, so connections aren't all replaced
    at once.
* `health_check_period` _(default: `60`)_:
  * How often the pool closes expired connections and opens new ones to get
    back to `min_conns` and `min_idle_conns`.
* `ping_timeout` _(default: `0`, no limit)_:
  * A connection that has been idle for more than a second is pinged before
    it's handed out. This is how long the ping may take before the connection
    is discarded.
* `acquire_timeout` _(default: `30`)_:
  * How long a request waits for a free connection before failing with a
    `500`.
* `borrow_timeout` _(default: `120`)_:
  * Longest time a request or a WebSocket can hold a connection. After this
    the connection is closed, and later queries on that WebSocket fail.

A connection is never handed back to the pool in the middle of a
transaction. If a WebSocket closes while its transaction is still open, the
connection is closed rather than reused.

### `[postgres]`: the database connection

Keys in this section are standard
[libpq connection keywords](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-PARAMKEYWORDS).
Each one can also come from the environment variable shown, when it isn't in
the file.

* `host` _(env: `PGHOST`)_:
  * Database server host name, or a Unix socket directory.
* `port` _(env: `PGPORT`, default: `5432`)_:
  * Database server port.
* `dbname` _(env: `PGDATABASE`)_:
  * Database name.
* `user` _(env: `PGUSER`)_:
  * User name.
* `password` _(env: `PGPASSWORD`)_:
  * Password. Better kept in the environment than in the file.
* `sslmode` _(env: `PGSSLMODE`, default: `prefer`)_:
  * One of `disable`, `allow`, `prefer`, `require`, `verify-ca` or
    `verify-full`.
* `sslrootcert` _(env: `PGSSLROOTCERT`)_:
  * CA certificates to verify the server with, for `verify-ca` and
    `verify-full`.
* `sslcert`, `sslkey`, `sslpassword` _(env: `PGSSLCERT`, `PGSSLKEY`,
  `PGSSLPASSWORD`)_:
  * Client certificate, its key, and the key's password.
* `sslsni` _(env: `PGSSLSNI`, default: `1`)_:
  * Send the host name to the server during TLS.
* `connect_timeout` _(env: `PGCONNECT_TIMEOUT`)_:
  * Seconds to wait when opening a connection.
* `target_session_attrs` _(env: `PGTARGETSESSIONATTRS`)_:
  * For example `read-write`, to only connect to a primary.
* `passfile` _(env: `PGPASSFILE`, default: `~/.pgpass`)_:
  * Password file.
* `service`, `servicefile` _(env: `PGSERVICE`, `PGSERVICEFILE`)_:
  * Take settings from a connection service file.
* `channel_binding`, `require_auth` _(env: `PGCHANNELBINDING`,
  `PGREQUIREAUTH`)_:
  * Restrict how the server may authenticate the proxy.
* `min_protocol_version`, `max_protocol_version` _(env:
  `PGMINPROTOCOLVERSION`, `PGMAXPROTOCOLVERSION`)_:
  * PostgreSQL protocol versions to allow.
* `application_name` _(env: `PGAPPNAME`, default: `pgproxy`)_:
  * Name shown in `pg_stat_activity`.

**Any other key is a server setting**, applied to every connection when it's
opened, the same as `SET` would. For example:

```toml
[postgres]
host              = "db.example.com"
dbname            = "myapp"
application_name  = "pgproxy-myapp"
search_path       = "myapp,public"
statement_timeout = "60s"
```

Because of this, a misspelled keyword is sent to the server, which rejects it
(`unrecognized configuration parameter`), and the proxy exits at startup.

Not supported: `hostaddr`, `keepalives`, `keepalives_idle`,
`keepalives_interval`, `keepalives_count`, `sslcrl`, `sslcompression`,
`gsslib` and `krbsrvname`. Kerberos/GSSAPI authentication isn't available.

The client encoding is always `UTF8`.

## Environment variables

* `PGPROXYSECRET`:
  * The token secret, when `secret` isn't in the configuration file.
* `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`:
  * The database connection, for any of `host`, `port`, `dbname`, `user` and
    `password` that aren't in `[postgres]`.
* Other libpq variables (`PGSSLMODE`, `PGAPPNAME`, ...):
  * Also honoured, as listed under
    [`[postgres]`](#postgres-the-database-connection).
* `PGURL`:
  * The database as a single `psql:` URL, see
    [below](#pgurl-the-database-as-a-url).

Settings are taken in this order, first match wins:

1. the configuration file;
2. `PGURL`;
3. the individual variables (`PGHOST`, `PGUSER`, `PGPASSWORD`, ...);
4. the defaults.

There's no `.env` file support; with systemd, use `EnvironmentFile=`.

### `PGURL`: the database as a URL

`PGURL` is the same variable the `@juit/pgproxy-client-*` packages read, so
one URL can configure both an application and its proxy:

```
psql://user:password@host:port/database?key=value&...
```

* Only the `psql:` protocol is accepted. Anything else, such as an `https:`
  URL pointing at a proxy, stops the proxy at startup.
* Every part is optional. A missing part is taken from the individual
  variables or the defaults, so `PGURL=psql:///myapp` only sets the database
  name.
* A relative URL is read as if it started with `psql:///`: `PGURL=myapp` is
  the same as `PGURL=psql:///myapp`.
* User name and password are percent-encoded: a space is `%20`, `@` is `%40`.
* Query parameters can be any [`[pool]`](#pool-the-connection-pool) or
  [`[postgres]`](#postgres-the-database-connection) key. Pool durations are in
  seconds, as in the file.

For example:

```sh
PGURL='psql://app@db.example.com/myapp?max_conns=20&sslmode=require'
```

connects as `app` to database `myapp` on `db.example.com`, with at most 20
connections and TLS required, and takes the password from `PGPASSWORD`.

## Health check

When `health_check` is set, a `GET` request to exactly that path (with no
query string) takes a connection from the pool, runs `SELECT now()` on it, and
answers with the pool's state and the time that took. It needs no
authentication, so pick a path that's hard to guess.

`200` when the database answers:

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

| Field                          | Meaning                            |
| ------------------------------ | ---------------------------------- |
| `available`                    | Idle connections in the pool       |
| `borrowed`                     | Connections in use                 |
| `connecting`                   | Connections being opened           |
| `total`                        | All connections                    |
| `latency`                      | Milliseconds to connect and query  |
| `rss`, `heapTotal`, `heapUsed` | Process memory, in bytes           |
| `external`, `arrayBuffers`     | Always `0` (Node.js compatibility) |

The pool figures are taken before the health check's own query.

`503` when the database can't be reached, with `{ "error": "<message>" }`.
Point the load balancer's health check here, so an instance that can't reach
the database is taken out of rotation. Any other `GET` request gets a `404`.

## Logs

Logs go to standard output, one line each, prefixed with `[DEBUG]`, `[INFO]`,
`[WARN]` or `[ERROR]`. There are no timestamps: systemd's journal adds them.
`[DEBUG]` lines only appear with `-debug`.

Lines worth knowing about:

* `[WARN]  Long running query detected (<ms> ms): <query>`
  * A request took longer than `slow_query`.
* `[WARN]  WebSocket did not respond to ping`
  * A WebSocket client stopped answering and was disconnected.
* `[ERROR] Attempted to reuse an existing token`
  * The same authentication token was used twice.
* `[ERROR] Error acquiring connection: ...`
  * No connection was available within `acquire_timeout`, or the database
    couldn't be reached.

## Stopping and reloading

* `SIGINT` or `SIGTERM` stops the proxy gracefully: it stops accepting
  connections, waits up to 25 seconds for requests in progress, closes open
  WebSockets (close code `1001`, "going away"), closes the pool, and exits with
  code `0`.
* There's no reload. To apply a configuration change, restart the process.

## Running with systemd

One process per database, each with its own configuration file and port:

```ini
# /etc/systemd/system/pgproxy-myapp.service
[Unit]
Description=PGProxy Server (myapp)
After=network.target

[Service]
EnvironmentFile=/etc/default/pgproxy-myapp
ExecStart=/usr/local/bin/pgproxy-server /etc/pgproxy/myapp.toml
Restart=always
RestartSec=30
User=pgproxy
Group=pgproxy

[Install]
WantedBy=multi-user.target
```

```sh
# /etc/default/pgproxy-myapp, readable only by root
PGPROXYSECRET=a long random string
PGPASSWORD=the database password
```
