// Package syncer plans and applies Kiosk Satellite settings from Config.
package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
)

var sensitiveKeyRE = regexp.MustCompile(`(?i)(password|token|secret|key)`)

// Syncer plans, applies, and exports Kiosk Satellite device configurations.
type Syncer struct {
	client     kiosk.Client
	cfg        *config.Config
	update     bool
	diff       bool
	strict     bool
	tabletName string
	passwordFn func(config.Tablet) string
	out        io.Writer
	summary    *apprun.Summary
}

// Option configures New.
type Option func(*Syncer)

// WithUpdate enables write mode (dry-run by default).
func WithUpdate(update bool) Option { return func(s *Syncer) { s.update = update } }

// WithDiff prints setting-level diffs when planning or applying changes.
func WithDiff(diff bool) Option { return func(s *Syncer) { s.diff = diff } }

// WithStrict fails the run if any tablet is unreachable.
func WithStrict(strict bool) Option { return func(s *Syncer) { s.strict = strict } }

// WithTablet restricts operations to the named tablet.
func WithTablet(name string) Option { return func(s *Syncer) { s.tabletName = name } }

// WithPasswordLookup sets the resolver used to obtain each tablet's admin password.
func WithPasswordLookup(fn func(config.Tablet) string) Option {
	return func(s *Syncer) {
		if fn != nil {
			s.passwordFn = fn
		}
	}
}

// WithOutput overrides the output writer for diff/export lines.
func WithOutput(w io.Writer) Option {
	return func(s *Syncer) {
		if w != nil {
			s.out = w
		}
	}
}

// WithSummary attaches an apprun.Summary for counters and run lines.
func WithSummary(sum *apprun.Summary) Option {
	return func(s *Syncer) { s.summary = sum }
}

