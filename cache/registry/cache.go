package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/orianna-ai/build-cache/store"
)

// Cache is a pull-through mirror of container registries. It answers the pull side of the
// registry API, fetching what it doesn't have from the upstream registry and keeping blobs and
// manifests in the store under their digests, so a pull that has been made before reads every
// layer from the store.
//
// A repository whose first path component is a host, as in `public.ecr.aws/supabase/postgres`, is
// mirrored from that host, and any other repository from Docker Hub, which is how Docker asks a
// `registry-mirrors` entry for Docker Hub images. A tag is resolved upstream on every pull, falling
// back to the digest it last resolved to when the upstream registry fails, as when it rate limits.
type Cache struct {
	// Logger logs requests that fail.
	Logger *slog.Logger

	// Store is where the cache keeps blobs and manifests, under `registry/`.
	Store store.Store

	// DefaultRegistry is the registry of repositories that don't name one. If it's empty, it's
	// Docker Hub.
	DefaultRegistry string

	// transports holds an authenticated transport to each upstream repository, by its name.
	transports sync.Map
}

// Serve answers registry requests on `listener` until `ctx` is done, then waits up to 10 seconds
// for the requests in flight to finish.
func (c *Cache) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: otelhttp.NewHandler(c, "build-cache")}

	go func() {
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			c.Logger.Warn("failed to shut down registry cache", slog.Any("error", err))
		}
	}()

	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

var (
	manifestPath = regexp.MustCompile(`^/v2/(.+)/manifests/([^/]+)$`)
	blobPath     = regexp.MustCompile(`^/v2/(.+)/blobs/([^/]+)$`)
)

// ServeHTTP answers a single registry request.
func (c *Cache) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Docker-Distribution-API-Version", "registry/2.0")

	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writeError(writer, http.StatusMethodNotAllowed, "UNSUPPORTED", "the mirror is read-only")
		return
	}

	var err error

	switch p := request.URL.Path; {
	case p == "/v2/" || p == "/v2":
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte("{}"))

	case manifestPath.MatchString(p):
		match := manifestPath.FindStringSubmatch(p)
		err = c.serveManifest(writer, request, match[1], match[2])

	case blobPath.MatchString(p):
		match := blobPath.FindStringSubmatch(p)
		err = c.serveBlob(writer, request, match[1], match[2])

	default:
		writeError(writer, http.StatusNotFound, "NAME_UNKNOWN", "not found")
	}

	if err == nil {
		return
	}

	c.Logger.Warn(
		"failed to serve request",
		slog.String("method", request.Method),
		slog.String("path", request.URL.Path),
		slog.Any("error", err),
	)

	var upstream *upstreamError
	if errors.As(err, &upstream) && upstream.status == http.StatusNotFound {
		code := "MANIFEST_UNKNOWN"
		if blobPath.MatchString(request.URL.Path) {
			code = "BLOB_UNKNOWN"
		}

		writeError(writer, http.StatusNotFound, code, err.Error())

		return
	}

	writeError(writer, http.StatusBadGateway, "UNAVAILABLE", err.Error())
}

// serveManifest answers a manifest request for `reference`, a tag or digest in `repository`.
func (c *Cache) serveManifest(
	writer http.ResponseWriter,
	request *http.Request,
	repository string,
	reference string,
) error {
	digest := reference
	if !isDigest(reference) {
		resolved, err := c.resolveTag(request, repository, reference)
		if err != nil {
			return err
		}

		digest = resolved
	}

	key := path.Join("registry", "manifests", digest)

	manifest, err := c.readAll(request.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		manifest, err = c.fetchManifest(request, repository, digest)
		if err == nil {
			c.put(key, bytes.NewReader(manifest), int64(len(manifest)))
		}
	}
	if err != nil {
		return err
	}

	writer.Header().Set("Content-Type", mediaType(manifest))
	writer.Header().Set("Content-Length", strconv.Itoa(len(manifest)))
	writer.Header().Set("Docker-Content-Digest", digest)

	if request.Method == http.MethodGet {
		_, _ = writer.Write(manifest)
	}

	return nil
}

