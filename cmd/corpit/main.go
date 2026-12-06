package main

import (
	"fmt"
	"os"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/spf13/cobra"
)

var (
	cfgFile string
	rootCmd = &cobra.Command{
		Use:   "corpit",
		Short: "Corpit — AI Company Framework",
		Long:  "Create and run a virtual company powered by AI Agents.",
		// Run/flag errors are reported once by main below — cobra's own
		// "Error:" line plus the full usage dump is noise for operational
		// failures like an unreachable provider or a bad corp config.
		SilenceUsage:  true,
		SilenceErrors: true,
	}
)

func init() {
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", config.DefaultConfigPath(), "config file path")
}

func main() {
	// Best-effort .env load (provider credentials etc.) before any command
	// runs. Real environment variables always win over the file; a missing
	// or malformed .env is ignored. See internal/config/dotenv.go.
	config.LoadDotEnv()

	rootCmd.AddCommand(initCmd, statusCmd, startCmd, stopCmd, restartCmd, pruneSkillsCmd, templatesCmd)
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		fmt.Fprintln(os.Stderr, "Run 'corpit --help' for usage.")
		os.Exit(1)
	}
}
