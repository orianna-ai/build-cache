package cache

// Config configures a `Server`.
type Config struct {
	// HTTPAddress is the TCP address to serve the HTTP cache on, for ccache, Gradle and Bazel. If
	// it's empty, the HTTP cache isn't served.
	HTTPAddress string

	// LLVMSocket is the path of the Unix socket to serve the LLVM cache on, for Xcode. A socket left
	// behind at the path by a previous run is replaced. If it's empty, the LLVM cache isn't served.
	LLVMSocket string
}
