package main

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store/s3"
)

// newS3Command constructs the `s3` command, which serves a store backed by an S3 bucket, or a
// bucket in a service that speaks S3's API. Its flags are the fields of `s3.Config`.
func newS3Command(options *options) *cobra.Command {
	config := s3.Config{}

	command := &cobra.Command{
		Use:   "s3",
		Short: "Store the cache in an S3 bucket",
		Long: "Store the cache in an S3 bucket, or a bucket in a service that speaks S3's API. " +
			"Credentials come from the environment's AWS configuration.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			s, err := s3.NewStore(command.Context(), config)
			if err != nil {
				return err
			}

			return serve(command.Context(), options, s)
		},
	}

	flags := command.Flags()

	flags.StringVar(
		&config.Bucket,
		"bucket",
		"",
		"name of the bucket",
	)

	flags.StringVar(
		&config.Endpoint,
		"endpoint",
		"",
		"url of a service that speaks s3's api to use instead of aws",
	)

	flags.IntVar(
		&config.MaxConnections,
		"max-connections",
		256,
		"maximum number of concurrent connections to the bucket's host",
	)

	flags.StringVar(
		&config.Prefix,
		"prefix",
		"",
		"prefix of every key in the bucket, so several caches can share it",
	)

	flags.StringVar(
		&config.Region,
		"region",
		"",
		"region of the bucket, or empty to use the environment's",
	)

	command.MarkFlagRequired("bucket")

	return command
}
