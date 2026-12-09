package llvm

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/zeebo/blake3"

	casv1 "github.com/orianna-ai/build-cache/api/compilation_cache_service/cas/v1"
	"github.com/orianna-ai/build-cache/store"
)

// hashSize is the size of a BLAKE3 hash, which is what LLVM's CAS identifies objects by.
const hashSize = 32

// idPrefix starts the string form of an id, which is how LLVM writes one: `llvmcas://<hex>`.
const idPrefix = "llvmcas://"

// casId identifies an object in the CAS by the BLAKE3 hash of its contents.
type casId [hashSize]byte

// parseId reads an id in either of the forms clients send: the raw hash, or its `llvmcas://<hex>`
// string form.
func parseId(value []byte) (casId, error) {
	if len(value) == hashSize {
		return casId(value), nil
	}

	hash, err := hex.DecodeString(strings.TrimPrefix(string(value), idPrefix))
	if err != nil || len(hash) != hashSize {
		return casId{}, fmt.Errorf("%q is not a CAS id", value)
	}

	return casId(hash), nil
}

// String is the `llvmcas://<hex>` form LLVM writes an id in.
func (i casId) String() string {
	return idPrefix + hex.EncodeToString(i[:])
}

// casService serves `CASDBService`, the store of compilation outputs. An object is a blob of data
// and the ids of the objects it references, and its id is the hash of both, so Xcode can verify
// what it reads and the same output is only ever stored once.
//
// An object is stored exactly the way LLVM hashes it: the number of references, each reference's
// hash, the size of the data, and then the data, with every number a little-endian `uint64`. Its
// id is the BLAKE3 hash of what's stored, so every object is checked against its id as it's read
// back, and a corrupt one is an error rather than a wrong compilation. Objects are immutable, so a
// corrupt one would never be replaced, and it's deleted when it's found instead, so that the next
// build to produce it stores it again.
type casService struct {
	casv1.UnimplementedCASDBServiceServer
	*Cache
}

// Get returns an object's data and references.
func (c *casService) Get(
	ctx context.Context,
	request *casv1.CASGetRequest,
) (*casv1.CASGetResponse, error) {
	id, err := parseId(request.GetCasId().GetId())
	if err != nil {
		return casGetError(err), nil
	}

	references, blob, err := c.load(ctx, id, request.GetWriteToDisk())
	if errors.Is(err, store.ErrNotFound) {
		return &casv1.CASGetResponse{Outcome: casv1.CASGetResponse_OBJECT_NOT_FOUND}, nil
	} else if err != nil {
		c.Logger.Warn("failed to get object", slog.String("id", id.String()), slog.Any("error", err))
		return casGetError(err), nil
	}

	object := &casv1.CASObject{
		Blob:       blob,
		References: []*casv1.CASDataID{},
	}

	for _, reference := range references {
		object.References = append(object.References, &casv1.CASDataID{Id: []byte(reference.String())})
	}

	return &casv1.CASGetResponse{
		Contents: &casv1.CASGetResponse_Data{Data: object},
		Outcome:  casv1.CASGetResponse_SUCCESS,
	}, nil
}

// Load returns an object's data, without its references.
func (c *casService) Load(
	ctx context.Context,
	request *casv1.CASLoadRequest,
) (*casv1.CASLoadResponse, error) {
	id, err := parseId(request.GetCasId().GetId())
	if err != nil {
		return casLoadError(err), nil
	}

	_, blob, err := c.load(ctx, id, request.GetWriteToDisk())
	if errors.Is(err, store.ErrNotFound) {
		return &casv1.CASLoadResponse{Outcome: casv1.CASLoadResponse_OBJECT_NOT_FOUND}, nil
	} else if err != nil {
		c.Logger.Warn("failed to load object", slog.String("id", id.String()), slog.Any("error", err))
		return casLoadError(err), nil
	}

	return &casv1.CASLoadResponse{
		Contents: &casv1.CASLoadResponse_Data{Data: &casv1.CASBlob{Blob: blob}},
		Outcome:  casv1.CASLoadResponse_SUCCESS,
	}, nil
}

