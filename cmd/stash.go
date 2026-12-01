package cmd

import (
	"net/url"

	"github.com/spf13/cobra"
)

const stashRoot = "stash"

var stashCmd = &cobra.Command{
	Use:   "stash",
	Short: "Save and restore build outputs in the cache",
	Long:  "Save and restore build outputs, such as an app, in the http cache. A stash is a file or a directory, stored as a gzipped tarball under its key.",
}

func init() {
	rootCmd.AddCommand(stashCmd)
}

func stashURL(httpAddress string, key string) string {
	return "http://" + httpAddress + "/stash/" + url.PathEscape(key)
}
