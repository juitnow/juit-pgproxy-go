package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// showConfig runs loadConfig and show with only the given environment
// variables set, and the given TOML (if any) as the configuration file.
func showConfig(t *testing.T, file string, env ...string) (string, error) {
	for _, name := range []string{"PGURL", "PGPROXYSECRET", "PGHOST", "PGPORT",
		"PGDATABASE", "PGUSER", "PGPASSWORD", "PGAPPNAME", "PGSERVICE"} {
		t.Setenv(name, "")
	}
	t.Setenv("PGPASSFILE", filepath.Join(t.TempDir(), "none"))
	for i := 0; i < len(env); i += 2 {
		t.Setenv(env[i], env[i+1])
	}

	path := ""
	if file != "" {
		path = filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	c, err := loadConfig(path)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = c.show(&out)
	return out.String(), err
}

func TestConfig(t *testing.T) {
	tests := []struct {
		name string
		file string
		env  []string
		want []string // lines of the output
	}{{
		name: "defaults",
		env:  []string{"PGPROXYSECRET", "the-secret", "PGHOST", "db.local", "PGUSER", "me"},
		want: []string{
			`address = ""`, `port = 54321`, `secret = "***"`, `health_check = ""`,
			`ping_interval = 5`, `slow_query = 30`,
			fmt.Sprintf(`max_conns = %d`, max(4, runtime.NumCPU())),
			`min_conns = 0`, `min_idle_conns = 0`, `max_conn_idle_time = 1800`,
			`max_conn_lifetime = 3600`, `max_conn_lifetime_jitter = 0`,
			`health_check_period = 60`, `ping_timeout = 0`,
			`acquire_timeout = 30`, `borrow_timeout = 120`,
			`host = "db.local"`, `port = 5432`, `dbname = ""`, `user = "me"`,
			`password = ""`, `connect_timeout = 0`,
			`application_name = "pgproxy"`, `client_encoding = "UTF8"`,
		},
	}, {
		name: "file",
		file: `
			address = "127.0.0.1"
			port = 8080
			secret = "file-secret"
			health_check = "health/x"
			ping_interval = 0.5
			slow_query = 10
			[pool]
			max_conns = 20
			min_conns = 10
			min_idle_conns = 2
			max_conn_idle_time = 60
			max_conn_lifetime = 600
			max_conn_lifetime_jitter = 30
			health_check_period = 15
			ping_timeout = 2.5
			acquire_timeout = 5
			borrow_timeout = 600
			[postgres]
			host = "db.local"
			port = 6543
			dbname = "juit"
			user = "juit"
			password = "it's \\ secret"
			connect_timeout = 10
			application_name = "pgproxy-dev"
			search_path = "app, public"
		`,
		want: []string{
			`address = "127.0.0.1"`, `port = 8080`, `secret = "***"`,
			`health_check = "/health/x"`, `ping_interval = 0.5`, `slow_query = 10`,
			`max_conns = 20`, `min_conns = 10`, `min_idle_conns = 2`,
			`max_conn_idle_time = 60`, `max_conn_lifetime = 600`,
			`max_conn_lifetime_jitter = 30`, `health_check_period = 15`,
			`ping_timeout = 2.5`, `acquire_timeout = 5`, `borrow_timeout = 600`,
			`host = "db.local"`, `port = 6543`, `dbname = "juit"`, `user = "juit"`,
			`password = "***"`, `connect_timeout = 10`,
			`application_name = "pgproxy-dev"`, `search_path = "app, public"`,
		},
	}, {
		name: "environment",
		env: []string{"PGPROXYSECRET", "env-secret", "PGHOST", "env.local",
			"PGPORT", "7654", "PGDATABASE", "envdb", "PGUSER", "envuser",
			"PGPASSWORD", "env-password", "PGAPPNAME", "from-env"},
		want: []string{
			`secret = "***"`, `host = "env.local"`, `port = 7654`,
			`dbname = "envdb"`, `user = "envuser"`, `password = "***"`,
			`application_name = "from-env"`,
		},
	}, {
		name: "PGURL",
		env: []string{"PGPROXYSECRET", "the-secret", "PGURL",
			"psql://app:p%40ss@url.local:6000/urldb?max_conns=4&acquire_timeout=1.5&statement_timeout=30s"},
		want: []string{
			`max_conns = 4`, `acquire_timeout = 1.5`,
			`host = "url.local"`, `port = 6000`, `dbname = "urldb"`,
			`user = "app"`, `password = "***"`, `statement_timeout = "30s"`,
		},
	}, {
		name: "relative PGURL",
		env: []string{"PGPROXYSECRET", "the-secret", "PGHOST", "env.local",
			"PGUSER", "envuser", "PGURL", "mydb"},
		want: []string{`host = "env.local"`, `dbname = "mydb"`, `user = "envuser"`},
	}, {
		name: "file over PGURL over environment",
		file: `
			[pool]
			max_conns = 9
			[postgres]
			host = "file.local"
		`,
		env: []string{"PGPROXYSECRET", "the-secret", "PGHOST", "env.local",
			"PGUSER", "envuser", "PGDATABASE", "envdb", "PGPORT", "7654",
			"PGURL", "psql://urluser@url.local/urldb?max_conns=4"},
		want: []string{
			`max_conns = 9`, `host = "file.local"`, `user = "urluser"`,
			`dbname = "urldb"`, `port = 7654`,
		},
	}, {
		name: "secret in the file wins",
		file: `secret = "file-secret"`,
		env:  []string{"PGPROXYSECRET", "short", "PGHOST", "db.local"},
		want: []string{`secret = "***"`},
	}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, err := showConfig(t, test.file, test.env...)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range test.want {
				if !strings.Contains(out, "\n"+line+"\n") && !strings.HasPrefix(out, line+"\n") {
					t.Errorf("missing %s in:\n%s", line, out)
				}
			}
			for _, secret := range []string{"file-secret", "env-secret", "env-password", "p@ss", "it's"} {
				if strings.Contains(out, secret) {
					t.Errorf("output contains %q:\n%s", secret, out)
				}
			}
		})
	}
}