// Put stores an object with references, and returns its id.
func (c *casService) Put(
	ctx context.Context,
	request *casv1.CASPutRequest,
) (*casv1.CASPutResponse, error) {
	references := []casId{}

	for _, reference := range request.GetData().GetReferences() {
		id, err := parseId(reference.GetId())
		if err != nil {
			return casPutError(err), nil
		}

		references = append(references, id)
	}

	id, err := c.store(ctx, references, request.GetData().GetBlob())
	if err != nil {
		c.Logger.Warn("failed to put object", slog.Any("error", err))
		return casPutError(err), nil
	}

	return &casv1.CASPutResponse{
		Contents: &casv1.CASPutResponse_CasId{CasId: &casv1.CASDataID{Id: []byte(id.String())}},
	}, nil
}

// Save stores an object without references, and returns its id.
func (c *casService) Save(
	ctx context.Context,
	request *casv1.CASSaveRequest,
) (*casv1.CASSaveResponse, error) {
	id, err := c.store(ctx, nil, request.GetData().GetBlob())
	if err != nil {
		c.Logger.Warn("failed to save object", slog.Any("error", err))
		return casSaveError(err), nil
	}

	return &casv1.CASSaveResponse{
		Contents: &casv1.CASSaveResponse_CasId{CasId: &casv1.CASDataID{Id: []byte(id.String())}},
	}, nil
}

// load reads the object with an `id` and returns its references and its data. The data is
// returned inline, or in a temporary file if `writeToDisk`.
func (c *casService) load(
	ctx context.Context,
	id casId,
	writeToDisk bool,
) ([]casId, *casv1.CASBytes, error) {
	body, size, err := c.Store.Get(ctx, objectKey(id))
	if err != nil {
		return nil, nil, err
	}
	defer body.Close()

	if size < headerSize(0) {
		err := fmt.Errorf("%s is corrupt: %d bytes", id, size)
		return nil, nil, errors.Join(err, c.Store.Delete(ctx, objectKey(id)))
	}

	hasher := blake3.New()
	reader := io.TeeReader(body, hasher)

	var count uint64
	if err := binary.Read(reader, binary.LittleEndian, &count); err != nil {
		return nil, nil, err
	}

	if count > uint64(size)/hashSize || headerSize(int(count)) > size {
		err := fmt.Errorf("%s is corrupt: %d references in %d bytes", id, count, size)
		return nil, nil, errors.Join(err, c.Store.Delete(ctx, objectKey(id)))
	}

	references := make([]casId, count)
	if err := binary.Read(reader, binary.LittleEndian, references); err != nil {
		return nil, nil, err
	}

	var dataSize uint64
	if err := binary.Read(reader, binary.LittleEndian, &dataSize); err != nil {
		return nil, nil, err
	}

	if headerSize(len(references))+int64(dataSize) != size {
		err := fmt.Errorf("%s is corrupt: %d bytes of data in %d bytes", id, dataSize, size)
		return nil, nil, errors.Join(err, c.Store.Delete(ctx, objectKey(id)))
	}

	blob, err := c.read(reader, int64(dataSize), writeToDisk)
	if err != nil {
		return nil, nil, err
	}

	if !bytes.Equal(hasher.Sum(nil), id[:]) {
		if path := blob.GetFilePath(); path != "" {
			os.Remove(path)
		}

		err := fmt.Errorf("%s is corrupt: its contents don't match its id", id)
		return nil, nil, errors.Join(err, c.Store.Delete(ctx, objectKey(id)))
	}

	return references, blob, nil
}

// read reads `size` bytes of data inline, or into a temporary file if `writeToDisk`.
func (c *casService) read(reader io.Reader, size int64, writeToDisk bool) (*casv1.CASBytes, error) {
	if !writeToDisk {
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, err
		}

		return &casv1.CASBytes{Contents: &casv1.CASBytes_Data{Data: data}}, nil
	}

	if c.TempDir != "" {
		if err := os.MkdirAll(c.TempDir, 0o755); err != nil {
			return nil, err
		}
	}

	file, err := os.CreateTemp(c.TempDir, "object-*")
	if err != nil {
		return nil, err
	}

	_, err = io.CopyN(file, reader, size)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		os.Remove(file.Name())
		return nil, err
	}

	return &casv1.CASBytes{Contents: &casv1.CASBytes_FilePath{FilePath: file.Name()}}, nil
}

