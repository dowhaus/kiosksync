package cmd

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
	"github.com/dowhaus/kiosksync/internal/syncer"
)

func restartCmd(c *apprun.Cmd) func() error {
	return func() error {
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
			syncer.WithUpdate(c.GetBool("update")),
			syncer.WithStrict(c.GetBool("strict")),
			syncer.WithTablet(c.GetString("tablet")),
			syncer.WithOutput(c.Stdout()),
			syncer.WithSummary(c.Summary()),
			syncer.WithPasswordLookup(func(t config.Tablet) string {
				return config.ResolvePassword(t, envMap, os.Getenv)
			}),
		)
		if err != nil {
			return err
		}
		return s.Restart(c.Context())
	}
}
