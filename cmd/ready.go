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
	Long:  "Check whether the http cache on 127.0.0.1:12321, the bazel cache on 127.0.0.1:12322, the registry cache on 127.0.0.1:12323 and the llvm cache on ~/.build-cache/llvm.sock accept connections, and fail if they don't. With --wait, wait until they do, such as after starting serve in the background, and fail if they don't within --timeout.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		deadline := time.Now()
		if readyWait {
			deadline = deadline.Add(readyTimeout)
		}

		if err := ready(cmd.Context(), "tcp", httpAddress, deadline); err != nil {
			return err
		}

		if err := ready(cmd.Context(), "tcp", bazelAddress, deadline); err != nil {
			return err
		}

		if err := ready(cmd.Context(), "tcp", registryAddress, deadline); err != nil {
			return err
		}

		if err := ready(cmd.Context(), "unix", llvmSocket, deadline); err != nil {
			return err
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(readyCmd)

	readyCmd.Flags().BoolVar(&readyWait, "wait", false, "wait until build tools can reach the server")
	readyCmd.Flags().DurationVar(&readyTimeout, "timeout", 30*time.Second, "how long --wait waits")
}

// ready waits until something accepts connections on `address`, or fails once `deadline` passes.
func ready(ctx context.Context, network string, address string, deadline time.Time) error {
	for {
		conn, err := net.DialTimeout(network, address, time.Second)
		if err == nil {
			return conn.Close()
		}

		if !time.Now().Before(deadline) {
			return fmt.Errorf("nothing serves on %s", address)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
