package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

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

	// ReadEndpoint is where entries are read from before the S3 API is tried, if it's set.
	ReadEndpoint string

	readClient *http.Client
	readKey    string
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

	client := awss3.NewFromConfig(awsConfig, func(options *awss3.Options) {
		if config.Endpoint != "" {
			options.BaseEndpoint = aws.String(config.Endpoint)
			options.UsePathStyle = true
		}
	})

	store := &Store{
		Bucket:       config.Bucket,
		Client:       client,
		Prefix:       config.Prefix,
		ReadEndpoint: strings.TrimSuffix(config.ReadEndpoint, "/"),
	}

	if store.ReadEndpoint != "" {
		credentials, err := awsConfig.Credentials.Retrieve(ctx)
		if err != nil {
			return nil, err
		}

		// Compression stays off so a response's `Content-Length` is the entry's size.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DisableCompression = true
		transport.MaxConnsPerHost = config.MaxConnections
		transport.MaxIdleConnsPerHost = config.MaxConnections

		store.readClient = &http.Client{Transport: transport}
		store.readKey = credentials.SecretAccessKey
	}

	return store, nil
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
// request to the read endpoint or a single `GetObject`, so a hit and a miss each cost one request,
// unless the read endpoint fails and it falls back to the S3 API.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if s.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodGet, key)
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return body, size, err
		}
	}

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

// Put streams `body` to the bucket. The payload is sent unsigned, so the SDK doesn't read the whole
// body to sign its SHA-256 before sending it. TLS still protects it in transit. The SDK retries a
// failed upload, such as one R2 rejects with a 429, by rewinding the body, so a body that can't be
// rewound is spooled to a temporary file first.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	if _, ok := body.(io.ReadSeeker); !ok {
		file, err := os.CreateTemp("", "build-cache-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()

		if _, err := io.CopyN(file, body, size); err != nil {
			return err
		}

		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}

		body = file
	}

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
	if s.ReadEndpoint != "" {
		body, size, err := s.read(ctx, http.MethodHead, key)
		if err == nil {
			body.Close()
		}

		if err == nil || errors.Is(err, store.ErrNotFound) {
			return size, err
		}
	}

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

// read requests the object at `key` from the read endpoint. A `404 Not Found` is
// `store.ErrNotFound`, and any other failure is an error the caller falls back to the S3 API on.
func (s *Store) read(ctx context.Context, method string, key string) (io.ReadCloser, int64, error) {
	location := s.ReadEndpoint + (&url.URL{Path: "/" + s.key(key)}).EscapedPath()

	request, err := http.NewRequestWithContext(ctx, method, location, nil)
	if err != nil {
		return nil, 0, err
	}

	request.Header.Set("x-build-cache-key", s.readKey)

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
