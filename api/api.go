// Package api holds the Xcode compilation cache protocol, copied unchanged from
// `llvm/lib/RemoteCachingService/RemoteCacheProto` in https://github.com/swiftlang/llvm-project.
// Xcode speaks it over the Unix socket in `COMPILATION_CACHE_REMOTE_SERVICE_PATH`.
package api

//go:generate go run github.com/bufbuild/buf/cmd/buf@v1.75.0 generate --template ../buf.gen.yaml
