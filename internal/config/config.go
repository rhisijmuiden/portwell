// Package config loads Portwell's configuration from a YAML file and
// PORTWELL_* environment variables (environment wins).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the root configuration.
type Config struct {
	// HTTP serves the web UI, the REST API and (later) WebDAV.
	HTTP HTTPConfig `yaml:"http"`
	// DataDir holds the database, keys and runtime state.
	DataDir  string         `yaml:"dataDir"`
	Database DatabaseConfig `yaml:"database"`
	Update   UpdateConfig   `yaml:"update"`
	Log      LogConfig      `yaml:"log"`

	// path is the file this config was loaded from (empty if none).
	path string
}

// HTTPConfig configures the web listener.
type HTTPConfig struct {
	Listen string `yaml:"listen"`
	// PublicURL is the external URL as seen through the reverse proxy
	// (e.g. Zoraxy), used for links in mails and OAuth redirects.
	PublicURL string `yaml:"publicURL"`
	// TrustedProxies lists CIDRs whose X-Forwarded-* headers are honoured.
	TrustedProxies []string `yaml:"trustedProxies"`
}

// DatabaseConfig selects the database backend.
type DatabaseConfig struct {
	// Driver is "sqlite" (default) or "postgres".
	Driver string `yaml:"driver"`
	// DSN is the PostgreSQL connection string, or the SQLite file path
	// (defaults to <dataDir>/portwell.db).
	DSN string `yaml:"dsn"`
}

// UpdateConfig controls the built-in updater.
type UpdateConfig struct {
	// Repository on GitHub that publishes releases.
	Repository string `yaml:"repository"`
	// Channel is the initial channel; the UI setting stored in the
	// database takes precedence once it is changed there.
	Channel string `yaml:"channel"`
	// Disabled turns self-update off (package managers, locked-down hosts).
	Disabled bool `yaml:"disabled"`
	// APIURL overrides the GitHub API base URL (mirrors, GitHub Enterprise, tests).
	APIURL string `yaml:"apiURL"`
}

// LogConfig controls logging.
type LogConfig struct {
	Level string `yaml:"level"` // debug, info, warn, error
}

// Default returns the configuration used when nothing is set.
func Default() Config {
	return Config{
		HTTP:     HTTPConfig{Listen: ":8080"},
		DataDir:  defaultDataDir(),
		Database: DatabaseConfig{Driver: "sqlite"},
		Update:   UpdateConfig{Repository: "rhisijmuiden/portwell", Channel: "production"},
		Log:      LogConfig{Level: "info"},
	}
}

// DefaultPath returns the platform's default config file location.
func DefaultPath() string {
	if p := os.Getenv("PORTWELL_CONFIG"); p != "" {
		return p
	}
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(programData(), "Portwell", "portwell.yaml")
	default:
		if inDocker() {
			return "/data/portwell.yaml"
		}
		return "/etc/portwell/portwell.yaml"
	}
}

func defaultDataDir() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(programData(), "Portwell", "data")
	default:
		if inDocker() {
			return "/data"
		}
		return "/var/lib/portwell"
	}
}

func programData() string {
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

func inDocker() bool {
	if os.Getenv("PORTWELL_INSTALL_MODE") == "docker" {
		return true
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// Load reads the config file at path (missing file is fine) and applies
// environment overrides.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, fmt.Errorf("parse %s: %w", path, err)
			}
			cfg.path = path
		case errors.Is(err, fs.ErrNotExist):
			// Defaults only.
		default:
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
	}
	applyEnv(&cfg)
	return cfg, cfg.Validate()
}

// Path returns the file the config was loaded from.
func (c Config) Path() string { return c.path }

func applyEnv(c *Config) {
	set := func(key string, dst *string) {
		if v, ok := os.LookupEnv("PORTWELL_" + key); ok {
			*dst = v
		}
	}
	set("HTTP_LISTEN", &c.HTTP.Listen)
	set("HTTP_PUBLIC_URL", &c.HTTP.PublicURL)
	set("DATA_DIR", &c.DataDir)
	set("DATABASE_DRIVER", &c.Database.Driver)
	set("DATABASE_DSN", &c.Database.DSN)
	set("UPDATE_REPOSITORY", &c.Update.Repository)
	set("UPDATE_CHANNEL", &c.Update.Channel)
	set("UPDATE_API_URL", &c.Update.APIURL)
	set("LOG_LEVEL", &c.Log.Level)
	if v, ok := os.LookupEnv("PORTWELL_HTTP_TRUSTED_PROXIES"); ok {
		c.HTTP.TrustedProxies = splitList(v)
	}
	if v, ok := os.LookupEnv("PORTWELL_UPDATE_DISABLED"); ok {
		c.Update.Disabled = v == "1" || strings.EqualFold(v, "true")
	}
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Validate checks the configuration for obvious mistakes.
func (c Config) Validate() error {
	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		return fmt.Errorf("database.driver must be sqlite or postgres, got %q", c.Database.Driver)
	}
	if c.Database.Driver == "postgres" && c.Database.DSN == "" {
		return errors.New("database.dsn is required for postgres")
	}
	switch c.Update.Channel {
	case "production", "test":
	default:
		return fmt.Errorf("update.channel must be production or test, got %q", c.Update.Channel)
	}
	if c.DataDir == "" {
		return errors.New("dataDir must be set")
	}
	return nil
}
