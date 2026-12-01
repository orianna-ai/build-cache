package s3

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/orianna-ai/build-cache/store"
)

// Store is a `store.Store` backed by an S3 bucket, or a bucket in a service that speaks S3's API.
type Store struct {
	// Bucket is the name of the bucket.
	Bucket string

	// Client is the client the bucket is reached through.
	Client *awss3.Client

	// Prefix is prepended to every key, so several repositories can share a bucket without sharing
	// entries.
	Prefix string
}

// NewStore constructs a store for the bucket in `config`.
func NewStore(ctx context.Context, config Config) (*Store, error) {
	options := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithHTTPClient(newHTTPClient(config.MaxConnections)),
		awsconfig.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsconfig.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}

	if config.Region != "" {
		options = append(options, awsconfig.WithRegion(config.Region))
	}

	awsConfig, err := awsconfig.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}

	if httpClient, ok := awsConfig.HTTPClient.(*awshttp.BuildableClient); ok {
		awsConfig.HTTPClient = &http.Client{Transport: otelhttp.NewTransport(httpClient.GetTransport())}
	}

	client := awss3.NewFromConfig(awsConfig, func(options *awss3.Options) {
		if config.Endpoint != "" {
			options.BaseEndpoint = aws.String(config.Endpoint)
			options.UsePathStyle = true
		}
	})

	store := &Store{
		Bucket: config.Bucket,
		Client: client,
		Prefix: config.Prefix,
	}

	return store, nil
}

func newHTTPClient(maxConnections int) *awshttp.BuildableClient {
	return awshttp.NewBuildableClient().WithTransportOptions(func(transport *http.Transport) {
		transport.ForceAttemptHTTP2 = true
		transport.MaxConnsPerHost = maxConnections
		transport.MaxIdleConnsPerHost = maxConnections
	})
}

// Delete deletes the object at `key`, if there is one.
func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.Client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil
	}

	return err
}

// Get opens the object at `key`, or returns `store.ErrNotFound` if there's none. It's a single
// `GetObject`, so a hit and a miss each cost one request.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	output, err := s.Client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil, 0, store.ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}

	return output.Body, aws.ToInt64(output.ContentLength), nil
}

// Put streams `body` to the bucket. The SDK would otherwise read the whole body to sign its
// SHA-256 before sending it, which a stream can't be rewound for, so the payload is sent unsigned.
// TLS still protects it in transit.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	_, err := s.Client.PutObject(
		ctx,
		&awss3.PutObjectInput{
			Body:          body,
			Bucket:        aws.String(s.Bucket),
			ContentLength: aws.Int64(size),
			Key:           aws.String(s.key(key)),
		},
		awss3.WithAPIOptions(v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware),
	)

	return err
}

// Stat returns the size of the object at `key`, or `store.ErrNotFound` if there's none.
func (s *Store) Stat(ctx context.Context, key string) (int64, error) {
	output, err := s.Client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return 0, store.ErrNotFound
	} else if err != nil {
		return 0, err
	}

	return aws.ToInt64(output.ContentLength), nil
}

func (s *Store) key(key string) string {
	return path.Join(s.Prefix, key)
}

// isNotFound reports whether an S3 request failed because there's no object at its key. It goes by
// the status code rather than the error type, because `GetObject` reports `NoSuchKey` but
// `HeadObject` has no body to name an error with, and S3-compatible services don't always agree on
// the names.
func isNotFound(err error) bool {
	var responseError *awshttp.ResponseError

	return errors.As(err, &responseError) && responseError.HTTPStatusCode() == http.StatusNotFound
}
