// Package kiosk implements the Kiosk Satellite Remote Administration HTTP client.
package kiosk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const defaultClientTimeout = 10 * time.Second

// PatchResult reports the outcome of PATCH /api/settings.
type PatchResult struct {
	OK       bool              `json:"ok"`
	Rejected []string          `json:"rejected"`
	Errors   map[string]string `json:"errors"`
}

// ErrActivityDetached indicates Kiosk Satellite's Android Activity is detached (backgrounded/headless).
var ErrActivityDetached = errors.New("activity detached")

// UnreachableError wraps transport errors when a tablet cannot be reached.
type UnreachableError struct {
	Err error
}

func (e *UnreachableError) Error() string { return e.Err.Error() }
func (e *UnreachableError) Unwrap() error { return e.Err }

// SettingDefinition describes a setting and its live vs default value from GET /api/settings.
type SettingDefinition struct {
	Key       string `json:"key"`
	Default   any    `json:"default"`
	Value     any    `json:"value"`
	Secret    bool   `json:"secret"`
	PerDevice bool   `json:"perDevice"`
	Hidden    bool   `json:"hidden"`
}

// ScreenInfo describes display geometry reported by GET /api/health.
type ScreenInfo struct {
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Density     float64 `json:"density"`
	Orientation string  `json:"orientation"`
	Rotation    int     `json:"rotation"`
}

// HealthInfo describes read-only device metadata returned by GET /api/health.
type HealthInfo struct {
	Name   string     `json:"name"`
	Model  string     `json:"model"`
	Brand  string     `json:"brand"`
	Screen ScreenInfo `json:"screen"`
}

// RtspStatus reports listener state returned by POST /api/commands/getRtspStatus.
type RtspStatus struct {
	Listening bool   `json:"listening"`
	Error     string `json:"error"`
}

// UptimeInfo holds uptime counters (milliseconds) returned by GET /api/info.
type UptimeInfo struct {
	App     int64 `json:"app"`
	Device  int64 `json:"device"`
	Network int64 `json:"network"`
}

// DeviceInfo describes live device state returned by GET /api/info.
type DeviceInfo struct {
	Name              string     `json:"name"`
	Model             string     `json:"model"`
	OSVersion         string     `json:"osVersion"`
	AppVersion        string     `json:"appVersion"`
	ScreenOn          bool       `json:"screenOn"`
	Headless          bool       `json:"headless"`
	ScreensaverActive bool       `json:"screensaverActive"`
	Brightness        float64    `json:"brightness"`
	CurrentURL        string     `json:"currentUrl"`
	Uptime            UptimeInfo `json:"uptime"`
}

// Client talks to a Kiosk Satellite device's :2324 Remote Administration API.
type Client interface {
	Login(ctx context.Context, baseURL, password string) (string, error)
	GetHealth(ctx context.Context, baseURL string) (HealthInfo, error)
	GetInfo(ctx context.Context, baseURL, token string) (DeviceInfo, error)
	GetRtspStatus(ctx context.Context, baseURL, token string) (RtspStatus, error)
	BringToFront(ctx context.Context, baseURL, token string) error
	RestartApp(ctx context.Context, baseURL, token string) error
	ListSettings(ctx context.Context, baseURL, token string) ([]SettingDefinition, error)
	ExportSettings(ctx context.Context, baseURL, token string) (map[string]any, error)
	PatchSettings(ctx context.Context, baseURL, token string, patch map[string]any) (PatchResult, error)
}

type httpClient struct {
	hc *http.Client
}

// Option configures NewClient.
type Option func(*httpClient)

// WithHTTPClient overrides the underlying *http.Client.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *httpClient) {
		if hc != nil {
			c.hc = hc
		}
	}
}

