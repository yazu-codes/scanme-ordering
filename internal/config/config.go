package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // slim containers have no time zone files

	"github.com/spf13/viper"
)

// EnvVar holds the whole YAML config in production, like CONFIG_YAML in scanme.
const EnvVar = "CONFIG_YAML_ORDERING"

type Config struct {
	Port           string
	ClientIPHeader string
	DSN            string
	JWTSecret      string
	MenuServiceURL string
	Currency       string
	Location       *time.Location
	PerMinute      float64
	Burst          int
	TrackingPage   string
	Geocoding      Geocoding
}

type Geocoding struct {
	URL        string // empty switches address lookups off
	UserAgent  string
	Language   string
	StreetsURL string // where the streets around restaurants come from; empty switches suggestions off
	Country    string // searches stay inside it, like "bg"; empty is everywhere

	// Google Maps, instead of OpenStreetMap, once both are set.
	GoogleServerKey  string // for lookups, secret
	GoogleBrowserKey string // for the map on the page, public but tied to the site
}

func (g Geocoding) Google() bool { return g.GoogleServerKey != "" && g.GoogleBrowserKey != "" }

// Load reads the config from CONFIG_YAML_ORDERING, or from ./config.yaml when
// that is not set.
func Load() (*Config, error) {
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetDefault("server.port", "8080")
	v.SetDefault("database.port", 5432)
	v.SetDefault("database.sslmode", "disable")
	v.SetDefault("database.timezone", "UTC")
	v.SetDefault("orders.currency", "EUR")
	v.SetDefault("orders.timezone", "Europe/Sofia")
	v.SetDefault("orders.per_minute", 10)
	v.SetDefault("orders.burst", 30)
	v.SetDefault("orders.tracking_page", "https://tapmy.menu/order")
	v.SetDefault("geocoding.url", "https://nominatim.openstreetmap.org")
	v.SetDefault("geocoding.user_agent", "TapMyMenu-ordering/1.0 (+https://tapmy.menu)")
	v.SetDefault("geocoding.language", "bg")
	v.SetDefault("geocoding.country", "bg")
	v.SetDefault("geocoding.streets_url", "https://overpass.private.coffee/api/interpreter")

	if yaml := os.Getenv(EnvVar); yaml != "" {
		if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
			return nil, fmt.Errorf("read %s: %w", EnvVar, err)
		}
	} else {
		v.SetConfigFile("config.yaml")
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("%s is not set and config.yaml can't be read: %w", EnvVar, err)
		}
	}

	c := &Config{
		Port:           v.GetString("server.port"),
		ClientIPHeader: v.GetString("server.client_ip_header"),
		JWTSecret:      v.GetString("jwt_secret"),
		MenuServiceURL: strings.TrimRight(v.GetString("menu_service.url"), "/"),
		Currency:       v.GetString("orders.currency"),
		PerMinute:      v.GetFloat64("orders.per_minute"),
		Burst:          v.GetInt("orders.burst"),
		TrackingPage:   strings.TrimRight(v.GetString("orders.tracking_page"), "/"),
		Geocoding: Geocoding{
			URL:        v.GetString("geocoding.url"),
			UserAgent:  v.GetString("geocoding.user_agent"),
			Language:   v.GetString("geocoding.language"),
			Country:    v.GetString("geocoding.country"),
			StreetsURL: v.GetString("geocoding.streets_url"),

			GoogleServerKey:  strings.TrimSpace(v.GetString("geocoding.google_server_key")),
			GoogleBrowserKey: strings.TrimSpace(v.GetString("geocoding.google_browser_key")),
		},
		DSN: fmt.Sprintf(
			"host=%s user=%s password=%s dbname=%s port=%d sslmode=%s TimeZone=%s",
			quote(v.GetString("database.host")), quote(v.GetString("database.user")),
			quote(v.GetString("database.password")), quote(v.GetString("database.dbname")),
			v.GetInt("database.port"), quote(v.GetString("database.sslmode")),
			// Not quoted: gorm's driver takes this one out of the string itself and
			// would keep the quotes.
			v.GetString("database.timezone"),
		),
	}
	if port := os.Getenv("PORT"); port != "" {
		c.Port = port
	}

	// With an empty secret anybody could sign their own admin token.
	if c.JWTSecret == "" {
		return nil, errors.New("jwt_secret is not set")
	}
	if c.MenuServiceURL == "" {
		return nil, errors.New("menu_service.url is not set")
	}
	if c.PerMinute <= 0 || c.Burst < 1 {
		return nil, errors.New("orders.per_minute and orders.burst must be positive")
	}
	var err error
	if c.Location, err = time.LoadLocation(v.GetString("orders.timezone")); err != nil {
		return nil, fmt.Errorf("orders.timezone: %w", err)
	}
	return c, nil
}

// quote makes a value safe inside a key=value connection string.
func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}
