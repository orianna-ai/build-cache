package main

import (
	"github.com/spf13/cobra"

	"github.com/orianna-ai/build-cache/store/r2"
)

// newR2Command constructs the `r2` command, which serves a store backed by an R2 bucket. Its flags
// are the fields of `r2.Config`.
func newR2Command(options *options) *cobra.Command {
	config := r2.Config{}

	command := &cobra.Command{
		Use:   "r2",
		Short: "Store the cache in a Cloudflare R2 bucket",
		Long: "Store the cache in a Cloudflare R2 bucket. Credentials are an R2 API token's access " +
			"key id and secret access key, in AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			s, err := r2.NewStore(command.Context(), config)
			if err != nil {
				return err
			}

			return serve(command.Context(), options, s)
		},
	}

	flags := command.Flags()

	flags.StringVar(
		&config.AccountId,
		"account-id",
		"a5fd65c096720c242cfdc94b9deabeb1", // orianna
		"cloudflare account id of the bucket",
	)

	flags.StringVar(
		&config.Bucket,
		"bucket",
		"",
		"name of the bucket",
	)

	flags.IntVar(
		&config.MaxConnections,
		"max-connections",
		256,
		"maximum number of concurrent connections to r2",
	)

	flags.StringVar(
		&config.Prefix,
		"prefix",
		"",
		"prefix of every key in the bucket, so several caches can share it",
	)

	command.MarkFlagRequired("bucket")

	return command
}
