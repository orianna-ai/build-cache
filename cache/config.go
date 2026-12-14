package cache

// Config configures a `Server`.
type Config struct {
	// BazelAddress is the TCP address to serve the Bazel cache on, which is Bazel's remote cache and
	// remote downloader over gRPC. If it's empty, the Bazel cache isn't served.
	BazelAddress string

	// GoSocket is the path of the Unix socket to serve the Go cache on, for the go command's
	// GOCACHEPROG. A socket left behind at the path by a previous run is replaced. If it's empty, the
	// Go cache isn't served.
	GoSocket string

	// GoDir is where the Go cache keeps actions and outputs on disk, since the go command reads
	// outputs from files. It must be set if `GoSocket` is.
	GoDir string

	// HTTPAddress is the TCP address to serve the HTTP cache on, for ccache, Gradle and the other
	// tools that speak HTTP. If it's empty, the HTTP cache isn't served.
	HTTPAddress string

	// LLVMSocket is the path of the Unix socket to serve the LLVM cache on, for Xcode. A socket left
	// behind at the path by a previous run is replaced. If it's empty, the LLVM cache isn't served.
	LLVMSocket string

	// LLVMTempDir is where the LLVM cache writes the objects Xcode asks for on disk. Xcode moves them
	// into its own cache, so it must be on the same volume, or every move fails with "Cross-device
	// link". If it's empty, it's `os.TempDir`.
	LLVMTempDir string

	// RegistryAddress is the TCP address to serve the registry cache on, a pull-through mirror of
	// container registries for Docker. If it's empty, the registry cache isn't served.
	RegistryAddress string
}