// resolveTag returns the digest `tag` points at in `repository` upstream, and records it. If the
// upstream registry fails, it returns the digest it recorded most recently instead, or if it has
// none, asks upstream again with retries.
func (c *Cache) resolveTag(request *http.Request, repository string, tag string) (string, error) {
	prefix := path.Join("registry", "tags", c.upstreamName(repository), tag) + "/"

	head := func(attempts int) (string, error) {
		response, err := c.upstream(request, http.MethodHead, repository, "manifests", tag, attempts)
		if err != nil {
			return "", err
		}
		response.Body.Close()

		digest := response.Header.Get("Docker-Content-Digest")
		if !isDigest(digest) {
			return "", fmt.Errorf("upstream answered %s:%s without a digest", repository, tag)
		}

		c.put(prefix+digest, strings.NewReader(""), 0)

		return digest, nil
	}

	digest, err := head(1)
	if err == nil {
		return digest, nil
	}

	var newest *store.Entry
	for entry, listErr := range c.Store.List(request.Context(), prefix) {
		if listErr != nil {
			return "", errors.Join(err, listErr)
		}

		if newest == nil || entry.Modified.After(newest.Modified) {
			newest = &entry
		}
	}

	if newest == nil {
		return head(upstreamAttempts)
	}

	c.Logger.Warn(
		"resolved a tag from the store, because the upstream registry failed",
		slog.String("repository", repository),
		slog.String("tag", tag),
		slog.Any("error", err),
	)

	return strings.TrimPrefix(newest.Key, prefix), nil
}

// fetchManifest fetches the manifest at `digest` in `repository` from upstream, and checks it
// matches its digest.
func (c *Cache) fetchManifest(
	request *http.Request,
	repository string,
	digest string,
) ([]byte, error) {
	response, err := c.upstream(
		request,
		http.MethodGet,
		repository,
		"manifests",
		digest,
		upstreamAttempts,
	)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	manifest, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}

	if sha256Digest(manifest) != digest {
		return nil, fmt.Errorf("upstream manifest doesn't match its digest %s", digest)
	}

	return manifest, nil
}

