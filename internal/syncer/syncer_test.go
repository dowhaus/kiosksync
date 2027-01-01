package syncer_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"math"
	"strings"
	"testing"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
	"github.com/dowhaus/kiosksync/internal/syncer"
)

type mockClient struct {
	loginFn        func(context.Context, string, string) (string, error)
	healthFn       func(context.Context, string) (kiosk.HealthInfo, error)
	infoFn         func(context.Context, string, string) (kiosk.DeviceInfo, error)
	rtspStatusFn   func(context.Context, string, string) (kiosk.RtspStatus, error)
	bringToFrontFn func(context.Context, string, string) error
	restartFn      func(context.Context, string, string) error
	listFn         func(context.Context, string, string) ([]kiosk.SettingDefinition, error)
	exportFn       func(context.Context, string, string) (map[string]any, error)
	patchFn        func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error)
}

func (m *mockClient) GetInfo(ctx context.Context, baseURL, tok string) (kiosk.DeviceInfo, error) {
	if m.infoFn != nil {
		return m.infoFn(ctx, baseURL, tok)
	}
	return kiosk.DeviceInfo{}, nil
}

func (m *mockClient) RestartApp(ctx context.Context, baseURL, tok string) error {
	if m.restartFn != nil {
		return m.restartFn(ctx, baseURL, tok)
	}
	return nil
}

func (m *mockClient) BringToFront(ctx context.Context, baseURL, tok string) error {
	if m.bringToFrontFn != nil {
		return m.bringToFrontFn(ctx, baseURL, tok)
	}
	return nil
}

func (m *mockClient) GetRtspStatus(ctx context.Context, baseURL, tok string) (kiosk.RtspStatus, error) {
	if m.rtspStatusFn != nil {
		return m.rtspStatusFn(ctx, baseURL, tok)
	}
	return kiosk.RtspStatus{Listening: true}, nil
}

func (m *mockClient) GetHealth(ctx context.Context, baseURL string) (kiosk.HealthInfo, error) {
	if m.healthFn != nil {
		return m.healthFn(ctx, baseURL)
	}
	return kiosk.HealthInfo{}, nil
}

func (m *mockClient) Login(ctx context.Context, baseURL, pw string) (string, error) {
	if m.loginFn != nil {
		return m.loginFn(ctx, baseURL, pw)
	}
	return "tok", nil
}

func (m *mockClient) ListSettings(ctx context.Context, baseURL, tok string) ([]kiosk.SettingDefinition, error) {
	if m.listFn != nil {
		return m.listFn(ctx, baseURL, tok)
	}
	return nil, nil
}

func (m *mockClient) ExportSettings(ctx context.Context, baseURL, tok string) (map[string]any, error) {
	if m.exportFn != nil {
		return m.exportFn(ctx, baseURL, tok)
	}
	return map[string]any{}, nil
}

func (m *mockClient) PatchSettings(ctx context.Context, baseURL, tok string, patch map[string]any) (kiosk.PatchResult, error) {
	if m.patchFn != nil {
		return m.patchFn(ctx, baseURL, tok, patch)
	}
	return kiosk.PatchResult{OK: true}, nil
}

func testConfig() *config.Config {
	return &config.Config{
		Port:           2324,
		TimeoutSeconds: 5,
		Shared: map[string]any{
			"voice.wake_arbitration": true,
			"ha.token":               "secret-token",
		},
		Tablets: []config.Tablet{
			{
				Name: "T1",
				Host: "192.168.80.10",
				Settings: map[string]any{
					"browser.zoom": 0.75,
				},
			},
		},
	}
}

func runSummary(t *testing.T) *apprun.Summary {
	t.Helper()
	var sum *apprun.Summary
	app := apprun.NewCLI(func(c *apprun.Cmd) func() error {
		sum = c.AddSummary("kiosksync")
		return func() error { return nil }
	}, "kiosksync", "")
	_ = app.RunArgs(context.Background(), nil)
	return sum
}

func TestNewValidation(t *testing.T) {
	if _, err := syncer.New(nil, testConfig()); err == nil {
		t.Fatal("expected nil client error")
	}
	if _, err := syncer.New(&mockClient{}, nil); err == nil {
		t.Fatal("expected nil cfg error")
	}
}

