package bazel

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/zeebo/blake3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	assetv1 "github.com/bazelbuild/remote-apis/build/bazel/remote/asset/v1"
	executionv2 "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"github.com/orianna-ai/build-cache/store"
)

// The qualifiers Bazel sends with a download: the checksum the file must have, in the form of a
// Subresource Integrity value, a header to send with every request for it, and a header to send
// with the request for one of its URLs, named by the URL's position.
const (
	checksumQualifier  = "checksum.sri"
	headerQualifier    = "http_header:"
	headerURLQualifier = "http_header_url:"
)

// checksum is the hash a download must have.
type checksum struct {
	// algorithm is the name of the hash function, as a Subresource Integrity value writes it.
	algorithm string

	// hash is the hash, in hex.
	hash string
}

// parseChecksum reads a Subresource Integrity value, `{algorithm}-{base64 hash}`.
func parseChecksum(value string) (checksum, error) {
	algorithm, encoded, found := strings.Cut(value, "-")
	if !found || newHash(algorithm) == nil {
		return checksum{}, fmt.Errorf("%q is not a checksum of a supported kind", value)
	}

	sum, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(sum) != newHash(algorithm).Size() {
		return checksum{}, fmt.Errorf("%q is not a checksum", value)
	}

	return checksum{algorithm: algorithm, hash: hex.EncodeToString(sum)}, nil
}

// newHash is the hash function a Subresource Integrity value names, or nil for one Bazel doesn't
// write.
func newHash(algorithm string) hash.Hash {
	switch algorithm {
	case "blake3":
		return blake3.New()
	case "sha1":
		return sha1.New()
	case "sha256":
		return sha256.New()
	case "sha384":
		return sha512.New384()
	case "sha512":
		return sha512.New()
	default:
		return nil
	}
}

// checksumKey is where the store keeps the SHA-256 hash of the file with a checksum of another
// kind, which is how such a file is found among the blobs without downloading it.
func checksumKey(sum checksum) string {
	return path.Join("http", "bazel", "sri", sum.algorithm, sum.hash)
}

// fetchService serves the Remote Asset API's `Fetch`, which Bazel downloads the files of external
// repositories through with `--experimental_remote_downloader`. It answers with the digest of the
// file among the blobs, which Bazel then reads over `ByteStream` and checks against the checksum
// itself.
//
// A file whose checksum Bazel knows is the same file wherever it comes from, so once it's a blob
// it's answered without a request to any of its URLs. A file without a checksum is downloaded
// every time, as Bazel does itself, since nothing says the file at a URL is still the one stored.
//
// A file that can't be downloaded from any of its URLs fails the request, and Bazel downloads it
// itself, with its own credentials and retries, given `--experimental_remote_downloader_local_fallback`.
type fetchService struct {
	assetv1.UnimplementedFetchServer
	*Cache
}

func (f *fetchService) FetchBlob(
	ctx context.Context,
	request *assetv1.FetchBlobRequest,
) (*assetv1.FetchBlobResponse, error) {
	if function := request.GetDigestFunction(); function != executionv2.DigestFunction_UNKNOWN && function != executionv2.DigestFunction_SHA256 {
		return nil, status.Errorf(codes.InvalidArgument, "blobs are named for SHA-256 hashes, not %s", function)
	}

	if len(request.GetUris()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "nothing to download")
	}

	var (
		want    *checksum
		headers = http.Header{}
		// urlHeaders are the headers to send with the request for the URL at each position.
		urlHeaders = map[int]http.Header{}
	)

	for _, qualifier := range request.GetQualifiers() {
		name, value := qualifier.GetName(), qualifier.GetValue()

		if name == checksumQualifier {
			sum, err := parseChecksum(value)
			if err != nil {
				return nil, status.Error(codes.InvalidArgument, err.Error())
			}

			want = &sum
		} else if header, found := strings.CutPrefix(name, headerURLQualifier); found {
			position, header, _ := strings.Cut(header, ":")

			index, err := strconv.Atoi(position)
			if err != nil {
				return nil, status.Errorf(codes.InvalidArgument, "%q doesn't name a URL", name)
			}

			if urlHeaders[index] == nil {
				urlHeaders[index] = http.Header{}
			}

			urlHeaders[index].Add(header, value)
		} else if header, found := strings.CutPrefix(name, headerQualifier); found {
			headers.Add(header, value)
		}
	}

	if want != nil {
		if digest := f.find(ctx, *want); digest != nil {
			return &assetv1.FetchBlobResponse{Uri: request.GetUris()[0], BlobDigest: digest}, nil
		}
	}

	if timeout := request.GetTimeout(); timeout != nil {
		var cancel context.CancelFunc

		ctx, cancel = context.WithTimeout(ctx, timeout.AsDuration())
		defer cancel()
	}

	var errs []error

	for index, uri := range request.GetUris() {
		header := headers.Clone()
		for name, values := range urlHeaders[index] {
			header[name] = values
		}

		digest, err := f.download(ctx, uri, header, want)
		if err == nil {
			return &assetv1.FetchBlobResponse{Uri: uri, BlobDigest: digest}, nil
		}

		errs = append(errs, fmt.Errorf("%s: %w", uri, err))
	}

	return nil, status.Error(codes.NotFound, errors.Join(errs...).Error())
}

