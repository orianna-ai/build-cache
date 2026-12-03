package cmd

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/spf13/cobra"
)

var waitTimeout time.Duration

var waitCmd = &cobra.Command{
	Use:   "wait",
	Short: "Wait until build tools can reach the server",
	Long:  "Wait until the http cache on 127.0.0.1:12321 and the llvm cache on ~/.build-cache/llvm.sock accept connections, such as after starting serve in the background. It fails if they don't within the timeout.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return wait(cmd.Context(), waitTimeout, [][2]string{{"tcp", httpAddress}, {"unix", llvmSocket}})
	},
}

func init() {
	rootCmd.AddCommand(waitCmd)

	waitCmd.Flags().DurationVar(&waitTimeout, "timeout", 30*time.Second, "how long to wait")
}

// wait waits until every network and address in `addresses` accepts connections.
func wait(ctx context.Context, timeout time.Duration, addresses [][2]string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var dialer net.Dialer

	for _, address := range addresses {
		for {
			conn, err := dialer.DialContext(ctx, address[0], address[1])
			if err == nil {
				conn.Close()
				break
			}

			select {
			case <-ctx.Done():
				return fmt.Errorf("nothing serves on %s after %s", address[1], timeout)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}

	return nil
}
