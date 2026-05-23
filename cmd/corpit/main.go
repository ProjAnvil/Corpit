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
	}
)

func init() {
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", config.DefaultConfigPath(), "config file path")
}

func main() {
	rootCmd.AddCommand(initCmd, statusCmd, startCmd, stopCmd, restartCmd)
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
