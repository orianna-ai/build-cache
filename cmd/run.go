package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store"
)

var (
	runKey    string
	runOutput string
)

var runCmd = &cobra.Command{
	Use:   "run --key KEY --output PATH -- COMMAND [ARG...]",
	Short: "Restore a command's output from the cache, or run the command and save its output",
	Long:  "Restore the file or directory at the output path from the http cache under a key. If nothing is saved under the key, run the command, and if it succeeds, save its output under the key. A cache that can't be reached never fails the build: the command runs and its output just isn't saved. It exits with the command's status, or 0 if the output was restored.",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		err := runCached(cmd.Context(), httpAddress, runKey, runOutput, args, cmd.ErrOrStderr())

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}

		return err
	},
}

func init() {
	rootCmd.AddCommand(runCmd)

	runCmd.Flags().StringVar(&runKey, "key", "", "key the output is saved under")
	runCmd.Flags().StringVar(&runOutput, "output", "", "file or directory the command outputs")

	cobra.CheckErr(runCmd.MarkFlagRequired("key"))
	cobra.CheckErr(runCmd.MarkFlagRequired("output"))
}

// runCached restores `output` from `key`, or runs `command` and saves `output` under `key`. It
// returns the command's error, which is an `*exec.ExitError` if the command failed.
func runCached(
	ctx context.Context,
	httpAddress string,
	key string,
	output string,
	command []string,
	stderr io.Writer,
) error {
	err := restoreArtifact(ctx, httpAddress, key, output)
	if err == nil {
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		fmt.Fprintf(stderr, "build-cache: failed to restore %s: %v\n", key, err)
	}

	run := exec.CommandContext(ctx, command[0], command[1:]...)
	run.Stdin = os.Stdin
	run.Stdout = os.Stdout
	run.Stderr = os.Stderr

	if err := run.Run(); err != nil {
		return err
	}

	if err := saveArtifact(ctx, httpAddress, key, output); err != nil {
		fmt.Fprintf(stderr, "build-cache: failed to save %s: %v\n", key, err)
	}

	return nil
}

func artifactURL(httpAddress string, key string) string {
	return "http://" + httpAddress + "/artifact/" + url.PathEscape(key)
}
