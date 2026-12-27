package cmd

import "github.com/dowhaus/apprun"

const (
	defaultConfigPath = "/etc/kiosksync/config.yaml"
	defaultEnvFile    = "/etc/gofig/secrets/kiosk.env"
)

// RootCmd registers persistent flags, summary output, and subcommands.
func RootCmd(c *apprun.Cmd) func() error {
	c.RegisterPersistentString("tablet", "", "", "only operate on a single named tablet")
	c.RegisterPersistentString("env-file", "", defaultEnvFile, "path to env file with tablet passwords")
	c.RegisterPersistentBool("diff", "d", false, "show setting diffs")
	c.RegisterPersistentBool("strict", "", false, "fail if the env file is missing or any tablet is unreachable")

	c.AddSubCommand("sync", "reconcile tablet settings against config (use -u to write)", syncCmd)
	c.AddSubCommand("export", "export live settings from a single tablet", exportCmd)
	c.AddSubCommand("info", "show live status for selected tablets", infoCmd)
	c.AddSubCommand("restart", "restart the Kiosk Satellite app on selected tablets (use -u to execute)", restartCmd)

	c.AddSummary("kiosksync")

	return syncCmd(c)
}
