package s3

// Config configures a `Store`. Credentials aren't part of it: they come from the environment's AWS
// configuration, such as `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
type Config struct {
	// Bucket is the name of the bucket.
	Bucket string

	// Endpoint is the URL of a service that speaks S3's API, such as Cloudflare R2. The default is
	// AWS.
	Endpoint string

	// MaxConnections bounds the concurrent connections to the bucket's host. A build makes
	// thousands of cache requests at once, and on macOS every TLS handshake holds an OS thread
	// while the Security framework verifies the certificate, so a connection per request would
	// exhaust the process's threads and the Go runtime would abort. Requests beyond the bound wait
	// for a connection to free up or share one over HTTP/2.
	MaxConnections int

	// Prefix is prepended to every key, so several repositories can share a bucket without sharing
	// entries.
	Prefix string

	// ReadEndpoint is the URL of a server that serves the bucket's objects over plain HTTP, such as
	// an R2 bucket's custom domain behind Cloudflare's cache. Reads go there first and fall back to
	// the S3 API if it fails. Writes always go to the S3 API. The default is to read from the S3
	// API too.
	ReadEndpoint string

	// ReadHeaders are sent with every request to the read endpoint, such as a secret its server
	// checks.
	ReadHeaders map[string]string

	// Region is the bucket's region. The default is the environment's.
	Region string
}
