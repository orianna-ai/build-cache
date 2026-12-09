package cmd

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/cache"
	"github.com/orianna-ai/build-cache/store/s3"
)

var serveS3Config s3.Config

var serveS3Cmd = &cobra.Command{
	Use:   "s3",
	Short: "Store the cache in an S3 bucket",
	Long:  "Store the cache in an S3 bucket, or a bucket in a service that speaks S3's API, such as Cloudflare R2. Credentials come from the environment's AWS configuration.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		store, err := s3.NewStore(cmd.Context(), serveS3Config)
		cobra.CheckErr(err)

		server, err := cache.NewServer(serverConfig, store)
		cobra.CheckErr(err)

		err = server.Serve(cmd.Context())
		cobra.CheckErr(err)
	},
}

func init() {
	serveCmd.AddCommand(serveS3Cmd)

	serveS3Cmd.Flags().StringVar(&serveS3Config.Bucket, "bucket", "", "name of the bucket")
	serveS3Cmd.Flags().StringVar(&serveS3Config.CacheControl, "cache-control", "max-age=2592000", "cache-control header to save entries with when the request that writes one sets none")
	serveS3Cmd.Flags().StringVar(&serveS3Config.Endpoint, "endpoint", "", "url of a service that speaks s3's api to use instead of aws")
	serveS3Cmd.Flags().IntVar(&serveS3Config.MaxConnections, "max-connections", 256, "maximum number of concurrent connections to the bucket's host")
	serveS3Cmd.Flags().StringVar(&serveS3Config.ReadEndpoint, "read-endpoint", "", "url to read entries from instead of the s3 api, such as the bucket's custom domain")
	serveS3Cmd.Flags().StringToStringVar(&serveS3Config.ReadHeaders, "read-headers", nil, "headers to send with every request to the read endpoint, as name=value")
	serveS3Cmd.Flags().StringVar(&serveS3Config.Prefix, "prefix", "", "prefix of every key in the bucket, so several caches can share it")
	serveS3Cmd.Flags().StringVar(&serveS3Config.Region, "region", "", "region of the bucket, or empty to use the environment's")

	cobra.CheckErr(serveS3Cmd.MarkFlagRequired("bucket"))
}
