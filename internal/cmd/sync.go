package cmd

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/config"
	"github.com/dowhaus/kiosksync/internal/kiosk"
	"github.com/dowhaus/kiosksync/internal/syncer"
)

func syncCmd(c *apprun.Cmd) func() error {
	return func() error {
		envFile := c.GetString("env-file")
		envMap, envPresent, err := config.LoadEnvFile(envFile)
		if err != nil {
			return fmt.Errorf("load env file %s: %w", envFile, err)
		}
		if !envPresent && os.Getenv("KIOSK_PASSWORD") == "" && os.Getenv("KIOSKSYNC_PASSWORD") == "" {
			if c.GetBool("strict") {
				return fmt.Errorf("missing env file %s", envFile)
			}
			c.Logger().Warn("env file missing; skipping sync", "env_file", envFile)
			if sum := c.Summary(); sum != nil {
				sum.AddLinef("skipped: missing %s", envFile)
				sum.SetShouldEmail(func(apprun.SummarySnapshot) bool { return false })
			}
			return nil
		}

		cfg, err := config.LoadFromAppConfOrFile(c.Config(), defaultConfigPath)
		if err != nil {
			return err
		}

		client := kiosk.NewClient(kiosk.WithHTTPClient(&http.Client{
			Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
		}))

		sum := c.Summary()
		if sum != nil {
			sum.SetShouldEmail(changesOrErrorsOnly)
		}

		s, err := syncer.New(
			client,
			cfg,
			syncer.WithUpdate(c.GetBool("update")),
			syncer.WithDiff(c.GetBool("diff") || c.GetBool("verbose")),
			syncer.WithStrict(c.GetBool("strict")),
			syncer.WithTablet(c.GetString("tablet")),
			syncer.WithOutput(c.Stdout()),
			syncer.WithSummary(sum),
			syncer.WithPasswordLookup(func(t config.Tablet) string {
				return config.ResolvePassword(t, envMap, os.Getenv)
			}),
			syncer.WithSettingResolver(func(v any) (any, error) {
				return config.ResolveSettingEnv(v, envMap, os.Getenv)
			}),
		)
		if err != nil {
			return err
		}

		return s.Run(c.Context())
	}
}

func changesOrErrorsOnly(snap apprun.SummarySnapshot) bool {
	if strings.Contains(snap.Status, "failed") || snap.Error != "" || len(snap.Errors) > 0 {
		return true
	}
	return snap.Counters["drift"] > 0 || snap.Counters["changed"] > 0 || snap.Counters["failed"] > 0
}
