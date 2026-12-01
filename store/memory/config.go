package memory

// Config configures a `Store`.
type Config struct {
	// Entries are the entries the store starts with, by key. They're copied, so changing them
	// afterwards doesn't change the store.
	Entries map[string][]byte
}
