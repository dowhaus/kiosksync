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
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
	"go.yaml.in/yaml/v4"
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
	resolveFn  func(any) (any, error)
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

// WithSettingResolver sets a resolver applied to each desired setting value before comparison or patching.
func WithSettingResolver(fn func(any) (any, error)) Option {
	return func(s *Syncer) {
		if fn != nil {
			s.resolveFn = fn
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
		resolveFn:  func(v any) (any, error) { return v, nil },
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
	var snapshots []tabletSnapshot
	healthByTablet := make(map[string]*kiosk.HealthInfo, len(targets))
	for _, tablet := range targets {
		status, defs, health := s.reconcileOne(ctx, tablet)
		s.inc(status)
		switch status {
		case "unreachable":
			unreachable++
		case "failed":
			failed++
		}
		if health != nil {
			healthByTablet[tablet.Name] = health
		}
		if len(defs) > 0 {
			snapshots = append(snapshots, tabletSnapshot{name: tablet.Name, defs: defs})
		}
	}
	if s.diff {
		s.renderUnmanagedNonDefault(snapshots, targets, healthByTablet)
	}

	if failed > 0 {
		return fmt.Errorf("%d tablet(s) failed reconciliation", failed)
	}
	if s.strict && unreachable > 0 {
		return fmt.Errorf("%d tablet(s) unreachable", unreachable)
	}
	return nil
}

// Info queries live device status for all selected tablets and returns a formatted table.
func (s *Syncer) Info(ctx context.Context) (string, error) {
	targets, err := s.selectTablets()
	if err != nil {
		return "", err
	}
	rows := [][]string{{"TABLET", "SCREEN", "HEADLESS", "SS", "VERSION", "UPTIME", "URL"}}

	var unreachable, failed int
	for _, tablet := range targets {
		pw := s.passwordFn(tablet)
		if pw == "" {
			failed++
			rows = append(rows, []string{tablet.Name, "-", "-", "-", "-", "-", "error: missing password"})
			continue
		}
		baseURL := tablet.BaseURL(s.cfg.Port)
		token, err := s.client.Login(ctx, baseURL, pw)
		if err != nil {
			if ue, ok := errors.AsType[*kiosk.UnreachableError](err); ok && ue != nil {
				unreachable++
				rows = append(rows, []string{tablet.Name, "-", "-", "-", "-", "-", "unreachable"})
			} else {
				failed++
				rows = append(rows, []string{tablet.Name, "-", "-", "-", "-", "-", fmt.Sprintf("error: %v", err)})
			}
			continue
		}
		info, err := s.client.GetInfo(ctx, baseURL, token)
		if err != nil {
			failed++
			rows = append(rows, []string{tablet.Name, "-", "-", "-", "-", "-", fmt.Sprintf("error: %v", err)})
			continue
		}
		up := (time.Duration(info.Uptime.App) * time.Millisecond).Truncate(time.Second)
		rows = append(rows, []string{
			tablet.Name,
			strconv.FormatBool(info.ScreenOn),
			strconv.FormatBool(info.Headless),
			strconv.FormatBool(info.ScreensaverActive),
			info.AppVersion,
			up.String(),
			info.CurrentURL,
		})
	}
	table := formatTable(rows)

	if failed > 0 {
		return table, fmt.Errorf("%d tablet(s) failed info", failed)
	}
	if s.strict && unreachable > 0 {
		return table, fmt.Errorf("%d tablet(s) unreachable", unreachable)
	}
	return table, nil
}

func formatTable(rows [][]string) string {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, col := range row {
			widths[i] = max(widths[i], len(col))
		}
	}
	var buf strings.Builder
	for _, row := range rows {
		for i, col := range row {
			if i > 0 {
				buf.WriteString("  ")
			}
			buf.WriteString(col)
			if i < len(row)-1 {
				buf.WriteString(strings.Repeat(" ", widths[i]-len(col)))
			}
		}
		buf.WriteByte('\n')
	}
	return buf.String()
}

// Restart restarts the Kiosk Satellite app on all selected tablets (dry-run unless update is enabled).
func (s *Syncer) Restart(ctx context.Context) error {
	targets, err := s.selectTablets()
	if err != nil {
		return err
	}
	var unreachable, failed int
	for _, tablet := range targets {
		pw := s.passwordFn(tablet)
		if pw == "" {
			failed++
			s.inc("failed")
			s.linef("err   %s: missing admin password", tablet.Name)
			continue
		}
		if !s.update {
			s.inc("drift")
			s.linef("would restart %s", tablet.Name)
			slog.Info("would restart tablet", "tablet", tablet.Name)
			continue
		}
		baseURL := tablet.BaseURL(s.cfg.Port)
		token, err := s.client.Login(ctx, baseURL, pw)
		if err != nil {
			if ue, ok := errors.AsType[*kiosk.UnreachableError](err); ok && ue != nil {
				unreachable++
				s.inc("unreachable")
				s.linef("skip  %s (unreachable): %v", tablet.Name, err)
			} else {
				failed++
				s.inc("failed")
				s.linef("err   %s (login): %v", tablet.Name, err)
			}
			continue
		}
		if err := s.client.RestartApp(ctx, baseURL, token); err != nil {
			failed++
			s.inc("failed")
			s.linef("err   %s (restart): %v", tablet.Name, err)
			continue
		}
		s.inc("changed")
		s.linef("ok    %s restarted", tablet.Name)
		slog.Info("restarted tablet", "tablet", tablet.Name)
	}
	if failed > 0 {
		return fmt.Errorf("%d tablet(s) failed restart", failed)
	}
	if s.strict && unreachable > 0 {
		return fmt.Errorf("%d tablet(s) unreachable", unreachable)
	}
	return nil
}

// ExportOptions controls how Export fetches and formats live tablet settings.
type ExportOptions struct {
	IncludeSecrets bool
	NonDefault     bool
	Unmanaged      bool
	YAML           bool
}

// Export fetches and formats live settings for tabletName as JSON or YAML.
func (s *Syncer) Export(ctx context.Context, tabletName string, opts ExportOptions) (string, error) {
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

	var settings map[string]any
	if opts.NonDefault {
		defs, err := s.client.ListSettings(ctx, baseURL, token)
		if err != nil {
			return "", fmt.Errorf("list settings %s: %w", tablet.Name, err)
		}
		settings = make(map[string]any)
		for _, d := range defs {
			if isNonDefault(d) {
				settings[d.Key] = settingExportValue(d)
			}
		}
	} else {
		raw, err := s.client.ExportSettings(ctx, baseURL, token)
		if err != nil {
			return "", fmt.Errorf("export %s: %w", tablet.Name, err)
		}
		settings = raw
		if !opts.IncludeSecrets {
			settings = redactSettingsMap(raw)
		}
	}

	if opts.Unmanaged {
		var health *kiosk.HealthInfo
		if len(s.cfg.Rules) > 0 {
			h, err := s.client.GetHealth(ctx, baseURL)
			if err != nil {
				return "", fmt.Errorf("health %s: %w", tablet.Name, err)
			}
			health = &h
		}
		for k := range s.desiredSettings(tablet, health) {
			delete(settings, k)
		}
	}

	var encoded []byte
	if opts.YAML {
		encoded, err = yaml.Marshal(settings)
	} else {
		encoded, err = json.MarshalIndent(settings, "", "  ")
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(encoded), "\n") + "\n", nil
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

type tabletSnapshot struct {
	name string
	defs []kiosk.SettingDefinition
}

func redactSettingsMap(settings map[string]any) map[string]any {
	redacted := make(map[string]any, len(settings))
	for k, v := range settings {
		if sensitiveKeyRE.MatchString(k) {
			redacted[k] = "[redacted]"
		} else {
			redacted[k] = v
		}
	}
	return redacted
}

func isNonDefault(def kiosk.SettingDefinition) bool {
	if def.Hidden {
		return false
	}
	if def.Secret {
		str, ok := def.Value.(string)
		return ok && str != ""
	}
	return !ValuesEqual(def.Value, def.Default)
}

func settingExportValue(d kiosk.SettingDefinition) any {
	if d.Secret || sensitiveKeyRE.MatchString(d.Key) {
		return "[redacted]"
	}
	return d.Value
}

func (s *Syncer) reconcileOne(ctx context.Context, tablet config.Tablet) (string, []kiosk.SettingDefinition, *kiosk.HealthInfo) {
	baseURL := tablet.BaseURL(s.cfg.Port)
	var health *kiosk.HealthInfo
	if len(s.cfg.Rules) > 0 {
		h, err := s.client.GetHealth(ctx, baseURL)
		if err != nil {
			return s.handleNetError(tablet.Name, "health", err), nil, nil
		}
		health = &h
	}

	desired := s.desiredSettings(tablet, health)
	if len(desired) == 0 && !s.diff && !s.cfg.ManageDefaults {
		slog.Debug("no managed settings for tablet", "tablet", tablet.Name)
		s.linef("ok    %s (0 managed settings)", tablet.Name)
		return "ok", nil, health
	}

	for _, k := range slices.Sorted(maps.Keys(desired)) {
		resolved, err := s.resolveFn(desired[k])
		if err != nil {
			slog.Error("resolve setting failed", "tablet", tablet.Name, "key", k, "err", err)
			s.linef("err   %s: setting %s: %v", tablet.Name, k, err)
			return "failed", nil, health
		}
		desired[k] = resolved
	}

	pw := s.passwordFn(tablet)
	if pw == "" {
		slog.Error("missing admin password", "tablet", tablet.Name)
		s.linef("err   %s: missing admin password", tablet.Name)
		return "failed", nil, health
	}

	token, err := s.client.Login(ctx, baseURL, pw)
	if err != nil {
		return s.handleNetError(tablet.Name, "login", err), nil, health
	}

	var defs []kiosk.SettingDefinition
	if s.cfg.ManageDefaults || s.diff {
		defs, err = s.client.ListSettings(ctx, baseURL, token)
		if err != nil {
			return s.handleNetError(tablet.Name, "list-settings", err), nil, health
		}
	}
	if s.cfg.ManageDefaults {
		s.mergeDefaults(desired, defs)
	}

	status := "ok"
	if len(desired) > 0 {
		current, err := s.client.ExportSettings(ctx, baseURL, token)
		if err != nil {
			return s.handleNetError(tablet.Name, "export", err), nil, health
		}

		patch := computePatch(desired, current)
		if len(patch) == 0 {
			slog.Debug("tablet in sync", "tablet", tablet.Name, "settings", len(desired))
		} else {
			s.logDrift(tablet.Name, patch, current)
			if !s.update {
				status = "drift"
			} else {
				slog.Info("patching tablet settings", "tablet", tablet.Name, "count", len(patch))
				res, err := s.client.PatchSettings(ctx, baseURL, token, patch)
				if err != nil {
					return s.handleNetError(tablet.Name, "patch", err), nil, health
				}
				if !res.OK {
					slog.Error("tablet rejected settings", "tablet", tablet.Name, "rejected", res.Rejected, "errors", res.Errors)
					s.linef("err   %s: rejected=%v errors=%v", tablet.Name, res.Rejected, res.Errors)
					return "failed", nil, health
				}
				s.linef("fixed %s (%d setting(s) updated)", tablet.Name, len(patch))
				status = "changed"
			}
		}
	}

	if wantsRtspListener(desired) {
		next, ok := s.ensureRtspListener(ctx, tablet.Name, baseURL, token, status)
		if !ok {
			return next, nil, health
		}
		status = next
	}

	return status, defs, health
}

func wantsRtspListener(desired map[string]any) bool {
	cam, camOK := desired["camera.enabled"].(bool)
	rtsp, rtspOK := desired["camera.rtsp.enabled"].(bool)
	return camOK && cam && rtspOK && rtsp
}

// ensureRtspListener cycles camera.rtsp.enabled when Kiosk Satellite reports the listener stopped,
// or brings a detached Activity back to the foreground so RTSP can attach.
func (s *Syncer) ensureRtspListener(ctx context.Context, name, baseURL, token, status string) (string, bool) {
	rtsp, err := s.client.GetRtspStatus(ctx, baseURL, token)
	if err != nil {
		if errors.Is(err, kiosk.ErrActivityDetached) {
			return s.handleDetachedRtsp(ctx, name, baseURL, token, status)
		}
		return s.handleNetError(name, "rtsp-status", err), false
	}
	if rtsp.Listening {
		slog.Debug("rtsp listener active", "tablet", name)
		return status, true
	}
	if !s.update {
		s.linef("drift %s (rtsp listener stopped)", name)
		if s.diff {
			s.writeLine("      rtsp.listening: false -> true (restart camera.rtsp.enabled)")
		}
		if status == "ok" {
			return "drift", true
		}
		return status, true
	}
	slog.Info("restarting stopped rtsp listener", "tablet", name, "error", rtsp.Error)
	for _, enabled := range []bool{false, true} {
		res, err := s.client.PatchSettings(ctx, baseURL, token, map[string]any{"camera.rtsp.enabled": enabled})
		if err != nil {
			return s.handleNetError(name, "rtsp-restart", err), false
		}
		if !res.OK {
			slog.Error("tablet rejected rtsp restart", "tablet", name, "enabled", enabled, "rejected", res.Rejected, "errors", res.Errors)
			s.linef("err   %s: rtsp restart rejected=%v errors=%v", name, res.Rejected, res.Errors)
			return "failed", false
		}
	}
	s.linef("fixed %s (restarted rtsp listener)", name)
	return "changed", true
}

func (s *Syncer) handleDetachedRtsp(ctx context.Context, name, baseURL, token, status string) (string, bool) {
	if !s.update {
		s.linef("drift %s (activity detached; rtsp unavailable)", name)
		if s.diff {
			s.writeLine("      activity: detached -> foreground (bringToFront for rtsp)")
		}
		if status == "ok" {
			return "drift", true
		}
		return status, true
	}
	slog.Info("bringing detached kiosk app to front for rtsp", "tablet", name)
	if err := s.client.BringToFront(ctx, baseURL, token); err != nil {
		return s.handleNetError(name, "bring-to-front", err), false
	}
	s.linef("fixed %s (brought app to front for rtsp)", name)
	return "changed", true
}

func (s *Syncer) renderUnmanagedNonDefault(snapshots []tabletSnapshot, targets []config.Tablet, healthByTablet map[string]*kiosk.HealthInfo) {
	if len(snapshots) == 0 {
		return
	}
	desiredByTablet := make(map[string]map[string]any, len(targets))
	for _, t := range targets {
		desiredByTablet[t.Name] = s.desiredSettings(t, healthByTablet[t.Name])
	}

	unmanagedByTablet := make(map[string]map[string]kiosk.SettingDefinition, len(snapshots))
	for _, snap := range snapshots {
		desired := desiredByTablet[snap.name]
		entries := make(map[string]kiosk.SettingDefinition)
		for _, d := range snap.defs {
			if !isNonDefault(d) {
				continue
			}
			if _, managed := desired[d.Key]; managed {
				continue
			}
			if isIgnored(d.Key, s.cfg.Ignore) {
				continue
			}
			entries[d.Key] = d
		}
		unmanagedByTablet[snap.name] = entries
	}

	shared := make(map[string]any)
	first := snapshots[0].name
	for k, d := range unmanagedByTablet[first] {
		if d.PerDevice {
			continue
		}
		firstVal := settingExportValue(d)
		allMatch := true
		for _, snap := range snapshots[1:] {
			other, ok := unmanagedByTablet[snap.name][k]
			if !ok || other.PerDevice || !ValuesEqual(firstVal, settingExportValue(other)) {
				allMatch = false
				break
			}
		}
		if allMatch {
			shared[k] = firstVal
		}
	}

	type tabletDrift struct {
		Name     string         `yaml:"name"`
		Settings map[string]any `yaml:"settings"`
	}
	var tablets []tabletDrift
	for _, snap := range snapshots {
		perTablet := make(map[string]any)
		for k, d := range unmanagedByTablet[snap.name] {
			if _, ok := shared[k]; ok {
				continue
			}
			perTablet[k] = settingExportValue(d)
		}
		if len(perTablet) > 0 {
			tablets = append(tablets, tabletDrift{Name: snap.name, Settings: perTablet})
		}
	}

	if len(shared) == 0 && len(tablets) == 0 {
		return
	}
	payload := struct {
		Shared  map[string]any `yaml:"shared,omitempty"`
		Tablets []tabletDrift  `yaml:"tablets,omitempty"`
	}{
		Shared:  shared,
		Tablets: tablets,
	}
	if raw, err := yaml.Marshal(&payload); err == nil {
		s.writeLine("# Unmanaged non-default settings (copy into config.yaml to adopt):")
		s.writeLine("%s", strings.TrimRight(string(raw), "\n"))
	}
}

func (s *Syncer) handleNetError(name, op string, err error) string {
	if uerr, ok := errors.AsType[*kiosk.UnreachableError](err); ok {
		slog.Warn("tablet unreachable", "tablet", name, "op", op, "err", uerr)
		s.linef("skip  %s (unreachable during %s)", name, op)
		return "unreachable"
	}
	slog.Error("tablet sync failed", "tablet", name, "op", op, "err", err)
	s.linef("err   %s (%s): %v", name, op, err)
	return "failed"
}

func (s *Syncer) mergeDefaults(desired map[string]any, defs []kiosk.SettingDefinition) {
	for _, d := range defs {
		if d.Hidden || d.Secret || d.PerDevice || d.Default == nil {
			continue
		}
		if _, managed := desired[d.Key]; managed {
			continue
		}
		if isIgnored(d.Key, s.cfg.Ignore) {
			continue
		}
		desired[d.Key] = d.Default
	}
}

func isIgnored(key string, patterns []string) bool {
	for _, p := range patterns {
		if matched, err := path.Match(p, key); err == nil && matched {
			return true
		}
	}
	return false
}

func (s *Syncer) desiredSettings(tablet config.Tablet, health *kiosk.HealthInfo) map[string]any {
	out := make(map[string]any, len(s.cfg.Shared)+len(tablet.Settings))
	maps.Copy(out, s.cfg.Shared)
	if health != nil {
		for _, rule := range s.cfg.Rules {
			if ruleMatches(rule.When, health.Screen) {
				maps.Copy(out, rule.Settings)
			}
		}
	}
	maps.Copy(out, tablet.Settings)
	return out
}

func ruleMatches(m config.RuleMatch, screen kiosk.ScreenInfo) bool {
	if screen.Density <= 0 || screen.Width <= 0 || screen.Height <= 0 {
		return false
	}
	if m.MaxWidthDP > 0 && float64(screen.Width)/screen.Density > m.MaxWidthDP {
		return false
	}
	if m.MaxHeightDP > 0 && float64(screen.Height)/screen.Density > m.MaxHeightDP {
		return false
	}
	return true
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
		s.writeLine("      %s: %s -> %s", k, FormatValue(k, current[k]), FormatValue(k, patch[k]))
	}
}

func (s *Syncer) writeLine(format string, args ...any) {
	if _, err := fmt.Fprintf(s.out, format+"\n", args...); err != nil {
		slog.Debug("write output line failed", "err", err)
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