// serveBlob answers a blob request for `digest` in `repository`, from the store if it has it, or
// else streamed from upstream while it's copied to a temporary file, which is stored once the
// whole blob has arrived and matched its digest.
func (c *Cache) serveBlob(
	writer http.ResponseWriter,
	request *http.Request,
	repository string,
	digest string,
) error {
	if !isDigest(digest) {
		writeError(writer, http.StatusBadRequest, "DIGEST_INVALID", "not a sha256 digest")
		return nil
	}

	key := path.Join("registry", "blobs", digest)

	if request.Method == http.MethodHead {
		size, err := c.Store.Stat(request.Context(), key)
		if errors.Is(err, store.ErrNotFound) {
			response, err := c.upstream(
				request,
				http.MethodHead,
				repository,
				"blobs",
				digest,
				upstreamAttempts,
			)
			if err != nil {
				return err
			}
			response.Body.Close()

			size = response.ContentLength
		} else if err != nil {
			return err
		}

		writeBlobHeaders(writer, digest, size)

		return nil
	}

	body, size, err := c.Store.Get(request.Context(), key)
	if err == nil {
		defer body.Close()

		writeBlobHeaders(writer, digest, size)

		if _, err := io.Copy(writer, body); err != nil {
			c.Logger.Warn("failed to send blob", slog.String("key", key), slog.Any("error", err))
		}

		return nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}

	response, err := c.upstream(request, http.MethodGet, repository, "blobs", digest, upstreamAttempts)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	file, err := os.CreateTemp("", "build-cache-blob-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	writeBlobHeaders(writer, digest, response.ContentLength)

	hash := sha256.New()

	if _, err := io.Copy(io.MultiWriter(writer, file, hash), response.Body); err != nil {
		c.Logger.Warn("failed to send blob", slog.String("key", key), slog.Any("error", err))
		return nil
	}

	if "sha256:"+hex.EncodeToString(hash.Sum(nil)) != digest {
		c.Logger.Warn("upstream blob doesn't match its digest", slog.String("digest", digest))
		return nil
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil
	}

	info, err := file.Stat()
	if err != nil {
		return nil
	}

	c.put(key, file, info.Size())

	return nil
}

// upstreamAttempts is how many times a request is sent upstream while the upstream registry rate
// limits it, waiting twice as long after each, from half a second.
const upstreamAttempts = 6

// upstream sends a request for the `kind` ("manifests" or "blobs") at `reference` in `repository`
// to its upstream registry, passing on the request's `Accept` header, and returns the response if
// it's a success. A `429 Too Many Requests` is retried, up to `attempts` tries in all.
func (c *Cache) upstream(
	request *http.Request,
	method string,
	repository string,
	kind string,
	reference string,
	attempts int,
) (*http.Response, error) {
	repo, err := name.NewRepository(c.upstreamName(repository))
	if err != nil {
		return nil, err
	}

	roundTripper, err := c.transport(request.Context(), repo)
	if err != nil {
		return nil, err
	}

	url := fmt.Sprintf(
		"%s://%s/v2/%s/%s/%s",
		repo.Registry.Scheme(),
		repo.RegistryStr(),
		repo.RepositoryStr(),
		kind,
		reference,
	)

	wait := 500 * time.Millisecond

	for attempt := 1; ; attempt++ {
		upstreamRequest, err := http.NewRequestWithContext(request.Context(), method, url, nil)
		if err != nil {
			return nil, err
		}

		if accept := request.Header.Values("Accept"); len(accept) > 0 {
			upstreamRequest.Header["Accept"] = accept
		}

		response, err := (&http.Client{Transport: roundTripper}).Do(upstreamRequest)
		if err != nil {
			return nil, err
		}

		if response.StatusCode == http.StatusOK {
			return response, nil
		}

		response.Body.Close()

		if response.StatusCode != http.StatusTooManyRequests || attempt >= attempts {
			return nil, &upstreamError{status: response.StatusCode, url: url}
		}

		select {
		case <-request.Context().Done():
			return nil, request.Context().Err()
		case <-time.After(wait):
		}

		wait *= 2
	}
}

// transport returns an anonymous transport to `repo` that is authorized to pull from it, made on
// first use and reused after, since making one asks the registry how it authenticates.
func (c *Cache) transport(ctx context.Context, repo name.Repository) (http.RoundTripper, error) {
	if roundTripper, ok := c.transports.Load(repo.Name()); ok {
		return roundTripper.(http.RoundTripper), nil
	}

	roundTripper, err := transport.NewWithContext(
		ctx,
		repo.Registry,
		authn.Anonymous,
		http.DefaultTransport,
		[]string{repo.Scope(transport.PullScope)},
	)
	if err != nil {
		return nil, err
	}

	actual, _ := c.transports.LoadOrStore(repo.Name(), roundTripper)

	return actual.(http.RoundTripper), nil
}

// upstreamName returns the name of the upstream repository that `repository` mirrors: itself if
// its first component is a registry host, or else the repository in the default registry.
func (c *Cache) upstreamName(repository string) string {
	host, _, found := strings.Cut(repository, "/")
	if found && (strings.ContainsAny(host, ".:") || host == "localhost") {
		return repository
	}

	registry := c.DefaultRegistry
	if registry == "" {
		registry = name.DefaultRegistry
	}

	return registry + "/" + repository
}

// readAll reads the whole entry at `key`.
func (c *Cache) readAll(ctx context.Context, key string) ([]byte, error) {
	body, _, err := c.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	return io.ReadAll(body)
}

// put stores the `size` bytes read from `body` at `key`, logging rather than returning an error,
// since what was fetched is served whether or not it could be stored.
func (c *Cache) put(key string, body io.Reader, size int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if err := c.Store.Put(ctx, key, body, size); err != nil {
		c.Logger.Warn("failed to store", slog.String("key", key), slog.Any("error", err))
	}
}

// upstreamError is an upstream registry's answer that wasn't a success.
type upstreamError struct {
	status int
	url    string
}

func (e *upstreamError) Error() string {
	return fmt.Sprintf("upstream answered %s with %d %s", e.url, e.status, http.StatusText(e.status))
}

// writeBlobHeaders writes the headers of a blob response.
func writeBlobHeaders(writer http.ResponseWriter, digest string, size int64) {
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Docker-Content-Digest", digest)

	if size >= 0 {
		writer.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
}

// writeError writes a registry API error.
func writeError(writer http.ResponseWriter, status int, code string, message string) {
	body, _ := json.Marshal(map[string]any{
		"errors": []map[string]string{{"code": code, "message": message}},
	})

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(body)
}

// mediaType returns the media type `manifest` declares, or if it declares none, the OCI media type
// its shape implies.
func mediaType(manifest []byte) string {
	var fields struct {
		MediaType string          `json:"mediaType"`
		Manifests json.RawMessage `json:"manifests"`
	}

	_ = json.Unmarshal(manifest, &fields)

	switch {
	case fields.MediaType != "":
		return fields.MediaType
	case fields.Manifests != nil:
		return "application/vnd.oci.image.index.v1+json"
	default:
		return "application/vnd.oci.image.manifest.v1+json"
	}
}

var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// isDigest reports whether `reference` is a sha256 digest rather than a tag.
func isDigest(reference string) bool {
	return digestPattern.MatchString(reference)
}

// sha256Digest returns the sha256 digest of `content`.
func sha256Digest(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}