// NewClient constructs a Kiosk Satellite API Client.
func NewClient(opts ...Option) Client {
	c := &httpClient{
		hc: &http.Client{Timeout: defaultClientTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

func (c *httpClient) Login(ctx context.Context, baseURL, password string) (string, error) {
	slog.Debug("logging into kiosk", "base_url", baseURL)
	var resp struct {
		Token string `json:"token"`
	}
	err := c.doJSON(ctx, http.MethodPost, baseURL+"/api/login", "", map[string]string{"password": password}, &resp)
	if err != nil {
		return "", err
	}
	if resp.Token == "" {
		return "", errors.New("empty token in login response")
	}
	return resp.Token, nil
}

// GetHealth fetches unauthenticated device metadata (including screen geometry) via GET /api/health.
func (c *httpClient) GetHealth(ctx context.Context, baseURL string) (HealthInfo, error) {
	slog.Debug("fetching kiosk health", "base_url", baseURL)
	var out HealthInfo
	if err := c.doJSON(ctx, http.MethodGet, baseURL+"/api/health", "", nil, &out); err != nil {
		return HealthInfo{}, err
	}
	return out, nil
}

// GetInfo fetches live device status via GET /api/info.
func (c *httpClient) GetInfo(ctx context.Context, baseURL, token string) (DeviceInfo, error) {
	slog.Debug("fetching kiosk info", "base_url", baseURL)
	var out DeviceInfo
	if err := c.doJSON(ctx, http.MethodGet, baseURL+"/api/info", token, nil, &out); err != nil {
		return DeviceInfo{}, err
	}
	return out, nil
}

// RestartApp restarts the Kiosk Satellite app via POST /api/commands/restartApp.
// An EOF disconnect is treated as success because the app exits while handling the command.
func (c *httpClient) RestartApp(ctx context.Context, baseURL, token string) error {
	slog.Debug("restarting kiosk app", "base_url", baseURL)
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	err := c.doJSON(ctx, http.MethodPost, baseURL+"/api/commands/restartApp", token, map[string]any{}, &resp)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if !resp.OK {
		return fmt.Errorf("restartApp failed: %s", resp.Error)
	}
	return nil
}

// BringToFront brings the Kiosk Satellite Activity to the foreground via POST /api/commands/bringToFront.
func (c *httpClient) BringToFront(ctx context.Context, baseURL, token string) error {
	slog.Debug("bringing kiosk app to front", "base_url", baseURL)
	var resp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := c.doJSON(ctx, http.MethodPost, baseURL+"/api/commands/bringToFront", token, map[string]any{}, &resp); err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("bringToFront failed: %s", resp.Error)
	}
	return nil
}

// GetRtspStatus queries the device's RTSP/ONVIF listener state via POST /api/commands/getRtspStatus.
func (c *httpClient) GetRtspStatus(ctx context.Context, baseURL, token string) (RtspStatus, error) {
	slog.Debug("fetching kiosk rtsp status", "base_url", baseURL)
	var resp struct {
		OK    bool       `json:"ok"`
		Data  RtspStatus `json:"data"`
		Error string     `json:"error"`
	}
	err := c.doJSON(ctx, http.MethodPost, baseURL+"/api/commands/getRtspStatus", token, map[string]any{}, &resp)
	if err == nil && !resp.OK {
		err = fmt.Errorf("getRtspStatus failed: %s", resp.Error)
	}
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "activity is detached") {
			return RtspStatus{}, fmt.Errorf("%w: %w", ErrActivityDetached, err)
		}
		return RtspStatus{}, err
	}
	return resp.Data, nil
}

// ListSettings fetches setting definitions, factory defaults, and live values via GET /api/settings.
func (c *httpClient) ListSettings(ctx context.Context, baseURL, token string) ([]SettingDefinition, error) {
	slog.Debug("listing kiosk setting definitions", "base_url", baseURL)
	var resp struct {
		Settings []SettingDefinition `json:"settings"`
	}
	if err := c.doJSON(ctx, http.MethodGet, baseURL+"/api/settings", token, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Settings, nil
}

// ExportSettings fetches all live settings (including secrets) via GET /api/config/export?dashboards=0.
func (c *httpClient) ExportSettings(ctx context.Context, baseURL, token string) (map[string]any, error) {
	slog.Debug("exporting kiosk settings", "base_url", baseURL)
	var resp struct {
		Settings map[string]any `json:"settings"`
	}
	if err := c.doJSON(ctx, http.MethodGet, baseURL+"/api/config/export?dashboards=0", token, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Settings == nil {
		return nil, errors.New("config export missing settings")
	}
	return resp.Settings, nil
}

func (c *httpClient) PatchSettings(ctx context.Context, baseURL, token string, patch map[string]any) (PatchResult, error) {
	slog.Debug("patching kiosk settings", "base_url", baseURL, "count", len(patch))
	var out PatchResult
	err := c.doJSON(ctx, http.MethodPatch, baseURL+"/api/settings", token, patch, &out)
	return out, err
}

func (c *httpClient) doJSON(ctx context.Context, method, url, token string, reqBody, dst any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return &UnreachableError{Err: err}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d on %s %s: %s", resp.StatusCode, method, url, strings.TrimSpace(string(raw)))
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode %s %s: %w", method, url, err)
	}
	return nil
}
