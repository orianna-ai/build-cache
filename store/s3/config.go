package s3

// DefaultMaxConnections is the default for `Config.MaxConnections`. It's an order of magnitude
// below the few thousand concurrent TLS handshakes that exhaust a process's threads on macOS, but
// still enough parallelism for a service that doesn't speak HTTP/2.
const DefaultMaxConnections = 256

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
	// for a connection to free up or share one over HTTP/2. The default is
	// `DefaultMaxConnections`.
	MaxConnections int

	// Prefix is prepended to every key, so several repositories can share a bucket without sharing
	// entries.
	Prefix string

	// Region is the bucket's region. The default is the environment's.
	Region string
}

func (c Config) maxConnections() int {
	if c.MaxConnections == 0 {
		return DefaultMaxConnections
	}

	return c.MaxConnections
}
