package cmd

import (
	"context"
	"io"

	"github.com/spf13/cobra"
)

var (
	saveKey     string
	saveOutputs []string
)

var saveCmd = &cobra.Command{
	Use:   "save --key KEY --output PATH [--output PATH...]",
	Short: "Save outputs to the cache",
	Long:  "Save the outputs under the key, unless something is already saved there. A cache that can't be reached never fails the build.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSave(cmd.Context(), httpAddress, saveKey, saveOutputs, cmd.ErrOrStderr())
	},
}

func init() {
	artifactCmd.AddCommand(saveCmd)

	saveCmd.Flags().StringVar(&saveKey, "key", "", "key to save the outputs under")
	saveCmd.Flags().StringArrayVar(&saveOutputs, "output", nil, "file or directory to save, repeated for each one")

	cobra.CheckErr(saveCmd.MarkFlagRequired("key"))
	cobra.CheckErr(saveCmd.MarkFlagRequired("output"))
}

// runSave checks `key` and `outputs`, then saves `outputs` at `key` unless there's already an entry
// there. Failing to save is only reported to `stderr`.
func runSave(ctx context.Context, httpAddress string, key string, outputs []string, stderr io.Writer) error {
	if err := checkKey(key); err != nil {
		return err
	}

	if err := checkOutputs(outputs); err != nil {
		return err
	}

	saveCached(ctx, httpAddress, key, outputs, stderr)

	return nil
}