// store writes an object with `references` and the data in `blob`, and returns its id. The data is
// streamed from its file if Xcode sent a path rather than the bytes, which it's read twice for:
// once to hash it, because the id is the key it's stored under, and once to store it. The object is
// passed to the store as a reader it can rewind, so a failed upload can be retried.
func (c *casService) store(
	ctx context.Context,
	references []casId,
	blob *casv1.CASBytes,
) (casId, error) {
	var data io.ReaderAt
	var dataSize int64

	switch contents := blob.GetContents().(type) {
	case *casv1.CASBytes_Data:
		data = bytes.NewReader(contents.Data)
		dataSize = int64(len(contents.Data))

	case *casv1.CASBytes_FilePath:
		file, err := os.Open(contents.FilePath)
		if err != nil {
			return casId{}, err
		}
		defer file.Close()

		info, err := file.Stat()
		if err != nil {
			return casId{}, err
		}

		data = file
		dataSize = info.Size()

	default:
		return casId{}, errors.New("object has no data")
	}

	header := encodeHeader(references, dataSize)
	object := io.NewSectionReader(objectReader{header, data}, 0, int64(len(header))+dataSize)

	hasher := blake3.New()

	if _, err := io.Copy(hasher, object); err != nil {
		return casId{}, err
	}

	if _, err := object.Seek(0, io.SeekStart); err != nil {
		return casId{}, err
	}

	id := casId(hasher.Sum(nil))

	if err := c.Store.Put(ctx, objectKey(id), object, object.Size()); err != nil {
		return id, err
	}

	return id, nil
}

// objectReader reads an object as its header followed by its data.
type objectReader struct {
	header []byte
	data   io.ReaderAt
}

// ReadAt reads from the header, the data, or both, as `offset` and the length of `p` span them.
func (r objectReader) ReadAt(p []byte, offset int64) (int, error) {
	n := 0

	if offset < int64(len(r.header)) {
		n = copy(p, r.header[offset:])
		if n == len(p) {
			return n, nil
		}
	}

	m, err := r.data.ReadAt(p[n:], offset+int64(n)-int64(len(r.header)))

	return n + m, err
}

// encodeHeader encodes everything that's stored before an object's data.
func encodeHeader(references []casId, dataSize int64) []byte {
	header := make([]byte, 0, headerSize(len(references)))
	header = binary.LittleEndian.AppendUint64(header, uint64(len(references)))

	for _, reference := range references {
		header = append(header, reference[:]...)
	}

	return binary.LittleEndian.AppendUint64(header, uint64(dataSize))
}

// headerSize is the size of the header of an object with `references` references.
func headerSize(references int) int64 {
	return 8 + int64(references)*hashSize + 8
}

// objectKey is the key an object is stored under.
func objectKey(id casId) string {
	return "llvm/cas/" + hex.EncodeToString(id[:])
}

// casGetError is a `Get` response that reports `err` to Xcode.
func casGetError(err error) *casv1.CASGetResponse {
	return &casv1.CASGetResponse{
		Contents: &casv1.CASGetResponse_Error{Error: &casv1.ResponseError{Description: err.Error()}},
		Outcome:  casv1.CASGetResponse_ERROR,
	}
}

// casLoadError is a `Load` response that reports `err` to Xcode.
func casLoadError(err error) *casv1.CASLoadResponse {
	return &casv1.CASLoadResponse{
		Contents: &casv1.CASLoadResponse_Error{Error: &casv1.ResponseError{Description: err.Error()}},
		Outcome:  casv1.CASLoadResponse_ERROR,
	}
}

// casPutError is a `Put` response that reports `err` to Xcode.
func casPutError(err error) *casv1.CASPutResponse {
	return &casv1.CASPutResponse{
		Contents: &casv1.CASPutResponse_Error{Error: &casv1.ResponseError{Description: err.Error()}},
	}
}

// casSaveError is a `Save` response that reports `err` to Xcode.
func casSaveError(err error) *casv1.CASSaveResponse {
	return &casv1.CASSaveResponse{
		Contents: &casv1.CASSaveResponse_Error{Error: &casv1.ResponseError{Description: err.Error()}},
	}
}
