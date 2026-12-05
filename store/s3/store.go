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
	transfermanagertypes "github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orianna-ai/build-cache/store"
)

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
			options.GetObjectType = transfermanagertypes.GetObjectRanges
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

// Get opens the object at `key`, or returns `store.ErrNotFound` if there's none. It reads from the
// read endpoint in one request, and if there's no read endpoint or it fails, from the S3 API, where
// a large object is downloaded in byte ranges, several at a time, as it's read.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if s.config.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodGet, key)
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return body, size, err
		}
	}

	output, err := s.transfers.GetObject(ctx, &transfermanager.GetObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(s.key(key)),
	})

	if isNotFound(err) {
		return nil, 0, store.ErrNotFound
	} else if err != nil {
		return nil, 0, err
	}

	return io.NopCloser(output.Body), aws.ToInt64(output.ContentLength), nil
}

// Create uploads `body` like `Put`, but on the condition that there's no object at `key`
// (`If-None-Match: *`), so an object that's already there is kept and not written again. S3 rejects
// the upload with a 412 if there is one, and with a 409 if another conditional upload of the key is
// in progress. R2 rejects one with a 429 while other clients write the same object, which they do
// at once for the same content, and the SDK's retries can run out. Either way the key may be
// stored, so it's checked, and the upload succeeds if it is.
func (s *Store) Create(ctx context.Context, key string, body io.Reader, size int64) error {
	err := s.upload(ctx, key, body, size, aws.String("*"))

	switch statusCode(err) {
	case http.StatusPreconditionFailed:
		return nil

	case http.StatusConflict, http.StatusTooManyRequests:
		if _, statErr := s.Stat(ctx, key); statErr == nil {
			return nil
		}
	}

	return err
}

// Put streams `body` to the bucket, replacing any object at `key`.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	return s.upload(ctx, key, body, size, nil)
}

// upload streams `body` to the bucket. A body of up to 16 MiB is sent in one `PutObject`, and a
// larger one in parts, several at a time, as it's read, so its size needn't be known and it can be
// larger than the 5 GiB a `PutObject` can take. Every request is sent from a buffer, so the SDK can
// retry one that fails, such as one R2 rejects with a 429. An upload in parts only checks
// `ifNoneMatch` when it completes, after the parts are sent.
func (s *Store) upload(ctx context.Context, key string, body io.Reader, size int64, ifNoneMatch *string) error {
	input := &transfermanager.UploadObjectInput{
		Body:        body,
		Bucket:      aws.String(s.config.Bucket),
		IfNoneMatch: ifNoneMatch,
		Key:         aws.String(s.key(key)),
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
	return statusCode(err) == http.StatusNotFound
}

// statusCode returns the HTTP status of the response an S3 request failed with, or 0 if it didn't
// fail with one.
func statusCode(err error) int {
	var responseError *awshttp.ResponseError
	if errors.As(err, &responseError) {
		return responseError.HTTPStatusCode()
	}

	return 0
}
