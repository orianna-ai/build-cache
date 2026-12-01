// Package r2 keeps a cache's entries in Cloudflare R2.
package r2

import (
	"context"
	"fmt"

	"github.com/orianna-ai/build-cache/store/s3"
)

// NewStore constructs a store for the keys under `prefix` in an account's `bucket`. R2 speaks S3's
// API, so it's an `s3.Store` pointed at the account's endpoint, in R2's single region, `auto`. It
// authenticates with an R2 API token's access key id and secret access key, which it reads from
// `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` like any S3 client.
func NewStore(
	ctx context.Context,
	accountId string,
	bucket string,
	prefix string,
	maxConnections int,
) (*s3.Store, error) {
	return s3.NewStore(
		ctx,
		bucket,
		prefix,
		fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountId),
		"auto",
		maxConnections,
	)
}
