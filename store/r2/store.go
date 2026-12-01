// Package r2 keeps a cache's entries in Cloudflare R2.
package r2

import (
	"context"
	"fmt"

	"github.com/orianna-ai/build-cache/store/s3"
)

// NewStore constructs a store for the bucket in `config`. R2 speaks S3's API, so it's an `s3.Store`
// pointed at the account's endpoint, in R2's single region, `auto`.
func NewStore(ctx context.Context, config Config) (*s3.Store, error) {
	return s3.NewStore(ctx, s3.Config{
		Bucket:         config.Bucket,
		Endpoint:       fmt.Sprintf("https://%s.r2.cloudflarestorage.com", config.AccountId),
		MaxConnections: config.MaxConnections,
		Prefix:         config.Prefix,
		Region:         "auto",
	})
}
