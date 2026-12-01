# build-cache

A remote build cache backed by an S3-compatible bucket, such as Cloudflare R2. It runs next to a
build and serves the bucket to each build tool in the protocol that tool speaks:

- **Xcode**: LLVM's compilation-cache protocol (gRPC) on a Unix socket.
- **ccache, Gradle and Bazel**: an HTTP cache (`GET`, `HEAD`, `PUT`, `DELETE`) on a local port.

## Install

```sh
go install github.com/orianna-ai/build-cache@latest
```

## Run

Credentials come from the standard AWS environment variables.

```sh
AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... build-cache \
	-bucket omni-cache \
	-endpoint https://<account>.r2.cloudflarestorage.com \
	-prefix orianna-ai/orianna
```

| Flag | Default | |
|---|---|---|
| `-bucket` | | Bucket to store the cache in. Required. |
| `-endpoint` | AWS | URL of an S3-compatible service. |
| `-http_address` | `127.0.0.1:12321` | Address of the HTTP cache; empty to turn it off. |
| `-max_connections` | `256` | Concurrent connections to the storage service. |
| `-prefix` | | Prefix of every key, so several caches can share a bucket. |
| `-region` | `auto` | Region of the bucket. |
| `-xcode_socket` | `~/.build-cache/xcode.sock` | Socket of the Xcode cache; empty to turn it off. |

## Use

**Xcode**: set these build settings, for example in an `.xcconfig`:

```
COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = $(HOME)/.build-cache/xcode.sock
```

**ccache**:

```sh
export CCACHE_REMOTE_STORAGE="http://127.0.0.1:12321/ccache"
```

**Gradle**, in `settings.gradle`:

```groovy
buildCache {
    remote(HttpBuildCache) {
        url = "http://127.0.0.1:12321/gradle/"
        allowInsecureProtocol = true
        push = true
    }
}
```

## Develop

```sh
go build ./...
go test ./...
go generate ./api  # after changing the protos
```

The protos in `api/` are copied unchanged from
[`swiftlang/llvm-project`](https://github.com/swiftlang/llvm-project/tree/next/llvm/lib/RemoteCachingService/RemoteCacheProto)
(Apache-2.0 WITH LLVM-exception).