func TestRulesMatchAndPrecedence(t *testing.T) {
	patched := make(map[string]map[string]any)
	healthCalls := 0
	client := &mockClient{
		healthFn: func(_ context.Context, baseURL string) (kiosk.HealthInfo, error) {
			healthCalls++
			switch baseURL {
			case "http://small:2324", "http://override:2324":
				return kiosk.HealthInfo{Screen: kiosk.ScreenInfo{Width: 1024, Height: 600, Density: 1.25}}, nil
			default:
				return kiosk.HealthInfo{Screen: kiosk.ScreenInfo{Width: 1920, Height: 1200, Density: 1.5}}, nil
			}
		},
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{"browser.start_url": "old"}, nil
		},
		patchFn: func(_ context.Context, baseURL, _ string, patch map[string]any) (kiosk.PatchResult, error) {
			patched[baseURL] = maps.Clone(patch)
			return kiosk.PatchResult{OK: true}, nil
		},
	}

	cfg := &config.Config{
		Port:           2324,
		TimeoutSeconds: 5,
		Shared:         map[string]any{"browser.start_url": "https://ha/home"},
		Rules: []config.Rule{
			{
				When:     config.RuleMatch{MaxWidthDP: 1000},
				Settings: map[string]any{"browser.start_url": "https://ha/mini"},
			},
		},
		Tablets: []config.Tablet{
			{Name: "small", Host: "small"},
			{Name: "large", Host: "large"},
			{Name: "override", Host: "override", Settings: map[string]any{"browser.start_url": "https://ha/custom"}},
		},
	}

	s, err := syncer.New(client, cfg,
		syncer.WithUpdate(true),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if healthCalls != 3 {
		t.Fatalf("expected 3 health calls, got %d", healthCalls)
	}
	if got := patched["http://small:2324"]["browser.start_url"]; got != "https://ha/mini" {
		t.Fatalf("small: got %v, want mini", got)
	}
	if got := patched["http://large:2324"]["browser.start_url"]; got != "https://ha/home" {
		t.Fatalf("large: got %v, want home", got)
	}
	if got := patched["http://override:2324"]["browser.start_url"]; got != "https://ha/custom" {
		t.Fatalf("override: got %v, want custom", got)
	}
}

