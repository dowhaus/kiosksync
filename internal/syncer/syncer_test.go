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
	loginFn  func(context.Context, string, string) (string, error)
	exportFn func(context.Context, string, string) (map[string]any, error)
	patchFn  func(context.Context, string, string, map[string]any) (kiosk.PatchResult, error)
}

func (m *mockClient) Login(ctx context.Context, baseURL, pw string) (string, error) {
	if m.loginFn != nil {
		return m.loginFn(ctx, baseURL, pw)
	}
	return "tok", nil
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
	redacted, err := s.Export(ctx, "T1", false)
	if err != nil || !strings.Contains(redacted, `"[redacted]"`) {
		t.Fatalf("expected redacted export, got=%q err=%v", redacted, err)
	}
	raw, err := s.Export(ctx, "T1", true)
	if err != nil || !strings.Contains(raw, `"secret"`) {
		t.Fatalf("expected unredacted export, got=%q err=%v", raw, err)
	}

	if _, err := s.Export(ctx, "missing", false); err == nil {
		t.Fatal("expected unknown tablet error")
	}
	sNoPW, _ := syncer.New(mc, cfg)
	if _, err := sNoPW.Export(ctx, "T1", false); err == nil {
		t.Fatal("expected missing password error")
	}
	sLoginErr, _ := syncer.New(&mockClient{loginFn: func(context.Context, string, string) (string, error) { return "", errors.New("fail") }}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sLoginErr.Export(ctx, "T1", false); err == nil {
		t.Fatal("expected login error")
	}
	sExportErr, _ := syncer.New(&mockClient{exportFn: func(context.Context, string, string) (map[string]any, error) { return nil, errors.New("fail") }}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sExportErr.Export(ctx, "T1", false); err == nil {
		t.Fatal("expected export error")
	}
	sMarshalErr, _ := syncer.New(&mockClient{exportFn: func(context.Context, string, string) (map[string]any, error) {
		return map[string]any{"bad": math.NaN()}, nil
	}}, cfg, syncer.WithPasswordLookup(func(config.Tablet) string { return "pw" }))
	if _, err := sMarshalErr.Export(ctx, "T1", true); err == nil {
		t.Fatal("expected marshal error")
	}

	if syncer.ValuesEqual(true, 1) || syncer.ValuesEqual(1, true) || !syncer.ValuesEqual(int64(2), 2.0) || !syncer.ValuesEqual(2, 2.0) || !syncer.ValuesEqual("a", "a") {
		t.Fatal("ValuesEqual check failed")
	}
	if syncer.FormatValue("bad", math.NaN()) != "NaN" {
		t.Fatal("expected NaN fallback format")
	}
}
