package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var (
	restoreKey             string
	restoreOutputs         []string
	restoreRestorePrefixes []string
	restoreFailOnMiss      bool
)

var restoreCmd = &cobra.Command{
	Use:   "restore --key KEY [--restore-prefix PREFIX...] --output PATH [--output PATH...]",
	Short: "Restore outputs from the cache",
	Long:  "Restore the outputs saved under the key, or if there are none, the outputs saved most recently under the first restore prefix that has any, and print the key restored. A miss, or a cache that can't be reached, leaves the outputs alone and exits 0, unless --fail-on-miss is set.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := checkKey(restoreKey); err != nil {
			return err
		}

		for _, prefix := range restoreRestorePrefixes {
			if err := checkPrefix(prefix); err != nil {
				return err
			}
		}

		if err := checkOutputs(restoreOutputs); err != nil {
			return err
		}

		restored := restoreCached(cmd.Context(), httpAddress, restoreKey, restoreRestorePrefixes, restoreOutputs, cmd.ErrOrStderr())
		if restored != "" {
			fmt.Fprintln(cmd.OutOrStdout(), restored)
		} else if restoreFailOnMiss {
			return fmt.Errorf("nothing to restore for %s", restoreKey)
		}

		return nil
	},
}

func init() {
	artifactCmd.AddCommand(restoreCmd)

	restoreCmd.Flags().StringVar(&restoreKey, "key", "", "key the outputs are saved under")
	restoreCmd.Flags().StringArrayVar(&restoreOutputs, "output", nil, "file or directory to restore, repeated for each one")
	restoreCmd.Flags().StringArrayVar(&restoreRestorePrefixes, "restore-prefix", nil, "key prefix to restore the outputs saved most recently under if there are none under the key, repeated for each one in the order to try them")
	restoreCmd.Flags().BoolVar(&restoreFailOnMiss, "fail-on-miss", false, "exit 1 if there's nothing to restore")

	cobra.CheckErr(restoreCmd.MarkFlagRequired("key"))
	cobra.CheckErr(restoreCmd.MarkFlagRequired("output"))
}