// find answers with the digest of the stored blob that has checksum `want`, or nil if there's
// none.
func (f *fetchService) find(ctx context.Context, want checksum) *executionv2.Digest {
	blobHash := want.hash

	if want.algorithm != "sha256" {
		entry, _, err := f.Store.Get(ctx, checksumKey(want))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				f.Logger.Warn("failed to find checksum", slog.String("hash", want.hash), slog.Any("error", err))
			}

			return nil
		}
		defer entry.Close()

		data, err := io.ReadAll(io.LimitReader(entry, sha256.Size*2+1))
		if err != nil || !validHash(string(data)) {
			return nil
		}

		blobHash = string(data)
	}

	size, err := f.Store.Stat(ctx, blobKey(blobHash))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			f.Logger.Warn("failed to find blob", slog.String("hash", blobHash), slog.Any("error", err))
		}

		return nil
	}

	return &executionv2.Digest{Hash: blobHash, SizeBytes: size}
}

// download downloads the file at `uri`, checks it against `want` if there is one, and stores it as
// a blob. The file is written to disk on the way, since a blob can't be stored before its hash is
// known.
func (f *fetchService) download(
	ctx context.Context,
	uri string,
	header http.Header,
	want *checksum,
) (*executionv2.Digest, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}

	if scheme := request.URL.Scheme; scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("can't download over %q", scheme)
	}

	for name, values := range header {
		request.Header[http.CanonicalHeaderKey(name)] = values
	}

	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("got %s", response.Status)
	}

	file, err := os.CreateTemp("", "build-cache-download-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()

	blobHash := sha256.New()
	hashes := []io.Writer{file, blobHash}

	var wantHash hash.Hash
	if want != nil && want.algorithm != "sha256" {
		wantHash = newHash(want.algorithm)
		hashes = append(hashes, wantHash)
	}

	size, err := io.Copy(io.MultiWriter(hashes...), response.Body)
	if err != nil {
		return nil, err
	}

	digest := &executionv2.Digest{Hash: hex.EncodeToString(blobHash.Sum(nil)), SizeBytes: size}

	if want != nil {
		got := digest.GetHash()
		if wantHash != nil {
			got = hex.EncodeToString(wantHash.Sum(nil))
		}

		if got != want.hash {
			return nil, fmt.Errorf("%s checksum is %s, not %s", want.algorithm, got, want.hash)
		}
	}

	if size == 0 {
		return digest, nil
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	if err := f.Store.Put(ctx, blobKey(digest.GetHash()), file, size); err != nil {
		return nil, err
	}

	if wantHash != nil {
		// Without this the file is still a blob, and is only downloaded again by the next build
		// that asks for it.
		if err := f.Store.Put(ctx, checksumKey(*want), strings.NewReader(digest.GetHash()), int64(len(digest.GetHash()))); err != nil {
			f.Logger.Warn("failed to store checksum", slog.String("hash", want.hash), slog.Any("error", err))
		}
	}

	return digest, nil
}
