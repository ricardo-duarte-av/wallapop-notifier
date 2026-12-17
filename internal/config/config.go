// Package config loads and validates the daemon configuration from a YAML file.
package config

import (
	"fmt"
	"net/url"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/ricardo-duarte-av/wallapop-notifier/internal/wallapop"
)

// Config is the top-level daemon configuration.
type Config struct {
	Matrix   Matrix   `yaml:"matrix"`
	Wallapop Wallapop `yaml:"wallapop"`
	Poll     Poll     `yaml:"poll"`
	DBPath   string   `yaml:"db_path"`
}

// Wallapop holds the settings every search shares. Wallapop searches are
// always centred on a location, unlike OLX's nationwide ones.
type Wallapop struct {
	Site       string   `yaml:"site"`        // e.g. https://es.wallapop.com
	Language   string   `yaml:"language"`    // e.g. es-ES
	Latitude   *float64 `yaml:"latitude"`    // search centre
	Longitude  *float64 `yaml:"longitude"`   //
	DistanceKM int      `yaml:"distance_km"` // radius; 0 = Wallapop's default
}

// Options converts the config into client options.
func (w Wallapop) Options() wallapop.Options {
	o := wallapop.Options{Site: w.Site, Language: w.Language, DistanceKM: w.DistanceKM}
	if w.Latitude != nil {
		o.Latitude = *w.Latitude
	}
	if w.Longitude != nil {
		o.Longitude = *w.Longitude
	}
	return o
}

// Matrix holds Matrix homeserver connection details.
type Matrix struct {
	Homeserver  string `yaml:"homeserver"`
	UserID      string `yaml:"user_id"`
	AccessToken string `yaml:"access_token"`
	RoomID      string `yaml:"room_id"`
}

// Poll holds polling behaviour settings.
type Poll struct {
	IntervalSeconds int `yaml:"interval_seconds"`
	MaxPages        int `yaml:"max_pages"`

	// JitterPercent spreads each tick randomly by ±this percentage of the
	// interval, so the daemon does not hit Wallapop on a perfectly regular beat.
	// A pointer so an explicit "jitter_percent: 0" disables jitter rather than
	// reading as unset.
	JitterPercent *int `yaml:"jitter_percent"`
}

// Jitter returns the tick spread as a fraction of the interval (0.1 = ±10%).
func (p Poll) Jitter() float64 {
	if p.JitterPercent == nil {
		return 0.1
	}
	return float64(*p.JitterPercent) / 100
}

// Load reads, parses and validates the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Poll.IntervalSeconds == 0 {
		c.Poll.IntervalSeconds = 300
	}
	if c.Poll.MaxPages == 0 {
		c.Poll.MaxPages = 10
	}
	if c.DBPath == "" {
		c.DBPath = "./wallapop.db"
	}
	def := wallapop.DefaultOptions()
	if c.Wallapop.Site == "" {
		c.Wallapop.Site = def.Site
	}
	if c.Wallapop.Language == "" {
		c.Wallapop.Language = def.Language
	}
	if c.Wallapop.Latitude == nil && c.Wallapop.Longitude == nil {
		c.Wallapop.Latitude, c.Wallapop.Longitude = &def.Latitude, &def.Longitude
	}
}

func (c *Config) validate() error {
	switch {
	case c.Matrix.Homeserver == "":
		return fmt.Errorf("matrix.homeserver is required")
	case c.Matrix.UserID == "":
		return fmt.Errorf("matrix.user_id is required")
	case c.Matrix.AccessToken == "":
		return fmt.Errorf("matrix.access_token is required")
	case c.Matrix.RoomID == "":
		return fmt.Errorf("matrix.room_id is required")
	case c.Poll.IntervalSeconds < 30:
		return fmt.Errorf("poll.interval_seconds must be >= 30 to avoid hammering Wallapop")
	case c.Poll.JitterPercent != nil && (*c.Poll.JitterPercent < 0 || *c.Poll.JitterPercent > 50):
		return fmt.Errorf("poll.jitter_percent must be between 0 and 50")
	case (c.Wallapop.Latitude == nil) != (c.Wallapop.Longitude == nil):
		return fmt.Errorf("wallapop.latitude and wallapop.longitude must be set together")
	case *c.Wallapop.Latitude < -90 || *c.Wallapop.Latitude > 90:
		return fmt.Errorf("wallapop.latitude must be between -90 and 90")
	case *c.Wallapop.Longitude < -180 || *c.Wallapop.Longitude > 180:
		return fmt.Errorf("wallapop.longitude must be between -180 and 180")
	case c.Wallapop.DistanceKM < 0:
		return fmt.Errorf("wallapop.distance_km must not be negative")
	}
	if u, err := url.Parse(c.Wallapop.Site); err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("wallapop.site must be an https URL such as https://es.wallapop.com")
	}
	return nil
}
