# build-cache

A remote build cache. It runs next to a build and serves a store, such as an S3 or Cloudflare R2
bucket, to each build tool in the protocol that tool speaks:

- **Xcode**: LLVM's compilation cache (gRPC) on a Unix socket.
- **ccache, Gradle and Bazel**: an HTTP cache (`GET`, `HEAD`, `PUT`, `DELETE`) on a local port.

## Install

```sh
go install github.com/orianna-ai/build-cache@latest
```

## Run

Pick a store with a subcommand, and configure it with that subcommand's flags. S3 credentials
come from the standard AWS environment variables. For Cloudflare R2, use the `s3` store with the
account's endpoint and R2's `auto` region:

```sh
AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=... build-cache s3 \
	--bucket omni-cache \
	--endpoint https://<account>.r2.cloudflarestorage.com \
	--region auto \
	--prefix orianna-ai/orianna
```

| Command | Flags |
|---|---|
| `build-cache memory` | |
| `build-cache s3` | `--bucket` (required), `--prefix`, `--endpoint`, `--region`, `--max-connections` |

Every command also takes `--http-address` (default `127.0.0.1:12321`) and `--llvm-socket` (default
`~/.build-cache/llvm.sock`), either of which can be empty to turn that cache off. Run any command
with `--help` for details.

## Layout

- `store`: the `Store` interface, and a package for each implementation: `memory` and `s3`.
- `cache`: a package for each protocol: `http` and `llvm`. Each has a `Cache` that serves a `Store`.
- `cmd`: the command line, with a subcommand for each store.
- `api`: the LLVM compilation cache protocol.

## Use

**Xcode**: set these build settings, for example in an `.xcconfig`:

```
COMPILATION_CACHE_ENABLE_CACHING = YES
COMPILATION_CACHE_ENABLE_PLUGIN = YES
COMPILATION_CACHE_REMOTE_SERVICE_PATH = $(HOME)/.build-cache/llvm.sock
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

The protos in `api/` are copied, with a `go_package` option added, from
[`swiftlang/llvm-project`](https://github.com/swiftlang/llvm-project/tree/next/llvm/lib/RemoteCachingService/RemoteCacheProto)
(Apache-2.0 WITH LLVM-exception).
