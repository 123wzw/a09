package cmd

import (
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "k8ssync",
	Short: "A CLI tool to sync ConfigMaps between Kubernetes clusters",
	Long:  `k8ssync is a command-line tool that syncs ConfigMaps from a source Kubernetes cluster to a target Kubernetes cluster based on specified labels.`,
}

func Execute() {
	err := rootCmd.Execute()
	if err != nil {
		os.Exit(1)
	}
}

func init() {
	rootCmd.Flags().BoolP("toggle", "t", false, "Help message for toggle")
}
