package cmd

import (
	"net/url"

	"github.com/spf13/cobra"
)

const artifactRoot = "artifact"

var artifactCmd = &cobra.Command{
	Use:   "artifact",
	Short: "Save and restore build outputs in the cache",
	Long:  "Save and restore build outputs, such as an app, in the http cache. An artifact is a file or a directory, stored as a gzipped tarball under its key.",
}

func init() {
	rootCmd.AddCommand(artifactCmd)
}

func artifactURL(httpAddress string, key string) string {
	return "http://" + httpAddress + "/artifact/" + url.PathEscape(key)
}
