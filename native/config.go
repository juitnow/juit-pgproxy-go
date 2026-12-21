package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pelletier/go-toml/v2"
)

// config is the configuration file laid over PGURL, laid over the defaults.
// Durations are in seconds.
type config struct {
	Address      string         `toml:"address"`
	Port         int            `toml:"port"`
	Secret       string         `toml:"secret"`
	HealthCheck  string         `toml:"health_check"`
	PingInterval float64        `toml:"ping_interval"`
	SlowQuery    float64        `toml:"slow_query"`
	Pool         poolConfig     `toml:"pool"`
	Postgres     map[string]any `toml:"postgres"`
}

type poolConfig struct {
	MaxConns              int32   `toml:"max_conns"`
	MinConns              int32   `toml:"min_conns"`
	MinIdleConns          int32   `toml:"min_idle_conns"`
	MaxConnIdleTime       float64 `toml:"max_conn_idle_time"`
	MaxConnLifetime       float64 `toml:"max_conn_lifetime"`
	MaxConnLifetimeJitter float64 `toml:"max_conn_lifetime_jitter"`
	HealthCheckPeriod     float64 `toml:"health_check_period"`
	PingTimeout           float64 `toml:"ping_timeout"`
	AcquireTimeout        float64 `toml:"acquire_timeout"`
	BorrowTimeout         float64 `toml:"borrow_timeout"`
}

// loadConfig reads PGURL, then the file (if any), then PGPROXYSECRET.
func loadConfig(file string) (*config, error) {
	c := &config{
		Port:         54321,
		PingInterval: 5,
		SlowQuery:    30,
		Pool: poolConfig{ // pgxpool's defaults, plus our two timeouts
			MaxConns:          int32(max(4, runtime.NumCPU())),
			MaxConnIdleTime:   1800,
			MaxConnLifetime:   3600,
			HealthCheckPeriod: 60,
			AcquireTimeout:    30,
			BorrowTimeout:     120,
		},
		Postgres: map[string]any{},
	}

	if err := c.applyURL(os.Getenv("PGURL")); err != nil {
		return nil, fmt.Errorf("PGURL: %w", err)
	}

	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if err := decode(string(data), c); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	}

	if c.Secret == "" {
		c.Secret = os.Getenv("PGPROXYSECRET")
	}
	if len(c.Secret) < 8 {
		return nil, errors.New("the secret must be at least 8 characters long (set PGPROXYSECRET)")
	}
	if c.HealthCheck != "" && !strings.HasPrefix(c.HealthCheck, "/") {
		c.HealthCheck = "/" + c.HealthCheck
	}
	return c, nil
}

// decode decodes a TOML document into c, rejecting unknown keys.
func decode(doc string, c *config) error {
	d := toml.NewDecoder(strings.NewReader(doc))
	d.DisallowUnknownFields()
	err := d.Decode(c)
	if strict := (*toml.StrictMissingError)(nil); errors.As(err, &strict) {
		keys := []string{}
		for _, e := range strict.Errors {
			keys = append(keys, strings.Join(e.Key(), "."))
		}
		return fmt.Errorf("unknown key %s", strings.Join(keys, ", "))
	}
	return err
}

// applyURL sets [postgres] and [pool] keys from a "psql:" URL, resolved
// against "psql:///" like the TypeScript client does.
func (c *config) applyURL(pgurl string) error {
	if pgurl == "" {
		return nil
	}
	u, err := url.Parse(pgurl)
	if err != nil {
		return errors.Unwrap(err) // the url.Error would show the password
	}
	u = (&url.URL{Scheme: "psql", Path: "/"}).ResolveReference(u)
	if u.Scheme != "psql" {
		return fmt.Errorf(`unsupported protocol "%s:", only "psql:" is supported`, u.Scheme)
	}

	set := func(key, value string) {
		if value != "" {
			c.Postgres[key] = value
		}
	}
	password, _ := u.User.Password()
	set("user", u.User.Username())
	set("password", password)
	set("host", u.Hostname())
	set("port", u.Port())
	set("dbname", strings.TrimPrefix(u.Path, "/"))

	pool := "[pool]\n"
	for key, values := range u.Query() {
		if !isPoolKey(key) {
			set(key, values[0])
		} else if _, err := strconv.ParseFloat(values[0], 64); err != nil {
			return fmt.Errorf("%s: %q is not a number", key, values[0])
		} else {
			pool += key + " = " + values[0] + "\n"
		}
	}
	return decode(pool, c)
}