// New constructs a Syncer for client and cfg.
func New(client kiosk.Client, cfg *config.Config, opts ...Option) (*Syncer, error) {
	if client == nil {
		return nil, errors.New("kiosk client is required")
	}
	if cfg == nil {
		return nil, errors.New("config is required")
	}
	s := &Syncer{
		client:     client,
		cfg:        cfg,
		out:        io.Discard,
		passwordFn: func(config.Tablet) string { return "" },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Run reconciles all selected tablets, returning an error if any tablet fails
// authentication/validation or (when strict) is unreachable.
func (s *Syncer) Run(ctx context.Context) error {
	targets, err := s.selectTablets()
	if err != nil {
		return err
	}

	var unreachable, failed int64
	for _, tablet := range targets {
		status := s.reconcileOne(ctx, tablet)
		s.inc(status)
		switch status {
		case "unreachable":
			unreachable++
		case "failed":
			failed++
		}
	}

	if failed > 0 {
		return fmt.Errorf("%d tablet(s) failed reconciliation", failed)
	}
	if s.strict && unreachable > 0 {
		return fmt.Errorf("%d tablet(s) unreachable", unreachable)
	}
	return nil
}

// Export fetches and formats live settings for tabletName as JSON.
func (s *Syncer) Export(ctx context.Context, tabletName string, includeSecrets bool) (string, error) {
	tablet, err := s.findTablet(tabletName)
	if err != nil {
		return "", err
	}
	pw := s.passwordFn(tablet)
	if pw == "" {
		return "", fmt.Errorf("missing admin password for %s", tablet.Name)
	}
	baseURL := tablet.BaseURL(s.cfg.Port)
	token, err := s.client.Login(ctx, baseURL, pw)
	if err != nil {
		return "", fmt.Errorf("login %s: %w", tablet.Name, err)
	}
	settings, err := s.client.ExportSettings(ctx, baseURL, token)
	if err != nil {
		return "", fmt.Errorf("export %s: %w", tablet.Name, err)
	}
	if !includeSecrets {
		redacted := make(map[string]any, len(settings))
		for k, v := range settings {
			if sensitiveKeyRE.MatchString(k) {
				redacted[k] = "[redacted]"
			} else {
				redacted[k] = v
			}
		}
		settings = redacted
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	return string(encoded) + "\n", nil
}

func (s *Syncer) selectTablets() ([]config.Tablet, error) {
	if s.tabletName == "" {
		return s.cfg.Tablets, nil
	}
	t, err := s.findTablet(s.tabletName)
	if err != nil {
		return nil, err
	}
	return []config.Tablet{t}, nil
}

func (s *Syncer) findTablet(name string) (config.Tablet, error) {
	for _, t := range s.cfg.Tablets {
		if t.Name == name {
			return t, nil
		}
	}
	return config.Tablet{}, fmt.Errorf("unknown tablet %q", name)
}

func (s *Syncer) reconcileOne(ctx context.Context, tablet config.Tablet) string {
	desired := s.desiredSettings(tablet)
	if len(desired) == 0 {
		slog.Debug("no managed settings for tablet", "tablet", tablet.Name)
		s.linef("ok    %s (0 managed settings)", tablet.Name)
		return "ok"
	}

	pw := s.passwordFn(tablet)
	if pw == "" {
		slog.Error("missing admin password", "tablet", tablet.Name)
		s.linef("err   %s: missing admin password", tablet.Name)
		return "failed"
	}

	baseURL := tablet.BaseURL(s.cfg.Port)
	token, err := s.client.Login(ctx, baseURL, pw)
	if err != nil {
		return s.handleNetError(tablet.Name, "login", err)
	}

	current, err := s.client.ExportSettings(ctx, baseURL, token)
	if err != nil {
		return s.handleNetError(tablet.Name, "export", err)
	}

	patch := computePatch(desired, current)
	if len(patch) == 0 {
		slog.Debug("tablet in sync", "tablet", tablet.Name, "settings", len(desired))
		return "ok"
	}

	s.logDrift(tablet.Name, patch, current)
	if !s.update {
		return "drift"
	}

	slog.Info("patching tablet settings", "tablet", tablet.Name, "count", len(patch))
	res, err := s.client.PatchSettings(ctx, baseURL, token, patch)
	if err != nil {
		return s.handleNetError(tablet.Name, "patch", err)
	}
	if !res.OK {
		slog.Error("tablet rejected settings", "tablet", tablet.Name, "rejected", res.Rejected, "errors", res.Errors)
		s.linef("err   %s: rejected=%v errors=%v", tablet.Name, res.Rejected, res.Errors)
		return "failed"
	}
	s.linef("fixed %s (%d setting(s) updated)", tablet.Name, len(patch))
	return "changed"
}

func (s *Syncer) handleNetError(name, op string, err error) string {
	if _, ok := errors.AsType[*kiosk.UnreachableError](err); ok {
		slog.Warn("tablet unreachable", "tablet", name, "op", op, "err", err)
		s.linef("skip  %s (unreachable during %s)", name, op)
		return "unreachable"
	}
	slog.Error("tablet sync failed", "tablet", name, "op", op, "err", err)
	s.linef("err   %s (%s): %v", name, op, err)
	return "failed"
}

func (s *Syncer) desiredSettings(tablet config.Tablet) map[string]any {
	out := make(map[string]any, len(s.cfg.Shared)+len(tablet.Settings))
	maps.Copy(out, s.cfg.Shared)
	maps.Copy(out, tablet.Settings)
	return out
}

func (s *Syncer) logDrift(name string, patch, current map[string]any) {
	keys := slices.Sorted(maps.Keys(patch))
	verb := "drift"
	if s.update {
		verb = "apply"
	}
	s.linef("%-5s %s (%d setting(s): %v)", verb, name, len(keys), keys)
	if !s.diff {
		return
	}
	for _, k := range keys {
		_, _ = fmt.Fprintf(s.out, "      %s: %s -> %s\n", k, FormatValue(k, current[k]), FormatValue(k, patch[k]))
	}
}

func (s *Syncer) inc(counter string) {
	if s.summary != nil {
		s.summary.Inc(counter)
	}
}

func (s *Syncer) linef(format string, args ...any) {
	if s.summary != nil {
		s.summary.AddLinef(format, args...)
	}
}

func computePatch(desired, current map[string]any) map[string]any {
	var patch map[string]any
	for k, want := range desired {
		cur, ok := current[k]
		if ok && ValuesEqual(cur, want) {
			continue
		}
		if patch == nil {
			patch = make(map[string]any)
		}
		patch[k] = want
	}
	return patch
}

// ValuesEqual compares two JSON/YAML-decoded values, distinguishing booleans from numbers.
func ValuesEqual(cur, want any) bool {
	if _, ok := cur.(bool); ok {
		w, wok := want.(bool)
		return wok && cur == w
	}
	if _, ok := want.(bool); ok {
		return false
	}
	if cf, cok := toFloat64(cur); cok {
		wf, wok := toFloat64(want)
		return wok && cf == wf
	}
	return reflect.DeepEqual(cur, want)
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

// FormatValue formats a setting value as JSON, redacting sensitive keys.
func FormatValue(key string, val any) string {
	if sensitiveKeyRE.MatchString(key) {
		return "[redacted]"
	}
	b, err := json.Marshal(val)
	if err != nil {
		return fmt.Sprintf("%v", val)
	}
	return string(b)
}
