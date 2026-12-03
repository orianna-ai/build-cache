package cmd

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/spf13/cobra"
)

var (
	readyTimeout time.Duration
	readyWait    bool
)

var readyCmd = &cobra.Command{
	Use:   "ready",
	Short: "Check whether build tools can reach the server",
	Long:  "Check whether the http cache on 127.0.0.1:12321 and the llvm cache on ~/.build-cache/llvm.sock accept connections, and fail if they don't. With --wait, wait until they do, such as after starting serve in the background, and fail if they don't within --timeout.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var timeout time.Duration
		if readyWait {
			timeout = readyTimeout
		}

		addresses := []address{
			{network: "tcp", address: httpAddress},
			{network: "unix", address: llvmSocket},
		}

		return ready(cmd.Context(), addresses, timeout)
	},
}

func init() {
	rootCmd.AddCommand(readyCmd)

	readyCmd.Flags().BoolVar(&readyWait, "wait", false, "wait until build tools can reach the server")
	readyCmd.Flags().DurationVar(&readyTimeout, "timeout", 30*time.Second, "how long --wait waits")
}

type address struct {
	network string
	address string
}

func ready(ctx context.Context, addresses []address, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)

	for _, address := range addresses {
		for {
			conn, err := net.DialTimeout(address.network, address.address, time.Second)
			if err == nil {
				conn.Close()
				break
			}

			if !time.Now().Before(deadline) {
				return fmt.Errorf("nothing serves on %s", address.address)
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}

	return nil
}