func TestNoRulesSkipsHealthCheck(t *testing.T) {
	healthCalls := 0
	client := &mockClient{
		healthFn: func(context.Context, string) (kiosk.HealthInfo, error) {
			healthCalls++
			return kiosk.HealthInfo{}, errors.New("should not be called")
		},
	}
	s, err := syncer.New(client, testConfig(),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if healthCalls != 0 {
		t.Fatalf("expected 0 health calls when no rules configured, got %d", healthCalls)
	}
}

func TestRulesEdgeCasesAndExportUnmanaged(t *testing.T) {
	healthErr := errors.New("health boom")
	client := &mockClient{
		healthFn: func(_ context.Context, baseURL string) (kiosk.HealthInfo, error) {
			switch baseURL {
			case "http://err:2324":
				return kiosk.HealthInfo{}, healthErr
			case "http://nodensity:2324":
				return kiosk.HealthInfo{Screen: kiosk.ScreenInfo{Width: 1024, Height: 600, Density: 0}}, nil
			case "http://tall:2324":
				return kiosk.HealthInfo{Screen: kiosk.ScreenInfo{Width: 800, Height: 1200, Density: 1.0}}, nil
			default:
				return kiosk.HealthInfo{Screen: kiosk.ScreenInfo{Width: 1024, Height: 600, Density: 1.25}}, nil
			}
		},
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{"browser.start_url": "mini", "other": true}, nil
		},
	}

	cfg := &config.Config{
		Port:           2324,
		TimeoutSeconds: 5,
		Rules: []config.Rule{
			{
				When:     config.RuleMatch{MaxHeightDP: 600},
				Settings: map[string]any{"browser.start_url": "mini"},
			},
		},
		Tablets: []config.Tablet{
			{Name: "err", Host: "err"},
			{Name: "nodensity", Host: "nodensity"},
			{Name: "tall", Host: "tall"},
			{Name: "small", Host: "small"},
		},
	}

	s, err := syncer.New(client, cfg,
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(context.Background()); err == nil {
		t.Fatal("expected failure when health check returns non-unreachable error")
	}

	// Export with Unmanaged strips rule-managed key on matching tablet.
	out, err := s.Export(context.Background(), "small", syncer.ExportOptions{Unmanaged: true})
	if err != nil {
		t.Fatalf("Export unmanaged small: %v", err)
	}
	if strings.Contains(out, "browser.start_url") || !strings.Contains(out, "other") {
		t.Fatalf("expected browser.start_url removed and other kept, got:\n%s", out)
	}

	// Export with Unmanaged propagates GetHealth error.
	if _, err := s.Export(context.Background(), "err", syncer.ExportOptions{Unmanaged: true}); err == nil || !strings.Contains(err.Error(), "health boom") {
		t.Fatalf("expected health boom error, got %v", err)
	}
}

func TestRunDryRunApplyAndNoDrift(t *testing.T) {
	live := map[string]any{
		"voice.wake_arbitration": false,
		"ha.token":               "old-token",
		"browser.zoom":           0.75,
	}
	var patches []map[string]any
	mc := &mockClient{
		exportFn: func(context.Context, string, string) (map[string]any, error) { return live, nil },
		patchFn: func(_ context.Context, _ string, _ string, p map[string]any) (kiosk.PatchResult, error) {
			patches = append(patches, p)
			maps.Copy(live, p)
			return kiosk.PatchResult{OK: true}, nil
		},
	}

	var out bytes.Buffer
	sum := runSummary(t)
	s, err := syncer.New(mc, testConfig(),
		syncer.WithDiff(true),
		syncer.WithOutput(&out),
		syncer.WithSummary(sum),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Run(context.Background()); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if len(patches) != 0 {
		t.Fatalf("expected no patches in dry-run, got %v", patches)
	}
	if !strings.Contains(out.String(), "[redacted]") {
		t.Fatalf("expected redacted token diff in output:\n%s", out.String())
	}

	// Update mode applies changes, then second run is a no-op.
	s2, _ := syncer.New(mc, testConfig(),
		syncer.WithUpdate(true),
		syncer.WithSummary(runSummary(t)),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := s2.Run(context.Background()); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if len(patches) != 1 || len(patches[0]) != 2 {
		t.Fatalf("expected 1 patch with 2 keys, got %v", patches)
	}
	if err := s2.Run(context.Background()); err != nil {
		t.Fatalf("no-op run failed: %v", err)
	}
}

func TestRunErrorsAndFiltering(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig()

	// Unknown tablet filter.
	sUnknown, _ := syncer.New(&mockClient{}, cfg, syncer.WithTablet("missing"))
	if err := sUnknown.Run(ctx); err == nil {
		t.Fatal("expected unknown tablet error")
	}

	// Known tablet filter with 0 managed settings.
	emptyCfg := &config.Config{
		Port:           2324,
		TimeoutSeconds: 5,
		Tablets:        []config.Tablet{{Name: "T0", Host: "1.2.3.4"}},
	}
	sEmpty, _ := syncer.New(&mockClient{}, emptyCfg, syncer.WithTablet("T0"))
	if err := sEmpty.Run(ctx); err != nil {
		t.Fatalf("0-setting tablet failed: %v", err)
	}

	// Missing password fails.
	sNoPW, _ := syncer.New(&mockClient{}, cfg)
	if err := sNoPW.Run(ctx); err == nil {
		t.Fatal("expected missing password failure")
	}

	// Unreachable tablet is tolerated unless strict.
	unreachClient := &mockClient{
		loginFn: func(context.Context, string, string) (string, error) {
			return "", &kiosk.UnreachableError{Err: errors.New("refused")}
		},
	}
	sBestEffort, _ := syncer.New(unreachClient, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if err := sBestEffort.Run(ctx); err != nil {
		t.Fatalf("expected best-effort skip, got %v", err)
	}
	sStrict, _ := syncer.New(unreachClient, cfg, syncer.WithStrict(true), syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if err := sStrict.Run(ctx); err == nil {
		t.Fatal("expected strict unreachable failure")
	}

	// Non-network login/export/patch errors fail.
	for _, tc := range []struct {
		name string
		mc   *mockClient
	}{
		{"login err", &mockClient{loginFn: func(context.Context, string, string) (string, error) { return "", errors.New("401") }}},
		{"export err", &mockClient{exportFn: func(context.Context, string, string) (map[string]any, error) { return nil, errors.New("500") }}},
		{"patch err", &mockClient{patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
			return kiosk.PatchResult{}, errors.New("500")
		}}},
		{"patch rejected", &mockClient{patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
			return kiosk.PatchResult{OK: false, Rejected: []string{"ha.token"}, Errors: map[string]string{"ha.token": "bad"}}, nil
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc, _ := syncer.New(tc.mc, cfg, syncer.WithUpdate(true), syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
			if err := sc.Run(ctx); err == nil {
				t.Fatalf("expected failure for %s", tc.name)
			}
		})
	}
}

func TestExportAndValueComparison(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig()
	mc := &mockClient{
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{"ha.token": "secret", "browser.zoom": 0.75}, nil
		},
	}

	s, _ := syncer.New(mc, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	redacted, err := s.Export(ctx, "T1", syncer.ExportOptions{})
	if err != nil || !strings.Contains(redacted, `"[redacted]"`) {
		t.Fatalf("expected redacted export, got=%q err=%v", redacted, err)
	}
	raw, err := s.Export(ctx, "T1", syncer.ExportOptions{IncludeSecrets: true})
	if err != nil || !strings.Contains(raw, `"secret"`) {
		t.Fatalf("expected unredacted export, got=%q err=%v", raw, err)
	}

	if _, err := s.Export(ctx, "missing", syncer.ExportOptions{}); err == nil {
		t.Fatal("expected unknown tablet error")
	}
	sNoPW, _ := syncer.New(mc, cfg)
	if _, err := sNoPW.Export(ctx, "T1", syncer.ExportOptions{}); err == nil {
		t.Fatal("expected missing password error")
	}
	sLoginErr, _ := syncer.New(&mockClient{loginFn: func(context.Context, string, string) (string, error) { return "", errors.New("fail") }}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sLoginErr.Export(ctx, "T1", syncer.ExportOptions{}); err == nil {
		t.Fatal("expected login error")
	}
	sExportErr, _ := syncer.New(&mockClient{exportFn: func(context.Context, string, string) (map[string]any, error) { return nil, errors.New("fail") }}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sExportErr.Export(ctx, "T1", syncer.ExportOptions{}); err == nil {
		t.Fatal("expected export error")
	}
	sMarshalErr, _ := syncer.New(&mockClient{exportFn: func(context.Context, string, string) (map[string]any, error) {
		return map[string]any{"bad": math.NaN()}, nil
	}}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sMarshalErr.Export(ctx, "T1", syncer.ExportOptions{IncludeSecrets: true}); err == nil {
		t.Fatal("expected marshal error")
	}

	if syncer.ValuesEqual(true, 1) || syncer.ValuesEqual(1, true) || !syncer.ValuesEqual(int64(2), 2.0) || !syncer.ValuesEqual(2, 2.0) || !syncer.ValuesEqual("a", "a") {
		t.Fatal("ValuesEqual check failed")
	}
	if syncer.FormatValue("bad", math.NaN()) != "NaN" {
		t.Fatal("expected NaN fallback format")
	}
}

func TestNonDefaultExportAndDiff(t *testing.T) {
	ctx := context.Background()
	defsByHost := map[string][]kiosk.SettingDefinition{
		"http://192.168.80.10:2324": {
			{Key: "voice.wake_arbitration", Default: false, Value: true},
			{Key: "screensaver.mode", Default: "off", Value: "clock"},
			{Key: "screensaver.brightness", Default: 0.5, Value: 0.5},
			{Key: "display.brightness", Default: 0.8, Value: 0.4},
			{Key: "device.name", Default: "", Value: "T1", PerDevice: true},
			{Key: "ha.secret_extra", Default: nil, Value: "__set__", Secret: true},
			{Key: "secret.unset", Default: nil, Value: "", Secret: true},
			{Key: "internal.flag", Default: false, Value: true, Hidden: true},
		},
		"http://192.168.80.11:2324": {
			{Key: "voice.wake_arbitration", Default: false, Value: true},
			{Key: "screensaver.mode", Default: "off", Value: "clock"},
			{Key: "display.brightness", Default: 0.8, Value: 0.9},
			{Key: "device.name", Default: "", Value: "T2", PerDevice: true},
			{Key: "ha.secret_extra", Default: nil, Value: "__set__", Secret: true},
		},
	}

	mc := &mockClient{
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{
				"voice.wake_arbitration": true,
				"ha.token":               "secret-token",
				"browser.zoom":           0.75,
			}, nil
		},
		listFn: func(_ context.Context, baseURL, _ string) ([]kiosk.SettingDefinition, error) {
			return defsByHost[baseURL], nil
		},
	}

	cfg := testConfig()
	cfg.Tablets = append(cfg.Tablets, config.Tablet{Name: "T2", Host: "192.168.80.11"})

	// Export --non-default --unmanaged --yaml excludes defaults, hidden, unset secrets, and managed keys.
	s, _ := syncer.New(mc, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	ymlOut, err := s.Export(ctx, "T1", syncer.ExportOptions{NonDefault: true, Unmanaged: true, YAML: true})
	if err != nil {
		t.Fatalf("Export NonDefault YAML failed: %v", err)
	}
	if strings.Contains(ymlOut, "voice.wake_arbitration") || strings.Contains(ymlOut, "screensaver.brightness") || strings.Contains(ymlOut, "internal.flag") || strings.Contains(ymlOut, "secret.unset") {
		t.Fatalf("unexpected managed/default/hidden key in output:\n%s", ymlOut)
	}
	if !strings.Contains(ymlOut, "screensaver.mode: clock") || !strings.Contains(ymlOut, `ha.secret_extra: '[redacted]'`) {
		t.Fatalf("expected non-default keys in YAML output:\n%s", ymlOut)
	}

	// NonDefault export ListSettings failure surfaces error.
	sListErr, _ := syncer.New(&mockClient{listFn: func(context.Context, string, string) ([]kiosk.SettingDefinition, error) {
		return nil, errors.New("list fail")
	}}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sListErr.Export(ctx, "T1", syncer.ExportOptions{NonDefault: true}); err == nil {
		t.Fatal("expected ListSettings error from Export")
	}

	// Run with WithDiff(true) groups shared vs per-tablet unmanaged non-default settings.
	var diffOut bytes.Buffer
	sDiff, _ := syncer.New(mc, cfg,
		syncer.WithDiff(true),
		syncer.WithOutput(&diffOut),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := sDiff.Run(ctx); err != nil {
		t.Fatalf("Run --diff failed: %v", err)
	}
	diffStr := diffOut.String()
	if !strings.Contains(diffStr, "# Unmanaged non-default settings") || !strings.Contains(diffStr, "screensaver.mode: clock") || !strings.Contains(diffStr, "device.name: T1") || !strings.Contains(diffStr, "display.brightness: 0.9") {
		t.Fatalf("unexpected diff output:\n%s", diffStr)
	}

	// Empty diff when all settings are default/managed produces no unmanaged YAML section.
	var allDefaultOut bytes.Buffer
	sAllDefault, _ := syncer.New(
		&mockClient{
			exportFn: mc.exportFn,
			listFn: func(context.Context, string, string) ([]kiosk.SettingDefinition, error) {
				return []kiosk.SettingDefinition{{Key: "screensaver.mode", Default: "off", Value: "off"}}, nil
			},
		},
		testConfig(),
		syncer.WithDiff(true),
		syncer.WithOutput(&allDefaultOut),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := sAllDefault.Run(ctx); err != nil {
		t.Fatalf("all-default Run failed: %v", err)
	}
	if strings.Contains(allDefaultOut.String(), "Unmanaged") {
		t.Fatalf("expected no unmanaged section, got:\n%s", allDefaultOut.String())
	}

	// Run ListSettings error fails run cleanly.
	sRunListErr, _ := syncer.New(
		&mockClient{
			exportFn: mc.exportFn,
			listFn: func(context.Context, string, string) ([]kiosk.SettingDefinition, error) {
				return nil, errors.New("list fail")
			},
		},
		testConfig(),
		syncer.WithDiff(true),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := sRunListErr.Run(ctx); err == nil {
		t.Fatal("expected Run error when ListSettings fails")
	}

	// Failing output writer exercises writeLine error logging.
	sOutErr, _ := syncer.New(
		mc,
		&config.Config{Port: 2324, TimeoutSeconds: 5, Tablets: []config.Tablet{{Name: "T1", Host: "192.168.80.10"}}},
		syncer.WithDiff(true),
		syncer.WithOutput(errWriter{}),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := sOutErr.Run(ctx); err != nil {
		t.Fatalf("unexpected error with failing output writer: %v", err)
	}

	// Managed key in cfg.Shared colliding across tablets checks inShared branch in renderUnmanagedNonDefault.
	sharedOnlyCfg := testConfig()
	sharedOnlyCfg.Shared["extra.key"] = 1
	sSharedBranch, _ := syncer.New(
		&mockClient{
			exportFn: mc.exportFn,
			listFn: func(_ context.Context, url, _ string) ([]kiosk.SettingDefinition, error) {
				return []kiosk.SettingDefinition{{Key: "extra.key", Default: 0, Value: 1}}, nil
			},
		},
		sharedOnlyCfg,
		syncer.WithDiff(true),
		syncer.WithOutput(new(bytes.Buffer)),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err := sSharedBranch.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write boom") }

func TestSettingResolver(t *testing.T) {
	cfg := &config.Config{
		Port:   2324,
		Shared: map[string]any{"ha.token": "${HA_TOKEN}"},
		Tablets: []config.Tablet{
			{Name: "T1", Host: "192.168.1.10"},
		},
	}

	var patched map[string]any
	fake := &mockClient{
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{"ha.token": "old"}, nil
		},
		patchFn: func(_ context.Context, _, _ string, p map[string]any) (kiosk.PatchResult, error) {
			patched = p
			return kiosk.PatchResult{OK: true}, nil
		},
	}
	s, err := syncer.New(
		fake,
		cfg,
		syncer.WithUpdate(true),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
		syncer.WithSettingResolver(func(v any) (any, error) {
			if v == "${HA_TOKEN}" {
				return "new-secret", nil
			}
			return v, nil
		}),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if patched["ha.token"] != "new-secret" {
		t.Fatalf("patched[ha.token] = %v, want new-secret", patched["ha.token"])
	}

	sErr, err := syncer.New(
		fake,
		cfg,
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
		syncer.WithSettingResolver(func(any) (any, error) {
			return nil, errors.New("missing env var HA_TOKEN")
		}),
	)
	if err != nil {
		t.Fatalf("New error syncer: %v", err)
	}
	if err := sErr.Run(t.Context()); err == nil {
		t.Fatal("expected error when setting resolver fails")
	}
}

func TestSyncManageDefaultsAndIgnore(t *testing.T) {
	cfg := &config.Config{
		Port:           2324,
		ManageDefaults: true,
		Ignore:         []string{"fleet.*", "screen.default_brightness"},
		Shared:         map[string]any{"voice.ha_wake_word": "Hey Jarvis"},
		Tablets:        []config.Tablet{{Name: "t1", Host: "10.0.0.1"}},
	}
	var patched map[string]any
	fake := &mockClient{
		listFn: func(context.Context, string, string) ([]kiosk.SettingDefinition, error) {
			return []kiosk.SettingDefinition{
				{Key: "voice.ha_wake_word", Value: "Hey Jarvis", Default: "Okay Nabu"},
				{Key: "alarms.clock_24h", Value: true, Default: false},
				{Key: "fleet.id", Value: "abc", Default: ""},
				{Key: "screen.default_brightness", Value: 0.8, Default: 0.5},
				{Key: "internal.hidden", Value: true, Default: false, Hidden: true},
				{Key: "ha.token", Value: "sec", Default: "", Secret: true},
				{Key: "device.name", Value: "t1", Default: "", PerDevice: true},
				{Key: "meta.nodefault", Value: "x", Default: nil},
			}, nil
		},
		exportFn: func(context.Context, string, string) (map[string]any, error) {
			return map[string]any{
				"voice.ha_wake_word":        "Hey Jarvis",
				"alarms.clock_24h":          true,
				"fleet.id":                  "abc",
				"screen.default_brightness": 0.8,
			}, nil
		},
		patchFn: func(_ context.Context, _ string, _ string, settings map[string]any) (kiosk.PatchResult, error) {
			patched = settings
			return kiosk.PatchResult{OK: true}, nil
		},
	}

	var out bytes.Buffer
	s, err := syncer.New(
		fake,
		cfg,
		syncer.WithUpdate(true),
		syncer.WithDiff(true),
		syncer.WithOutput(&out),
		syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Run(t.Context()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(patched) != 1 || patched["alarms.clock_24h"] != false {
		t.Fatalf("patched = %v, want only alarms.clock_24h=false", patched)
	}
	if strings.Contains(out.String(), "fleet.id") || strings.Contains(out.String(), "screen.default_brightness") {
		t.Fatalf("ignored keys appeared in output:\n%s", out.String())
	}
}

func TestSyncerRtspListenerRestart(t *testing.T) {
	rtspCfg := func() *config.Config {
		return &config.Config{
			Port:           2324,
			TimeoutSeconds: 5,
			Shared: map[string]any{
				"camera.enabled":      true,
				"camera.rtsp.enabled": true,
			},
			Tablets: []config.Tablet{{Name: "T1", Host: "192.168.80.10"}},
		}
	}
	pw := func(config.Tablet) string { return "pw" }
	inSyncExport := func(context.Context, string, string) (map[string]any, error) {
		return map[string]any{"camera.enabled": true, "camera.rtsp.enabled": true}, nil
	}

	t.Run("already listening is a no-op", func(t *testing.T) {
		var patches int
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{Listening: true}, nil
			},
			patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
				patches++
				return kiosk.PatchResult{OK: true}, nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if patches != 0 {
			t.Fatalf("patches = %d, want 0", patches)
		}
	})

	t.Run("stopped in dry-run reports drift without patching", func(t *testing.T) {
		var out bytes.Buffer
		var patches int
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{Listening: false}, nil
			},
			patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
				patches++
				return kiosk.PatchResult{OK: true}, nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithDiff(true), syncer.WithOutput(&out), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if patches != 0 {
			t.Fatalf("patches = %d, want 0", patches)
		}
		if !strings.Contains(out.String(), "rtsp.listening: false -> true") {
			t.Fatalf("missing rtsp drift output:\n%s", out.String())
		}
	})

	t.Run("stopped with existing drift keeps drift status in dry-run", func(t *testing.T) {
		fake := &mockClient{
			exportFn: func(context.Context, string, string) (map[string]any, error) {
				return map[string]any{"camera.enabled": true, "camera.rtsp.enabled": false}, nil
			},
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{Listening: false}, nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})

	t.Run("stopped in update mode toggles false then true", func(t *testing.T) {
		var calls []any
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{Listening: false}, nil
			},
			patchFn: func(_ context.Context, _ string, _ string, p map[string]any) (kiosk.PatchResult, error) {
				calls = append(calls, p["camera.rtsp.enabled"])
				return kiosk.PatchResult{OK: true}, nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(calls) != 2 || calls[0] != false || calls[1] != true {
			t.Fatalf("calls = %v, want [false true]", calls)
		}
	})

	t.Run("detached activity in dry-run reports drift without bringing to front", func(t *testing.T) {
		var out bytes.Buffer
		var brought int
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{}, kiosk.ErrActivityDetached
			},
			bringToFrontFn: func(context.Context, string, string) error {
				brought++
				return nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithDiff(true), syncer.WithOutput(&out), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if brought != 0 {
			t.Fatalf("expected 0 bringToFront calls in dry-run, got %d", brought)
		}
		if !strings.Contains(out.String(), "bringToFront for rtsp") {
			t.Fatalf("unexpected dry-run output:\n%s", out.String())
		}
	})

	t.Run("detached activity with existing drift keeps drift status in dry-run", func(t *testing.T) {
		fake := &mockClient{
			exportFn: func(context.Context, string, string) (map[string]any, error) {
				return map[string]any{"camera.enabled": true, "camera.rtsp.enabled": false}, nil
			},
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{}, kiosk.ErrActivityDetached
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})

	t.Run("detached activity in update mode brings app to front", func(t *testing.T) {
		var brought int
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{}, kiosk.ErrActivityDetached
			},
			bringToFrontFn: func(context.Context, string, string) error {
				brought++
				return nil
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if brought != 1 {
			t.Fatalf("expected 1 bringToFront call, got %d", brought)
		}
	})

	t.Run("detached activity handles bringToFront error", func(t *testing.T) {
		fake := &mockClient{
			exportFn: inSyncExport,
			rtspStatusFn: func(context.Context, string, string) (kiosk.RtspStatus, error) {
				return kiosk.RtspStatus{}, kiosk.ErrActivityDetached
			},
			bringToFrontFn: func(context.Context, string, string) error {
				return errors.New("boom")
			},
		}
		s, err := syncer.New(fake, rtspCfg(), syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := s.Run(t.Context()); err == nil {
			t.Fatal("expected error when bringToFront fails")
		}
	})

	t.Run("handles status, patch, and rejection errors", func(t *testing.T) {
		cases := []struct {
			name    string
			status  func(context.Context, string, string) (kiosk.RtspStatus, error)
			patchFn func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error)
		}{
			{
				name: "status error",
				status: func(context.Context, string, string) (kiosk.RtspStatus, error) {
					return kiosk.RtspStatus{}, errors.New("boom")
				},
			},
			{
				name: "patch error",
				status: func(context.Context, string, string) (kiosk.RtspStatus, error) {
					return kiosk.RtspStatus{Listening: false}, nil
				},
				patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
					return kiosk.PatchResult{}, errors.New("boom")
				},
			},
			{
				name: "patch rejected",
				status: func(context.Context, string, string) (kiosk.RtspStatus, error) {
					return kiosk.RtspStatus{Listening: false}, nil
				},
				patchFn: func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error) {
					return kiosk.PatchResult{OK: false, Rejected: []string{"camera.rtsp.enabled"}}, nil
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := &mockClient{exportFn: inSyncExport, rtspStatusFn: tc.status, patchFn: tc.patchFn}
				s, err := syncer.New(fake, rtspCfg(), syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				if err := s.Run(t.Context()); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}

func TestInfoAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := &config.Config{
		Port: 2324,
		Tablets: []config.Tablet{
			{Name: "T1", Host: "t1.local"},
			{Name: "T2", Host: "t2.local"},
			{Name: "T3", Host: "t3.local"},
			{Name: "T4", Host: "t4.local"},
		},
	}
	pw := func(tab config.Tablet) string {
		if tab.Name == "T2" {
			return ""
		}
		return "secret"
	}

	// Info covers success, missing password, unreachable, login error, info error
	fcInfo := &mockClient{
		loginFn: func(_ context.Context, base, _ string) (string, error) {
			if strings.Contains(base, "t3") {
				return "", &kiosk.UnreachableError{Err: errors.New("timeout")}
			}
			if strings.Contains(base, "t4") {
				return "", errors.New("401")
			}
			return "tok", nil
		},
		infoFn: func(context.Context, string, string) (kiosk.DeviceInfo, error) {
			return kiosk.DeviceInfo{AppVersion: "2026.12.31", ScreenOn: true, CurrentURL: "https://ha/wall", Uptime: kiosk.UptimeInfo{App: 65432}}, nil
		},
	}
	sInfo, _ := syncer.New(fcInfo, cfg, syncer.WithPasswordLookup(pw))
	out, err := sInfo.Info(ctx)
	if err == nil || !strings.Contains(out, "T1") || !strings.Contains(out, "1m5s") || !strings.Contains(out, "unreachable") || !strings.Contains(out, "missing password") {
		t.Fatalf("unexpected info result: out=%q err=%v", out, err)
	}
	// Unknown tablet
	sBad, _ := syncer.New(fcInfo, cfg, syncer.WithTablet("NOPE"))
	if _, err := sBad.Info(ctx); err == nil {
		t.Fatal("expected unknown tablet error")
	}
	// GetInfo error
	sInfoErr, _ := syncer.New(&mockClient{infoFn: func(context.Context, string, string) (kiosk.DeviceInfo, error) {
		return kiosk.DeviceInfo{}, errors.New("boom")
	}}, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithPasswordLookup(pw))
	if _, err := sInfoErr.Info(ctx); err == nil {
		t.Fatal("expected GetInfo error")
	}
	// Strict unreachable
	sInfoStrict, _ := syncer.New(&mockClient{loginFn: func(context.Context, string, string) (string, error) {
		return "", &kiosk.UnreachableError{Err: errors.New("down")}
	}}, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithStrict(true), syncer.WithPasswordLookup(pw))
	if _, err := sInfoStrict.Info(ctx); err == nil {
		t.Fatal("expected strict unreachable error on Info")
	}
	// Happy Info
	sInfoOK, _ := syncer.New(fcInfo, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithPasswordLookup(pw))
	if _, err := sInfoOK.Info(ctx); err != nil {
		t.Fatalf("expected clean Info, got %v", err)
	}

	// Restart dry-run
	var restarted []string
	fcRst := &mockClient{
		loginFn: func(_ context.Context, base, _ string) (string, error) {
			if strings.Contains(base, "t3") {
				return "", &kiosk.UnreachableError{Err: errors.New("timeout")}
			}
			if strings.Contains(base, "t4") {
				return "", errors.New("401")
			}
			return "tok", nil
		},
		restartFn: func(_ context.Context, base, _ string) error {
			restarted = append(restarted, base)
			return nil
		},
	}
	sDry, _ := syncer.New(fcRst, cfg, syncer.WithPasswordLookup(pw))
	if err := sDry.Restart(ctx); err == nil || len(restarted) != 0 {
		t.Fatalf("expected missing password err and no restarts on dry-run, got err=%v restarted=%v", err, restarted)
	}
	if err := sBad.Restart(ctx); err == nil {
		t.Fatal("expected unknown tablet error on Restart")
	}
	// Restart update covering ok, missing password, unreachable, login err
	sUpd, _ := syncer.New(fcRst, cfg, syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
	if err := sUpd.Restart(ctx); err == nil || len(restarted) != 1 {
		t.Fatalf("expected failure and 1 restart, got err=%v restarted=%v", err, restarted)
	}
	// RestartApp error
	sRstErr, _ := syncer.New(&mockClient{restartFn: func(context.Context, string, string) error { return errors.New("busy") }}, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
	if err := sRstErr.Restart(ctx); err == nil {
		t.Fatal("expected RestartApp error")
	}
	// Strict unreachable
	sRstStrict, _ := syncer.New(&mockClient{loginFn: func(context.Context, string, string) (string, error) {
		return "", &kiosk.UnreachableError{Err: errors.New("down")}
	}}, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithUpdate(true), syncer.WithStrict(true), syncer.WithPasswordLookup(pw))
	if err := sRstStrict.Restart(ctx); err == nil {
		t.Fatal("expected strict unreachable error on Restart")
	}
	// Happy Restart
	sRstOK, _ := syncer.New(fcRst, &config.Config{Port: 2324, Tablets: []config.Tablet{{Name: "T1", Host: "t1"}}}, syncer.WithUpdate(true), syncer.WithPasswordLookup(pw))
	if err := sRstOK.Restart(ctx); err != nil {
		t.Fatalf("expected clean Restart, got %v", err)
	}
}
