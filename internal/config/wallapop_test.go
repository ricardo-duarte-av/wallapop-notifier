package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWallapopDefaults(t *testing.T) {
	c := writeConfig(t, "")
	o := c.Wallapop.Options()
	if o.Site != "https://es.wallapop.com" || o.Language != "es-ES" || o.Latitude != 40.4168 || o.Longitude != -3.7038 {
		t.Fatalf("defaults = %+v", o)
	}
	if c.DBPath != "./wallapop.db" {
		t.Errorf("db_path default = %q", c.DBPath)
	}
}

func TestWallapopExplicit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := baseConfig + `wallapop:
  site: "https://it.wallapop.com"
  language: "it-IT"
  latitude: 41.9028
  longitude: 12.4964
  distance_km: 30
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	o := c.Wallapop.Options()
	if o.Site != "https://it.wallapop.com" || o.Language != "it-IT" || o.Latitude != 41.9028 || o.DistanceKM != 30 {
		t.Fatalf("options = %+v", o)
	}
}

func TestWallapopInvalid(t *testing.T) {
	for name, extra := range map[string]string{
		"lat only":   "wallapop:\n  latitude: 40\n",
		"lat range":  "wallapop:\n  latitude: 95\n  longitude: 0\n",
		"neg radius": "wallapop:\n  distance_km: -1\n",
		"http site":  "wallapop:\n  site: \"http://es.wallapop.com\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(baseConfig+extra), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), "wallapop.") {
				t.Fatalf("expected a wallapop.* error, got %v", err)
			}
		})
	}
}

const baseConfig = `matrix:
  homeserver: "https://matrix.org"
  user_id: "@bot:matrix.org"
  access_token: "tok"
  room_id: "!room:matrix.org"
`
