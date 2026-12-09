package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
	"github.com/dowhaus/kiosksync/internal/syncer"
)

func exportCmd(c *apprun.Cmd) func() error {
	includeSecrets := c.RegisterBool("include-secrets", "", false, "include secret values in exported JSON")

	return func() error {
		tablet := c.GetString("tablet")
		if tablet == "" {
			return errors.New("--tablet is required for export")
		}
		envFile := c.GetString("env-file")
		envMap, _, err := config.LoadEnvFile(envFile)
		if err != nil {
			return fmt.Errorf("load env file %s: %w", envFile, err)
		}
		cfg, err := config.LoadFromAppConfOrFile(c.Config(), defaultConfigPath)
		if err != nil {
			return err
		}
		client := kiosk.NewClient(kiosk.WithHTTPClient(&http.Client{
			Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
		}))
		s, err := syncer.New(
			client,
			cfg,
			syncer.WithPasswordLookup(func(t config.Tablet) string {
				return config.ResolvePassword(t, envMap, os.Getenv)
			}),
		)
		if err != nil {
			return err
		}
		out, err := s.Export(c.Context(), tablet, includeSecrets)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(c.Stdout(), out)
		return err
	}
}
