// Package config loads and validates kiosksync configuration and env secrets.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/dowhaus/appconf"
	"github.com/dowhaus/sets"
)

const (
	defaultPort    = 2324
	defaultTimeout = 10
)

// Config holds shared settings, conditional rules, and target Kiosk Satellite tablets.
type Config struct {
	Port           int            `json:"port,omitempty"`
	TimeoutSeconds int            `json:"timeout_seconds,omitempty"`
	ManageDefaults bool           `json:"manage_defaults,omitempty"`
	Ignore         []string       `json:"ignore,omitempty"`
	Shared         map[string]any `json:"shared,omitempty"`
	Rules          []Rule         `json:"rules,omitempty"`
	Tablets        []Tablet       `json:"tablets"`
}

// Rule applies settings to tablets whose live device metadata matches When.
type Rule struct {
	When     RuleMatch      `json:"when"`
	Settings map[string]any `json:"settings"`
}

// RuleMatch specifies inclusive upper-bound logical dp screen thresholds.
// All non-zero fields must match.
type RuleMatch struct {
	MaxWidthDP  float64 `json:"max_width_dp,omitempty"`
	MaxHeightDP float64 `json:"max_height_dp,omitempty"`
}

// Tablet describes a single managed Kiosk Satellite device.
type Tablet struct {
	Name        string         `json:"name"`
	Host        string         `json:"host"`
	Port        int            `json:"port,omitempty"`
	PasswordEnv string         `json:"password_env,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
}

// BaseURL returns http(s)://<host>[:<port>] for this tablet.
func (t Tablet) BaseURL(defaultPort int) string {
	host := strings.TrimSpace(t.Host)
	if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return strings.TrimRight(host, "/")
	}
	port := t.Port
	if port == 0 {
		port = defaultPort
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

// LoadFromAppConfOrFile loads fallbackPath into appCfg when no --config file
// or tablets config is already populated, then parses and validates Config.
func LoadFromAppConfOrFile(appCfg *appconf.Config, fallbackPath string) (*Config, error) {
	if appCfg == nil {
		return nil, errors.New("appconf config is required")
	}
	if fallbackPath != "" && appCfg.GetString("config") == "" {
		if raw, ok := appCfg.Get("tablets"); !ok || raw == nil {
			if _, err := os.Stat(fallbackPath); err == nil {
				if err := appCfg.LoadFile(fallbackPath); err != nil {
					return nil, fmt.Errorf("reading config file: %w", err)
				}
			}
		}
	}
	return FromAppConf(appCfg)
}

// FromAppConf extracts and validates Config from an appconf.Config instance.
func FromAppConf(appCfg *appconf.Config) (*Config, error) {
	if appCfg == nil {
		return nil, errors.New("appconf config is required")
	}
	cfg := Config{
		Port:           appCfg.GetInt("port"),
		TimeoutSeconds: appCfg.GetInt("timeout_seconds"),
		ManageDefaults: appCfg.GetBool("manage_defaults"),
	}
	if err := decodeField(appCfg, "ignore", &cfg.Ignore); err != nil {
		return nil, fmt.Errorf("parsing ignore patterns: %w", err)
	}
	if err := decodeField(appCfg, "shared", &cfg.Shared); err != nil {
		return nil, fmt.Errorf("parsing shared settings: %w", err)
	}
	if cfg.Shared == nil {
		cfg.Shared = collectPrefixed(appCfg.All(), "shared.")
	}
	if err := decodeField(appCfg, "rules", &cfg.Rules); err != nil {
		return nil, fmt.Errorf("parsing rules: %w", err)
	}
	if err := decodeField(appCfg, "tablets", &cfg.Tablets); err != nil {
		return nil, fmt.Errorf("parsing tablets: %w", err)
	}
	if cfg.Port == 0 {
		cfg.Port = defaultPort
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = defaultTimeout
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &cfg, nil
}

func decodeField(appCfg *appconf.Config, key string, dst any) error {
	raw, ok := appCfg.Get(key)
	if !ok || raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func collectPrefixed(all map[string]any, prefix string) map[string]any {
	var out map[string]any
	for k, v := range all {
		if trimmed, ok := strings.CutPrefix(k, prefix); ok && trimmed != "" {
			if out == nil {
				out = make(map[string]any)
			}
			out[trimmed] = v
		}
	}
	return out
}

func (c *Config) validate() error {
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port %d out of range", c.Port)
	}
	if c.TimeoutSeconds < 1 {
		return fmt.Errorf("timeout_seconds must be positive, got %d", c.TimeoutSeconds)
	}
	for i, p := range c.Ignore {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("ignore[%d]: pattern is required", i)
		}
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("ignore[%d] (%q): invalid pattern: %w", i, p, err)
		}
	}
	for i, r := range c.Rules {
		if r.When.MaxWidthDP < 0 {
			return fmt.Errorf("rules[%d]: max_width_dp must be non-negative", i)
		}
		if r.When.MaxHeightDP < 0 {
			return fmt.Errorf("rules[%d]: max_height_dp must be non-negative", i)
		}
		if r.When.MaxWidthDP == 0 && r.When.MaxHeightDP == 0 {
			return fmt.Errorf("rules[%d]: when must specify at least one condition", i)
		}
	}
	if len(c.Tablets) == 0 {
		return errors.New("at least one tablet is required")
	}
	seen := sets.New[string]()
	for i, t := range c.Tablets {
		if strings.TrimSpace(t.Name) == "" {
			return fmt.Errorf("tablets[%d]: name is required", i)
		}
		if strings.TrimSpace(t.Host) == "" {
			return fmt.Errorf("tablets[%d] (%s): host is required", i, t.Name)
		}
		if t.Port < 0 || t.Port > 65535 {
			return fmt.Errorf("tablets[%d] (%s): port %d out of range", i, t.Name, t.Port)
		}
		if seen.Contains(t.Name) {
			return fmt.Errorf("duplicate tablet name %q", t.Name)
		}
		seen.Add(t.Name)
	}
	return nil
}

// LoadEnvFile parses KEY=VALUE lines from path. Missing files return (nil, false, nil).
func LoadEnvFile(path string) (map[string]string, bool, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // env file path is operator-configured
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	vals := make(map[string]string)
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == v[len(v)-1] && (v[0] == '\'' || v[0] == '"') {
			v = v[1 : len(v)-1]
		}
		vals[k] = v
	}
	return vals, true, nil
}

// ResolvePassword looks up a tablet's Remote Administration password from getenv or envMap.
func ResolvePassword(t Tablet, envMap map[string]string, getenv func(string) string) string {
	var candidates []string
	if t.PasswordEnv != "" {
		candidates = append(candidates, t.PasswordEnv)
	}
	if norm := normalizeEnvSuffix(t.Name); norm != "" {
		candidates = append(candidates, "KIOSK_PASSWORD_"+norm, "KIOSKSYNC_PASSWORD_"+norm)
	}
	candidates = append(candidates, "KIOSK_PASSWORD", "KIOSKSYNC_PASSWORD")

	for _, name := range candidates {
		if getenv != nil {
			if val := getenv(name); val != "" {
				return val
			}
		}
		if val := envMap[name]; val != "" {
			return val
		}
	}
	return ""
}

// ResolveSettingEnv resolves exact "${ENV_VAR}" string references using getenv or envMap.
// Non-reference values are returned unchanged. Returns an error if a referenced variable is unset or empty.
func ResolveSettingEnv(val any, envMap map[string]string, getenv func(string) string) (any, error) {
	s, ok := val.(string)
	if !ok || !strings.HasPrefix(s, "${") || !strings.HasSuffix(s, "}") {
		return val, nil
	}
	name := strings.TrimSpace(s[2 : len(s)-1])
	if name == "" {
		return nil, errors.New("empty env reference")
	}
	if getenv != nil {
		if v := getenv(name); v != "" {
			return v, nil
		}
	}
	if v := envMap[name]; v != "" {
		return v, nil
	}
	return nil, fmt.Errorf("missing env var %s", name)
}

func normalizeEnvSuffix(name string) string {
	var b strings.Builder
	prevUnderscore := true
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}
