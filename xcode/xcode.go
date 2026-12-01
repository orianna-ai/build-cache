// Package xcode serves the compilation cache that Xcode's `COMPILATION_CACHE_ENABLE_PLUGIN` talks
// to over the gRPC socket in `COMPILATION_CACHE_REMOTE_SERVICE_PATH`. It's two services from
// LLVM's remote caching protocol: a content-addressed store of objects (`CAS`), and a key-value
// store that maps the key of a compilation to the objects it produced (`KeyValue`).
package xcode

import (
	"encoding/hex"
	"fmt"
	"strings"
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

func (i casId) String() string {
	return idPrefix + hex.EncodeToString(i[:])
}
