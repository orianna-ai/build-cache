// Package cache serves a `store.Store` to build tools. Every build tool speaks its own protocol, so
// there's a `Cache` for each: `llvm` for Xcode and the rest of LLVM's toolchain, and `http` for
// ccache, Gradle and Bazel. They can all share one store, because each keeps its entries under its
// own keys.
package cache

import (
	"context"
	"net"
)

// Cache serves a store to a build tool in the protocol that tool speaks.
type Cache interface {
	// Serve answers requests on `listener` until `ctx` is done, then stops.
	Serve(ctx context.Context, listener net.Listener) error
}
