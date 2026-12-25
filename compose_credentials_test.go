package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestComposeFileHoldsNoPassword proves that docker-compose.yml takes every password from the
// environment, fails when one is missing, and puts none on the healthcheck command line.
func TestComposeFileHoldsNoPassword(t *testing.T) {
	content, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatalf("read docker-compose.yml: %v", err)
	}
	var compose struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			Command     any               `yaml:"command"`
			Healthcheck struct {
				Test []string `yaml:"test"`
			} `yaml:"healthcheck"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(content, &compose); err != nil {
		t.Fatalf("parse docker-compose.yml: %v", err)
	}
	required := func(name string) *regexp.Regexp {
		return regexp.MustCompile(`^\$\{` + name + `:\?[^}]*openssl rand -hex 32[^}]*\}$`)
	}
	want := func(where, value, name string) {
		if !required(name).MatchString(value) {
			t.Errorf("%s = %q, want the required variable %s with a hint how to make one", where, value, name)
		}
	}
	bot := compose.Services["xenobot"].Environment
	database := compose.Services["postgres"].Environment
	redis := compose.Services["redis"]
	want("postgres POSTGRES_PASSWORD", database["POSTGRES_PASSWORD"], "POSTGRES_PASSWORD")
	want("xenobot REDIS_PASSWORD", bot["REDIS_PASSWORD"], "REDIS_PASSWORD")
	want("redis REDISCLI_AUTH", redis.Environment["REDISCLI_AUTH"], "REDIS_PASSWORD")

	address := regexp.MustCompile(`^postgresql://xenobot:(\$\{POSTGRES_PASSWORD:\?[^}]*\})@postgres:5432/xenobot$`).
		FindStringSubmatch(bot["DATABASE_URL"])
	if address == nil {
		t.Errorf("DATABASE_URL = %q, want the password from POSTGRES_PASSWORD", bot["DATABASE_URL"])
	}
	if bot["METRICS_AUTH_TOKEN"] != "${METRICS_AUTH_TOKEN:-}" {
		t.Errorf("METRICS_AUTH_TOKEN = %q, want it passed through", bot["METRICS_AUTH_TOKEN"])
	}

	command, ok := redis.Command.([]any)
	if !ok {
		t.Fatalf("redis command = %v, want a list", redis.Command)
	}
	for i, arg := range command {
		if arg == "--requirepass" && i+1 < len(command) {
			value, _ := command[i+1].(string)
			want("redis --requirepass", value, "REDIS_PASSWORD")
		}
	}
	if !strings.Contains(string(content), "--requirepass") {
		t.Error("redis runs without a password")
	}
	test := strings.Join(redis.Healthcheck.Test, " ")
	if test == "" || strings.Contains(test, "REDIS_PASSWORD") || strings.Contains(test, " -a ") {
		t.Errorf("redis healthcheck %q puts a password on the command line, or is missing", test)
	}
}
