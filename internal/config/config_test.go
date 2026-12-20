package config_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/appconf"
	"github.com/dowhaus/kiosksync/internal/config"
)

func TestTabletBaseURL(t *testing.T) {
	cases := []struct {
		tablet config.Tablet
		def    int
		want   string
	}{
		{config.Tablet{Host: "http://192.168.80.10:8080/"}, 2324, "http://192.168.80.10:8080"},
		{config.Tablet{Host: "https://kiosk.dowhaus.com"}, 2324, "https://kiosk.dowhaus.com"},
		{config.Tablet{Host: "192.168.80.146"}, 2324, "http://192.168.80.146:2324"},
		{config.Tablet{Host: "192.168.80.146", Port: 9999}, 2324, "http://192.168.80.146:9999"},
	}
	for _, tc := range cases {
		if got := tc.tablet.BaseURL(tc.def); got != tc.want {
			t.Fatalf("BaseURL = %q, want %q", got, tc.want)
		}
	}
}

func TestLoadFromAppConfOrFile(t *testing.T) {
	if _, err := config.LoadFromAppConfOrFile(nil, ""); err == nil {
		t.Fatal("expected error for nil appCfg")
	}
	if _, err := config.FromAppConf(nil); err == nil {
		t.Fatal("expected error for nil FromAppConf")
	}

	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(yamlPath, []byte(`
shared:
  voice.wake_arbitration: true
tablets:
  - name: KitchenRefrigerator1
    host: 192.168.80.146
    settings:
      browser.zoom: 1.0
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	ac := appconf.New()
	cfg, err := config.LoadFromAppConfOrFile(ac, yamlPath)
	if err != nil {
		t.Fatalf("LoadFromAppConfOrFile: %v", err)
	}
	if cfg.Port != 2324 || cfg.TimeoutSeconds != 10 || len(cfg.Tablets) != 1 {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if got, ok := cfg.Shared["voice.wake_arbitration"]; !ok || got != true {
		t.Fatalf("cfg.Shared[voice.wake_arbitration] = %v (ok=%v), want true", got, ok)
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n\t: bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadFromAppConfOrFile(appconf.New(), badPath); err == nil {
		t.Fatal("expected parse error for bad YAML")
	}
}

func TestFromAppConfErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*appconf.Config)
	}{
		{
			name: "bad shared json",
			setup: func(c *appconf.Config) {
				c.Set("shared", "not-a-map", appconf.SourceFile)
			},
		},
		{
			name: "unmarshalable shared",
			setup: func(c *appconf.Config) {
				c.Set("shared", math.NaN(), appconf.SourceFile)
			},
		},
		{
			name: "bad tablets",
			setup: func(c *appconf.Config) {
				c.Set("tablets", "not-a-list", appconf.SourceFile)
			},
		},
		{
			name: "port out of range",
			setup: func(c *appconf.Config) {
				c.Set("port", 70000, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "1.2.3.4"}}, appconf.SourceFile)
			},
		},
		{
			name: "negative timeout",
			setup: func(c *appconf.Config) {
				c.Set("timeout_seconds", -1, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "1.2.3.4"}}, appconf.SourceFile)
			},
		},
		{
			name:  "no tablets",
			setup: func(c *appconf.Config) {},
		},
		{
			name: "missing name",
			setup: func(c *appconf.Config) {
				c.Set("tablets", []map[string]any{{"name": " ", "host": "1.2.3.4"}}, appconf.SourceFile)
			},
		},
		{
			name: "missing host",
			setup: func(c *appconf.Config) {
				c.Set("tablets", []map[string]any{{"name": "t1", "host": ""}}, appconf.SourceFile)
			},
		},
		{
			name: "tablet port out of range",
			setup: func(c *appconf.Config) {
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "1.2.3.4", "port": 70000}}, appconf.SourceFile)
			},
		},
		{
			name: "duplicate tablet",
			setup: func(c *appconf.Config) {
				c.Set("tablets", []map[string]any{
					{"name": "t1", "host": "1.2.3.4"},
					{"name": "t1", "host": "1.2.3.5"},
				}, appconf.SourceFile)
			},
		},
		{
			name: "empty rule when",
			setup: func(c *appconf.Config) {
				c.Set("rules", []map[string]any{{"when": map[string]any{}, "settings": map[string]any{"a": 1}}}, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "negative max_width_dp",
			setup: func(c *appconf.Config) {
				c.Set("rules", []map[string]any{{"when": map[string]any{"max_width_dp": -1}, "settings": map[string]any{"a": 1}}}, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "negative max_height_dp",
			setup: func(c *appconf.Config) {
				c.Set("rules", []map[string]any{{"when": map[string]any{"max_height_dp": -1}, "settings": map[string]any{"a": 1}}}, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "invalid rules type",
			setup: func(c *appconf.Config) {
				c.Set("rules", "not-a-list", appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "invalid ignore type",
			setup: func(c *appconf.Config) {
				c.Set("ignore", "not-a-list", appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "empty ignore pattern",
			setup: func(c *appconf.Config) {
				c.Set("ignore", []string{"  "}, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
		{
			name: "invalid ignore glob",
			setup: func(c *appconf.Config) {
				c.Set("ignore", []string{"["}, appconf.SourceFile)
				c.Set("tablets", []map[string]any{{"name": "t1", "host": "h1"}}, appconf.SourceFile)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ac := appconf.New()
			tc.setup(ac)
			if _, err := config.FromAppConf(ac); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestEnvFileAndResolvePassword(t *testing.T) {
	dir := t.TempDir()
	vals, ok, err := config.LoadEnvFile(filepath.Join(dir, "missing.env"))
	if err != nil || ok || vals != nil {
		t.Fatalf("unexpected missing env result: vals=%v ok=%v err=%v", vals, ok, err)
	}

	if _, _, err := config.LoadEnvFile(dir); err == nil {
		t.Fatal("expected error reading directory as file")
	}

	envPath := filepath.Join(dir, "kiosk.env")
	content := "# comment\n\nnoequalsline\nKIOSK_PASSWORD='shared-pw'\nKIOSK_PASSWORD_T_1=\"per-pw\"\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	envMap, ok, err := config.LoadEnvFile(envPath)
	if err != nil || !ok {
		t.Fatalf("LoadEnvFile: ok=%v err=%v", ok, err)
	}
	if envMap["KIOSK_PASSWORD"] != "shared-pw" || envMap["KIOSK_PASSWORD_T_1"] != "per-pw" {
		t.Fatalf("unexpected envMap: %v", envMap)
	}

	tCustom := config.Tablet{Name: "t-1", PasswordEnv: "CUSTOM_PW"}
	if got := config.ResolvePassword(tCustom, envMap, func(k string) string {
		if k == "CUSTOM_PW" {
			return "env-pw"
		}
		return ""
	}); got != "env-pw" {
		t.Fatalf("got %q, want env-pw", got)
	}
	if got := config.ResolvePassword(config.Tablet{Name: "t-1"}, envMap, nil); got != "per-pw" {
		t.Fatalf("got %q, want per-pw", got)
	}
	if got := config.ResolvePassword(config.Tablet{Name: "other"}, envMap, nil); got != "shared-pw" {
		t.Fatalf("got %q, want shared-pw", got)
	}
	if got := config.ResolvePassword(config.Tablet{Name: "other"}, map[string]string{}, nil); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestResolveSettingEnv(t *testing.T) {
	envMap := map[string]string{"FROM_FILE": "file-secret"}
	getenv := func(k string) string {
		if k == "FROM_ENV" {
			return "env-secret"
		}
		return ""
	}

	if got, err := config.ResolveSettingEnv(true, envMap, getenv); err != nil || got != true {
		t.Fatalf("bool passthrough: got=%v err=%v", got, err)
	}
	if got, err := config.ResolveSettingEnv("plain", envMap, getenv); err != nil || got != "plain" {
		t.Fatalf("string passthrough: got=%v err=%v", got, err)
	}
	if got, err := config.ResolveSettingEnv("${FROM_ENV}", envMap, getenv); err != nil || got != "env-secret" {
		t.Fatalf("FROM_ENV: got=%v err=%v", got, err)
	}
	if got, err := config.ResolveSettingEnv("${FROM_FILE}", envMap, nil); err != nil || got != "file-secret" {
		t.Fatalf("FROM_FILE: got=%v err=%v", got, err)
	}
	if _, err := config.ResolveSettingEnv("${ }", envMap, getenv); err == nil {
		t.Fatal("expected error for empty env reference")
	}
	if _, err := config.ResolveSettingEnv("${MISSING}", envMap, getenv); err == nil {
		t.Fatal("expected error for missing env var")
	}
}
