package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3 is a `Storage` backed by an S3-compatible bucket, such as Cloudflare R2. Every key is stored
// under `Prefix`, so several repositories can share a bucket without sharing entries.
type S3 struct {
	Bucket string
	Client *s3.Client
	Prefix string
}

// NewS3Client constructs an S3 client from the environment's AWS configuration. An `endpoint`
// points it at an S3-compatible service instead of AWS.
//
// A build makes thousands of cache requests at once, and without a limit the client would open a
// connection for each of them. On macOS every TLS handshake holds an OS thread while the Security
// framework verifies the certificate, so a few thousand at once exhaust the process's threads and
// the Go runtime aborts. `maxConnections` bounds the connections per host, and requests beyond it
// wait for one to free up or share one over HTTP/2.
func NewS3Client(
	ctx context.Context,
	endpoint string,
	region string,
	maxConnections int,
) (*s3.Client, error) {
	httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(transport *http.Transport) {
		transport.ForceAttemptHTTP2 = true
		transport.MaxConnsPerHost = maxConnections
		transport.MaxIdleConnsPerHost = maxConnections
	})

	cfg, err := config.LoadDefaultConfig(
		ctx,
		config.WithHTTPClient(httpClient),
		config.WithRegion(region),
		config.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		config.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	)
	if err != nil {
		return nil, err
	}

	client := s3.NewFromConfig(cfg, func(options *s3.Options) {
		if endpoint != "" {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
		}
	})

	return client, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	_, err := s.Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil
	}

	return err
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	output, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil, 0, ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}

	return output.Body, aws.ToInt64(output.ContentLength), nil
}

// Put streams `body` to the bucket. The SDK would otherwise read the whole body to sign its
// SHA-256 before sending it, which a stream can't be rewound for, so the payload is sent unsigned.
// TLS still protects it in transit.
func (s *S3) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	_, err := s.Client.PutObject(
		ctx,
		&s3.PutObjectInput{
			Body:          body,
			Bucket:        aws.String(s.Bucket),
			ContentLength: aws.Int64(size),
			Key:           aws.String(s.key(key)),
		},
		s3.WithAPIOptions(v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware),
	)

	return err
}

func (s *S3) Stat(ctx context.Context, key string) (int64, error) {
	output, err := s.Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}

	return aws.ToInt64(output.ContentLength), nil
}

func (s *S3) key(key string) string {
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
