package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache",
	Long:  "Point Bazel's remote cache at the http cache, with a common --remote_cache line in /etc/bazel.bazelrc, so a workspace that sets its own remote cache keeps it. If /etc/bazel.bazelrc can't be written, the line goes in ~/.bazelrc instead, which overrides a workspace's own remote cache. It sets no environment variables.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupBazel(httpAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupBazelCmd)
}

var (
	systemBazelrc  = "/etc/bazel.bazelrc"
	buildCacheLine = regexp.MustCompile(`^(common --remote_cache=http://\S+/bazel|try-import \S+/\.build-cache/bazelrc)$`)
)

func setupBazel(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	userBazelrc := filepath.Join(home, ".bazelrc")
	line := fmt.Sprintf("common --remote_cache=http://%s/bazel", httpAddress)

	err = writeBazelrc(systemBazelrc, line)
	if err == nil {
		return "", writeBazelrc(userBazelrc, "")
	} else if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	fmt.Fprintf(os.Stderr, "build-cache: can't write %s, so %s sets the cache, which overrides a workspace's own remote cache\n", systemBazelrc, userBazelrc)

	return "", writeBazelrc(userBazelrc, line)
}

// writeBazelrc replaces the lines build-cache wrote to `bazelrc` with `line`, or removes them if
// `line` is empty.
func writeBazelrc(bazelrc string, line string) error {
	contents, err := os.ReadFile(bazelrc)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	} else if err != nil && line == "" {
		return nil
	}

	var lines []string
	if len(contents) > 0 {
		lines = strings.Split(strings.TrimSuffix(string(contents), "\n"), "\n")
	}

	lines = slices.DeleteFunc(lines, buildCacheLine.MatchString)
	if line != "" {
		lines = append(lines, line)
	}

	updated := ""
	if len(lines) > 0 {
		updated = strings.Join(lines, "\n") + "\n"
	}

	if updated == string(contents) {
		return nil
	}

	return os.WriteFile(bazelrc, []byte(updated), 0o644)
}
