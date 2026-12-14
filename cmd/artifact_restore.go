package cmd

import (
	"context"
	"fmt"
	"io"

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
	Long:  "Restore the outputs saved under the key, or if there are none, the outputs saved most recently under the first restore prefix that has any, and print the key restored. Only outputs that are both saved and asked for are restored: any other saved output is skipped, any other --output is left as it is, and stderr says which. Saved outputs that share none with those asked for are a miss. A miss, or a cache that can't be reached, leaves the outputs alone and exits 0, unless --fail-on-miss is set.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runRestore(
			cmd.Context(),
			httpAddress,
			restoreKey,
			restoreRestorePrefixes,
			restoreOutputs,
			restoreFailOnMiss,
			cmd.OutOrStdout(),
			cmd.ErrOrStderr(),
		)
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

// runRestore checks `key`, `restorePrefixes` and `outputs`, then restores `outputs` and prints the key
// it restored to `stdout`. A miss prints nothing, and fails only if `failOnMiss` is set; failing to
// restore is reported to `stderr` and counts as a miss.
func runRestore(
	ctx context.Context,
	httpAddress string,
	key string,
	restorePrefixes []string,
	outputs []string,
	failOnMiss bool,
	stdout io.Writer,
	stderr io.Writer,
) error {
	if err := checkKey(key); err != nil {
		return err
	}

	for _, prefix := range restorePrefixes {
		if err := checkPrefix(prefix); err != nil {
			return err
		}
	}

	if err := checkOutputs(outputs); err != nil {
		return err
	}

	restored := restoreCached(ctx, httpAddress, key, restorePrefixes, outputs, stderr)
	if restored != "" {
		fmt.Fprintln(stdout, restored)
	} else if failOnMiss {
		return fmt.Errorf("nothing to restore for %s", key)
	}

	return nil
}
