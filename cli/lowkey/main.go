// Command lowkey is the L0wkey Cloudpanel CLI.
//
// Host-level commands (status, update, rollback, repair, logs, backup, restore)
// operate on the local control-plane installation under /opt/lowkey.
// Node and application commands authenticate against the Control Plane API with
// a scoped API token (see "lowkey login").
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	version   = "0.1.0-dev"
	commit    = "dev"
	buildDate = "unknown"

	// Global overrides.
	flagURL   string
	flagToken string
)

func main() {
	root := &cobra.Command{
		Use:           "lowkey",
		Short:         "L0wkey Cloudpanel command line interface",
		Long:          "lowkey manages your L0wkey Cloudpanel installation: platform updates, backups, nodes, applications and deployments.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&flagURL, "url", "", "Control Plane URL (default from ~/.config/lowkey/config.json or LOWKEY_API_URL)")
	root.PersistentFlags().StringVar(&flagToken, "token", "", "API token (default from config or LOWKEY_API_TOKEN)")

	root.AddCommand(
		cmdVersion(),
		cmdStatus(),
		cmdUpdate(),
		cmdRollback(),
		cmdRepair(),
		cmdLogs(),
		cmdBackup(),
		cmdRestore(),
		cmdUninstall(),
		cmdLogin(),
		cmdLogout(),
		cmdWhoami(),
		cmdDeploy(),
		cmdApps(),
		cmdNode(),
	)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func cmdVersion() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print CLI and installed platform versions",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("lowkey CLI %s (commit %s, built %s)\n", version, commit, buildDate)
			if v := installedVersion(); v != "" {
				fmt.Printf("platform release: %s\n", v)
			}
		},
	}
}
