package cmd

import (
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
		deadline := time.Now()
		if readyWait {
			deadline = deadline.Add(readyTimeout)
		}

		for _, address := range [][2]string{{"tcp", httpAddress}, {"unix", llvmSocket}} {
			for {
				conn, err := net.DialTimeout(address[0], address[1], time.Second)
				if err == nil {
					conn.Close()
					break
				}

				if !time.Now().Before(deadline) {
					return fmt.Errorf("nothing serves on %s", address[1])
				}

				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(readyCmd)

	readyCmd.Flags().BoolVar(&readyWait, "wait", false, "wait until build tools can reach the server")
	readyCmd.Flags().DurationVar(&readyTimeout, "timeout", 30*time.Second, "how long --wait waits")
}
