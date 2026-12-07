package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var setupBazelCmd = &cobra.Command{
	Use:   "bazel",
	Short: "Point Bazel's remote cache at the http cache",
	Long:  "Point Bazel's remote cache at the http cache, with a bazelrc at ~/.build-cache/bazelrc that /etc/bazel.bazelrc imports with try-import, so a workspace that sets its own remote cache keeps it. If /etc/bazel.bazelrc can't be written, ~/.bazelrc imports it instead, which overrides a workspace's own remote cache. It sets no environment variables.",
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

// systemBazelrc is the bazelrc Bazel reads before a workspace's, so the workspace's options win.
var systemBazelrc = "/etc/bazel.bazelrc"

func setupBazel(httpAddress string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	path := filepath.Join(home, ".build-cache", "bazelrc")

	// Bazel applies every common option before every build option, whatever file each is in, so
	// this is common to let a workspace's build --remote_cache win too.
	bazelrc := fmt.Sprintf("common --remote_cache=http://%s/bazel\n", httpAddress)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	if err := os.WriteFile(path, []byte(bazelrc), 0o644); err != nil {
		return "", err
	}

	userBazelrc := filepath.Join(home, ".bazelrc")

	err = importBazelrc(systemBazelrc, path)
	if err == nil {
		return "", unimportBazelrc(userBazelrc, path)
	} else if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	fmt.Fprintf(os.Stderr, "build-cache: can't write %s, so %s imports the cache, which overrides a workspace's own remote cache\n", systemBazelrc, userBazelrc)

	return "", importBazelrc(userBazelrc, path)
}

// unimportBazelrc removes the import of `path` from `bazelrc`, which older versions added there.
func unimportBazelrc(bazelrc string, path string) error {
	contents, err := os.ReadFile(bazelrc)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	lines := strings.Split(string(contents), "\n")
	kept := slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return line == "try-import "+path })

	if len(kept) == len(lines) {
		return nil
	}

	return os.WriteFile(bazelrc, []byte(strings.Join(kept, "\n")), 0o644)
}

func importBazelrc(bazelrc string, path string) error {
	line := "try-import " + path

	contents, err := os.ReadFile(bazelrc)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if slices.Contains(strings.Split(string(contents), "\n"), line) {
		return nil
	}

	if len(contents) > 0 && !bytes.HasSuffix(contents, []byte("\n")) {
		line = "\n" + line
	}

	file, err := os.OpenFile(bazelrc, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}

	_, err = file.WriteString(line + "\n")
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	return err
}
