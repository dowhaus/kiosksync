package kiosk_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dowhaus/kiosksync/internal/kiosk"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("read boom") }
func (errReadCloser) Close() error             { return nil }

func TestClientLifecycle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/login":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch body["password"] {
			case "good":
				_, _ = io.WriteString(w, `{"token":"tok-1"}`)
			case "empty":
				_, _ = io.WriteString(w, `{"token":""}`)
			case "badjson":
				_, _ = io.WriteString(w, `{`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			_, _ = io.WriteString(w, `{"name":"ReaganRoom1","model":"FOSSiBOT Q9","brand":"FOSSiBOT","screen":{"width":1024,"height":600,"density":1.25,"orientation":"landscape","rotation":270}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/settings":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"settings":[{"key":"browser.zoom","default":1.0,"value":0.75,"secret":false,"perDevice":false}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/config/export":
			switch r.Header.Get("Authorization") {
			case "Bearer tok-1":
				if r.URL.Query().Get("dashboards") != "0" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, `{"settings":{"browser.zoom":0.75,"sendspin.ma_token":"secret-tok","voice.wake_arbitration":true}}`)
			case "Bearer empty":
				_, _ = io.WriteString(w, `{}`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		case r.Method == http.MethodPatch && r.URL.Path == "/api/settings":
			_, _ = io.WriteString(w, `{"ok":true,"rejected":[],"errors":{}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"name":"T1","appVersion":"2026.12.31","screenOn":true,"headless":false,"screensaverActive":false,"currentUrl":"https://ha.example/wall","uptime":{"app":65000}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/commands/restartApp":
			switch r.Header.Get("Authorization") {
			case "Bearer tok-1":
				_, _ = io.WriteString(w, `{"ok":true}`)
			case "Bearer eof":
				hj, ok := w.(http.Hijacker)
				if ok {
					conn, _, _ := hj.Hijack()
					_ = conn.Close()
					return
				}
			case "Bearer fail":
				_, _ = io.WriteString(w, `{"ok":false,"error":"busy"}`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/commands/bringToFront":
			switch r.Header.Get("Authorization") {
			case "Bearer tok-1":
				_, _ = io.WriteString(w, `{"ok":true}`)
			case "Bearer fail":
				_, _ = io.WriteString(w, `{"ok":false,"error":"locked"}`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/commands/getRtspStatus":
			switch r.Header.Get("Authorization") {
			case "Bearer tok-1":
				_, _ = io.WriteString(w, `{"ok":true,"data":{"listening":true,"error":""}}`)
			case "Bearer detached":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"ok":false,"error":"RTSP is unavailable while the Activity is detached."}`)
			case "Bearer fail":
				_, _ = io.WriteString(w, `{"ok":false,"error":"detached"}`)
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := kiosk.NewClient(kiosk.WithHTTPClient(srv.Client()))
	ctx := context.Background()

	tok, err := c.Login(ctx, srv.URL, "good")
	if err != nil || tok != "tok-1" {
		t.Fatalf("Login failed: tok=%q err=%v", tok, err)
	}
	if _, err := c.Login(ctx, srv.URL, "empty"); err == nil {
		t.Fatal("expected error for empty token")
	}
	if _, err := c.Login(ctx, srv.URL, "badjson"); err == nil {
		t.Fatal("expected decode error")
	}
	if _, err := c.Login(ctx, srv.URL, "wrong"); err == nil {
		t.Fatal("expected HTTP 401 error")
	}

	health, err := c.GetHealth(ctx, srv.URL)
	if err != nil || health.Screen.Width != 1024 || health.Screen.Height != 600 || health.Screen.Density != 1.25 {
		t.Fatalf("GetHealth: got=%+v err=%v", health, err)
	}
	if _, err := c.GetHealth(ctx, "http://[::1]:badport"); err == nil {
		t.Fatal("expected error for invalid health URL")
	}

	settings, err := c.ExportSettings(ctx, srv.URL, tok)
	if err != nil || settings["browser.zoom"] != 0.75 || settings["sendspin.ma_token"] != "secret-tok" {
		t.Fatalf("ExportSettings: got=%v err=%v", settings, err)
	}
	if _, err := c.ExportSettings(ctx, srv.URL, "empty"); err == nil {
		t.Fatal("expected error for missing settings in config export")
	}
	if _, err := c.ExportSettings(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error")
	}

	if err := c.RestartApp(ctx, srv.URL, tok); err != nil {
		t.Fatalf("RestartApp failed: %v", err)
	}
	if err := c.RestartApp(ctx, srv.URL, "eof"); err != nil {
		t.Fatalf("RestartApp expected EOF success, got %v", err)
	}
	if err := c.RestartApp(ctx, srv.URL, "fail"); err == nil {
		t.Fatal("expected error for restartApp ok=false")
	}
	if err := c.RestartApp(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error for restartApp")
	}
	info, err := c.GetInfo(ctx, srv.URL, tok)
	if err != nil || info.Name != "T1" || !info.ScreenOn || info.Uptime.App != 65000 {
		t.Fatalf("GetInfo: got=%+v err=%v", info, err)
	}
	if _, err := c.GetInfo(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error for GetInfo")
	}

	defs, err := c.ListSettings(ctx, srv.URL, tok)
	if err != nil || len(defs) != 1 || defs[0].Key != "browser.zoom" || defs[0].Default != 1.0 {
		t.Fatalf("ListSettings: got=%+v err=%v", defs, err)
	}
	if _, err := c.ListSettings(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error for ListSettings")
	}

	res, err := c.PatchSettings(ctx, srv.URL, tok, map[string]any{"browser.zoom": 0.9})
	if err != nil || !res.OK {
		t.Fatalf("PatchSettings: res=%+v err=%v", res, err)
	}

	if err := c.BringToFront(ctx, srv.URL, tok); err != nil {
		t.Fatalf("BringToFront failed: %v", err)
	}
	if err := c.BringToFront(ctx, srv.URL, "fail"); err == nil {
		t.Fatal("expected error for bringToFront ok=false")
	}
	if err := c.BringToFront(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error for bringToFront")
	}

	rtsp, err := c.GetRtspStatus(ctx, srv.URL, tok)
	if err != nil || !rtsp.Listening {
		t.Fatalf("GetRtspStatus: got=%+v err=%v", rtsp, err)
	}
	if _, err := c.GetRtspStatus(ctx, srv.URL, "detached"); !errors.Is(err, kiosk.ErrActivityDetached) {
		t.Fatalf("expected ErrActivityDetached, got %v", err)
	}
	if _, err := c.GetRtspStatus(ctx, srv.URL, "fail"); err == nil {
		t.Fatal("expected error when getRtspStatus ok=false")
	}
	if _, err := c.GetRtspStatus(ctx, srv.URL, "bad"); err == nil {
		t.Fatal("expected unauthorized error for GetRtspStatus")
	}
}

func TestClientTransportErrors(t *testing.T) {
	ctx := context.Background()

	// Unreachable server wraps UnreachableError.
	srv := httptest.NewServer(http.NewServeMux())
	closedURL := srv.URL
	srv.Close()

	c := kiosk.NewClient(nil)
	_, err := c.Login(ctx, closedURL, "pw")
	uerr, ok := errors.AsType[*kiosk.UnreachableError](err)
	if !ok || uerr.Error() == "" || uerr.Unwrap() == nil {
		t.Fatalf("expected UnreachableError, got %v", err)
	}

	// Bad URL fails NewRequestWithContext.
	if _, err := c.Login(ctx, "http://[::1]:badport", "pw"); err == nil {
		t.Fatal("expected request build error")
	}

	// Unmarshalable patch value fails json.Marshal.
	if _, err := c.PatchSettings(ctx, "http://127.0.0.1:2324", "tok", map[string]any{"bad": math.NaN()}); err == nil {
		t.Fatal("expected marshal error")
	}

	// Body read failure.
	badBodyClient := kiosk.NewClient(kiosk.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       errReadCloser{},
			}, nil
		}),
	}))
	if _, err := badBodyClient.ExportSettings(ctx, "http://127.0.0.1:2324", "tok"); err == nil || !strings.Contains(err.Error(), "read boom") {
		t.Fatalf("expected read boom error, got %v", err)
	}
}
