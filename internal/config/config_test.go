package config

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const valid = `
database: {host: localhost, user: postgres, password: "it's a \\ pass word", dbname: orders}
jwt_secret: s
menu_service: {url: "https://menu.example.com/"}
`

func TestLoad(t *testing.T) {
	t.Setenv("PORT", "9000")
	t.Setenv(EnvVar, valid)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "9000" || c.MenuServiceURL != "https://menu.example.com" || c.Location.String() != "Europe/Sofia" || c.Currency != "EUR" {
		t.Fatalf("unexpected config: %+v", c)
	}
	conn, err := pgx.ParseConfig(c.DSN)
	if err != nil {
		t.Fatal(err)
	}
	if conn.Password != `it's a \ pass word` || conn.Database != "orders" || conn.Port != 5432 {
		t.Fatalf("unexpected connection: %q %q %d", conn.Password, conn.Database, conn.Port)
	}
}

func TestLoadRefusesUnsafeConfig(t *testing.T) {
	for _, missing := range []string{"jwt_secret: s", `menu_service: {url: "https://menu.example.com/"}`} {
		t.Setenv(EnvVar, strings.Replace(valid, missing, "", 1))
		if _, err := Load(); err == nil {
			t.Fatalf("loaded without %s", missing)
		}
	}
}

// The database driver has its own ideas about the string, so try it for real.
func TestDSNConnects(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN is not set")
	}
	target, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	yaml := strings.NewReplacer(
		"host: localhost", "host: "+target.Host+", port: "+strconv.Itoa(int(target.Port)),
		"user: postgres", "user: "+target.User,
		`"it's a \\ pass word"`, "'"+target.Password+"'",
		"dbname: orders", "dbname: "+target.Database,
	).Replace(valid)
	t.Setenv(EnvVar, yaml)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gorm.Open(postgres.Open(c.DSN), &gorm.Config{}); err != nil {
		t.Fatal(err)
	}
}
