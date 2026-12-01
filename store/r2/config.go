package r2

// Config configures an R2 store. Credentials aren't part of it: R2 authenticates with an R2 API
// token's access key id and secret access key, which it reads from `AWS_ACCESS_KEY_ID` and
// `AWS_SECRET_ACCESS_KEY` like any S3 client.
type Config struct {
	// AccountId is the Cloudflare account the bucket belongs to.
	AccountId string

	// Bucket is the name of the bucket.
	Bucket string

	// MaxConnections bounds the concurrent connections to R2. The default is
	// `s3.DefaultMaxConnections`.
	MaxConnections int

	// Prefix is prepended to every key, so several repositories can share a bucket without sharing
	// entries.
	Prefix string
}
