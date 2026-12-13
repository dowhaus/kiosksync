package main

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/kiosksync/internal/cmd"
)

func main() {
	myApp := apprun.NewCLI(
		cmd.RootCmd,
		"kiosksync",
		"Declaratively reconcile Kiosk Satellite tablets via :2324",
		apprun.WithAutoDotEnv(true),
		apprun.WithSummaryMailer(apprun.NewSMTPMailerFromConfig("kiosksync", "/etc/gofig/secrets", "/etc/gofig")),
	)
	myApp.Run()
}