func isPoolKey(key string) bool {
	t := reflect.TypeFor[poolConfig]()
	for i := range t.NumField() {
		if t.Field(i).Tag.Get("toml") == key {
			return true
		}
	}
	return false
}

// pgxpool turns [postgres] into a connection string for pgxpool (which fills
// in anything missing from the PG* environment variables), then applies [pool].
func (c *config) pgxpool() (*pgxpool.Config, error) {
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	conn := ""
	for _, key := range slices.Sorted(maps.Keys(c.Postgres)) {
		switch value := c.Postgres[key].(type) {
		case string, int64, float64, bool:
			conn += fmt.Sprintf("%s='%s' ", key, escape.Replace(fmt.Sprint(value)))
		default:
			return nil, fmt.Errorf("[postgres] %s: must be a string, a number or a boolean", key)
		}
	}

	pc, err := pgxpool.ParseConfig(conn)
	if parseErr := (*pgconn.ParseConfigError)(nil); errors.As(err, &parseErr) {
		parseErr.ConnString = "[postgres]" // pgconn's password redaction is best effort
	}
	if err != nil {
		return nil, err
	}

	p := c.Pool
	pc.MaxConns = p.MaxConns
	pc.MinConns = p.MinConns
	pc.MinIdleConns = p.MinIdleConns
	pc.MaxConnIdleTime = seconds(p.MaxConnIdleTime)
	pc.MaxConnLifetime = seconds(p.MaxConnLifetime)
	pc.MaxConnLifetimeJitter = seconds(p.MaxConnLifetimeJitter)
	pc.HealthCheckPeriod = seconds(p.HealthCheckPeriod)
	pc.PingTimeout = seconds(p.PingTimeout)

	params := pc.ConnConfig.RuntimeParams
	params["client_encoding"] = "UTF8"
	if params["application_name"] == "" {
		params["application_name"] = "pgproxy"
	}
	return pc, nil
}

func seconds(s float64) time.Duration {
	return time.Duration(s * float64(time.Second))
}

// show prints the effective configuration as TOML. The secret and the
// password are never printed.
func (c *config) show(w io.Writer) error {
	pc, err := c.pgxpool()
	if err != nil {
		return err
	}
	cc := pc.ConnConfig
	fmt.Fprintf(w, `address = %q
port = %d
secret = %q
health_check = %q
ping_interval = %v
slow_query = %v

[pool]
max_conns = %d
min_conns = %d
min_idle_conns = %d
max_conn_idle_time = %v
max_conn_lifetime = %v
max_conn_lifetime_jitter = %v
health_check_period = %v
ping_timeout = %v
acquire_timeout = %v
borrow_timeout = %v

[postgres]
host = %q
port = %d
dbname = %q
user = %q
password = %q
connect_timeout = %v
`,
		c.Address, c.Port, redact(c.Secret), c.HealthCheck, c.PingInterval, c.SlowQuery,
		pc.MaxConns, pc.MinConns, pc.MinIdleConns,
		pc.MaxConnIdleTime.Seconds(), pc.MaxConnLifetime.Seconds(),
		pc.MaxConnLifetimeJitter.Seconds(), pc.HealthCheckPeriod.Seconds(),
		pc.PingTimeout.Seconds(), c.Pool.AcquireTimeout, c.Pool.BorrowTimeout,
		cc.Host, cc.Port, cc.Database, cc.User, redact(cc.Password), cc.ConnectTimeout.Seconds())
	for _, key := range slices.Sorted(maps.Keys(cc.RuntimeParams)) {
		fmt.Fprintf(w, "%s = %q\n", key, cc.RuntimeParams[key])
	}
	return nil
}

func redact(secret string) string {
	if secret == "" {
		return ""
	}
	return "***"
}
