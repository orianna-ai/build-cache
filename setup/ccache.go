package setup

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Ccache points ccache's remote storage at the HTTP cache on `httpAddress`, for every build the
// current user runs. It sets `remote_storage` with `ccache --set-config`, so ccache writes the
// setting to whichever configuration file it reads, which depends on the platform and on
// `CCACHE_CONFIGPATH` and `CCACHE_DIR`. It replaces any `remote_storage` set before.
func Ccache(ctx context.Context, httpAddress string) error {
	remoteStorage := fmt.Sprintf("http://%s/ccache", httpAddress)

	output, err := exec.CommandContext(ctx, "ccache", "--set-config", "remote_storage="+remoteStorage).CombinedOutput()
	if output := strings.TrimSpace(string(output)); err != nil && output != "" {
		return fmt.Errorf("ccache --set-config failed: %w: %s", err, output)
	} else if err != nil {
		return fmt.Errorf("ccache --set-config failed: %w", err)
	}

	return nil
}
