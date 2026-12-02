# build-cache

A remote build cache for Xcode, Bazel, ccache, sccache, Gradle, Metro, Nx and Turborepo, backed
by any S3-compatible store.

## Getting started

Install build-cache with Go, or download it from the latest release:

```sh
# go
go install github.com/orianna-ai/build-cache@latest

# curl
curl -fsSL "https://github.com/orianna-ai/build-cache/releases/latest/download/build-cache-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar -xz -C /usr/local/bin build-cache
```

Point your build tools at the cache:

```sh
eval "$(build-cache setup all)"
eval "$(build-cache setup bazel)"
eval "$(build-cache setup ccache)"
eval "$(build-cache setup gradle)"
eval "$(build-cache setup metro)"
eval "$(build-cache setup nx)"
eval "$(build-cache setup sccache)"
eval "$(build-cache setup turbo)"
eval "$(build-cache setup xcode)"
```

Serve the build cache while you build:

```sh
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

# s3
build-cache serve s3 --bucket my-build-cache

# r2
build-cache serve s3 \
  --bucket my-build-cache \
  --endpoint https://<account>.r2.cloudflarestorage.com \
  --region auto \
  --read-endpoint https://build-cache.example.com \
  --read-headers x-build-cache-key=...
```

Save and restore whole build outputs, such as an app, while the cache is served:

```sh
# save a file or directory under a key, replacing whatever was saved under it before
build-cache artifact save --key my-app-$(git rev-parse HEAD) build/MyApp.app

# restore it, replacing whatever is at the path
build-cache artifact restore --key my-app-$(git rev-parse HEAD) build/MyApp.app
```

`restore` exits with status 2 if nothing is saved under the key, and 1 if it fails for any other
reason, and either way leaves the path as it was, so a build can fall back to building it:

```sh
build-cache artifact restore --key "$key" build/MyApp.app || {
  build_my_app
  build-cache artifact save --key "$key" build/MyApp.app
}
```

## How it works

```mermaid
flowchart LR
  subgraph machineB["build machine B"]
    toolsB["Xcode, Bazel, ccache, Gradle"] <--> cacheB["build-cache"]
  end
  subgraph machineA["build machine A"]
    toolsA["Xcode, Bazel, ccache, Gradle"] <--> cacheA["build-cache"]
  end
  cacheB <--> bucket[("S3-compatible bucket")]
  cacheA <--> bucket
```

Each build machine runs its own build-cache, which reads and writes the bucket directly. This means:

- **There's no server to run.** Nothing sits between the build machines and the bucket, so there's
  nothing to deploy or scale, and adding machines only adds load on the bucket.
- **Builds stay local.** Build tools talk to build-cache on localhost, and only build-cache holds
  the bucket's credentials.
- **Every result is shared.** Anything one machine builds is a cache hit on every other machine,
  and on its own next build.
- **A broken cache never breaks a build.** On a miss, the build tool does the work itself. If the
  bucket can't be reached, build-cache answers with an error instead of a wrong result, and the tool
  builds without the cache.

## Making changes

```sh
# build
go build ./...

# test
go test ./...

# protoc
go generate ./api

# release
git fetch origin main && git tag vX.Y.Z origin/main && git push origin vX.Y.Z
```
