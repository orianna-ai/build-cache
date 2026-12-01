// Package r2 keeps a cache's entries in Cloudflare R2.
package r2

import (
	"context"
	"fmt"

	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orianna-ai/build-cache/store/s3"
)

// Store is a `store.Store` backed by an R2 bucket. R2 speaks S3's API, so it's an `s3.Store` with a
// client from `NewClient`.
type Store = s3.Store

// NewClient constructs a client for the R2 buckets in an account. R2 authenticates with an R2 API
// token's access key id and secret access key, which it reads from `AWS_ACCESS_KEY_ID` and
// `AWS_SECRET_ACCESS_KEY` like any S3 client. R2 has a single region, `auto`.
func NewClient(ctx context.Context, accountId string, maxConnections int) (*awss3.Client, error) {
	return s3.NewClient(
		ctx,
		fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountId),
		"auto",
		maxConnections,
	)
}
