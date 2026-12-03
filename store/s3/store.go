package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orianna-ai/build-cache/store"
)

// uploadPartSize is the size of each part of an upload too large for one request. With
// `uploadConcurrency`, it bounds the memory an upload buffers to 256 MiB, and the largest upload to
// S3's 10,000 parts of it, about 312 GiB.
const uploadPartSize = 32 << 20

// uploadConcurrency is how many parts of an upload are sent at a time.
const uploadConcurrency = 8

// Store is a `store.Store` backed by an S3 bucket, or a bucket in a service that speaks S3's API.
type Store struct {
	config     Config
	readClient *http.Client
	s3Client   *awss3.Client
	transfers  *transfermanager.Client
}

// NewStore constructs a store for the bucket in `config`.
func NewStore(ctx context.Context, config Config) (*Store, error) {
	httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(transport *http.Transport) {
		transport.ForceAttemptHTTP2 = true
		transport.MaxConnsPerHost = config.MaxConnections
		transport.MaxIdleConnsPerHost = config.MaxConnections
	})

	options := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithHTTPClient(httpClient),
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

	s3Client := awss3.NewFromConfig(awsConfig, func(options *awss3.Options) {
		options.APIOptions = append(options.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)

		if config.Endpoint != "" {
			options.BaseEndpoint = aws.String(config.Endpoint)
			options.UsePathStyle = true
		}
	})

	config.ReadEndpoint = strings.TrimSuffix(config.ReadEndpoint, "/")

	store := &Store{
		config:   config,
		s3Client: s3Client,
		transfers: transfermanager.New(s3Client, func(options *transfermanager.Options) {
			options.Concurrency = uploadConcurrency
			options.MultipartUploadThreshold = uploadPartSize
			options.PartSizeBytes = uploadPartSize
			options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		}),
	}

	if config.ReadEndpoint != "" {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DisableCompression = true
		transport.MaxConnsPerHost = config.MaxConnections
		transport.MaxIdleConnsPerHost = config.MaxConnections

		store.readClient = &http.Client{Transport: transport}
	}

	return store, nil
}

// Delete deletes the object at `key`, if there is one.
func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.s3Client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil
	}

	return err
}

// Get opens the object at `key`, or returns `store.ErrNotFound` if there's none. It's a single
// request to the read endpoint or a single `GetObject`, so a hit and a miss each cost one request,
// unless the read endpoint fails and it falls back to the S3 API.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if s.config.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodGet, key)
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return body, size, err
		}
	}

	output, err := s.s3Client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil, 0, store.ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}

	return output.Body, aws.ToInt64(output.ContentLength), nil
}

// Put streams `body` to the bucket. A body smaller than a part is sent in one `PutObject`, and a
// larger one in parts, several at a time, while the rest of it is still being read, so its size
// needn't be known up front and it can be larger than the 5 GiB one `PutObject` can take. Each
// request is sent from a buffer the SDK can rewind, so it retries one that fails, such as one R2
// rejects with a 429. Every request's payload is sent unsigned, so the SDK doesn't hash each one to sign it. TLS
// still protects them in transit.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	input := &transfermanager.UploadObjectInput{
		Body:   body,
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	}

	if size >= 0 {
		input.ContentLength = aws.Int64(size)
	}

	_, err := s.transfers.UploadObject(ctx, input)

	return err
}

// Stat returns the size of the object at `key`, or `store.ErrNotFound` if there's none.
func (s *Store) Stat(ctx context.Context, key string) (int64, error) {
	if s.config.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodHead, key)
		if err == nil {
			body.Close()
		}

		if err == nil || errors.Is(err, store.ErrNotFound) {
			return size, err
		}
	}

	output, err := s.s3Client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return 0, store.ErrNotFound
	} else if err != nil {
		return 0, err
	}

	return aws.ToInt64(output.ContentLength), nil
}

// read requests the object at `key` from the read endpoint. A `404 Not Found` is
// `store.ErrNotFound`, and any other failure is an error the caller falls back to the S3 API on.
func (s *Store) read(ctx context.Context, method string, key string) (io.ReadCloser, int64, error) {
	location := s.config.ReadEndpoint + (&url.URL{Path: "/" + s.key(key)}).EscapedPath()

	request, err := http.NewRequestWithContext(ctx, method, location, nil)
	if err != nil {
		return nil, 0, err
	}

	for name, value := range s.config.ReadHeaders {
		request.Header.Set(name, value)
	}

	response, err := s.readClient.Do(request)
	if err != nil {
		return nil, 0, err
	}

	switch {
	case response.StatusCode == http.StatusOK && response.ContentLength >= 0:
		return response.Body, response.ContentLength, nil

	case response.StatusCode == http.StatusNotFound:
		response.Body.Close()
		return nil, 0, store.ErrNotFound

	default:
		response.Body.Close()
		return nil, 0, fmt.Errorf("%s %s: %s", method, location, response.Status)
	}
}

func (s *Store) key(key string) string {
	return path.Join(s.config.Prefix, key)
}

// isNotFound reports whether an S3 request failed because there's no object at its key. It goes by
// the status code rather than the error type, because `GetObject` reports `NoSuchKey` but
// `HeadObject` has no body to name an error with, and S3-compatible services don't always agree on
// the names.
func isNotFound(err error) bool {
	var responseError *awshttp.ResponseError

	return errors.As(err, &responseError) && responseError.HTTPStatusCode() == http.StatusNotFound
}