func TestConfigErrors(t *testing.T) {
	tests := []struct {
		name string
		file string
		env  []string
		want string // part of the error
	}{{
		name: "no secret",
		env:  []string{"PGHOST", "db.local"},
		want: "the secret must be at least 8 characters long",
	}, {
		name: "short secret",
		env:  []string{"PGPROXYSECRET", "short", "PGHOST", "db.local"},
		want: "the secret must be at least 8 characters long",
	}, {
		name: "unknown key",
		file: "[pool]\nmax_conn = 3\nnope = 1",
		env:  []string{"PGPROXYSECRET", "the-secret"},
		want: "unknown key pool.max_conn, pool.nope",
	}, {
		name: "wrong type",
		file: "[pool]\nmax_conns = 2.5",
		env:  []string{"PGPROXYSECRET", "the-secret"},
		want: "cannot decode TOML float",
	}, {
		name: "table in [postgres]",
		file: "[postgres.nested]\nkey = 1",
		env:  []string{"PGPROXYSECRET", "the-secret"},
		want: "[postgres] nested: must be a string, a number or a boolean",
	}, {
		name: "PGURL protocol",
		env:  []string{"PGPROXYSECRET", "the-secret", "PGURL", "https://proxy.local/"},
		want: `PGURL: unsupported protocol "https:", only "psql:" is supported`,
	}, {
		name: "PGURL pool value",
		env:  []string{"PGPROXYSECRET", "the-secret", "PGURL", "psql:///db?max_conns=x"},
		want: `PGURL: max_conns: "x" is not a number`,
	}, {
		name: "PGURL unparsable",
		env:  []string{"PGPROXYSECRET", "the-secret", "PGURL", "psql://u:hidden@host:port/db"},
		want: `invalid port ":port" after host`,
	}, {
		name: "invalid [postgres]",
		file: "[postgres]\nport = \"nope\"\npassword = \"it's hidden\"",
		env:  []string{"PGPROXYSECRET", "the-secret"},
		want: "cannot parse `[postgres]`: invalid port",
	}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := showConfig(t, test.file, test.env...)
			if err == nil {
				t.Fatalf("no error, wanted %q", test.want)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("error %q, wanted %q", err, test.want)
			}
			if strings.Contains(err.Error(), "hidden") {
				t.Errorf("error shows the password: %q", err)
			}
		})
	}
}
