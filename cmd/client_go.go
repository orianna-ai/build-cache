package cmd

import (
	"io"
	"net"
	"os"

	"github.com/spf13/cobra"
)

var clientGoCmd = &cobra.Command{
	Use:   "go",
	Short: "Connect the go command to the go cache",
	Long:  "Connect the go command to the go cache: relay the GOCACHEPROG protocol between stdin and stdout and ~/.build-cache/go.sock until the cache closes the connection. setup go points GOCACHEPROG at this command.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return clientGo(goSocket, cmd.InOrStdin(), cmd.OutOrStdout())
	},
}

func init() {
	clientCmd.AddCommand(clientGoCmd)
}

// clientGo relays `stdin` to the go cache at `socket`, and its responses to `stdout`, until the cache
// closes the connection. It closes its side of the connection when `stdin` ends, so the cache learns
// as soon as the go command exits.
func clientGo(socket string, stdin io.Reader, stdout io.Writer) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()

	go func() {
		if _, err := io.Copy(conn, stdin); err == nil {
			_ = conn.(*net.UnixConn).CloseWrite()
		}
	}()

	_, err = io.Copy(stdout, conn)

	return err
}

// executable returns the path of the running build-cache, for build tools to run it by.
func executable() string {
	path, err := os.Executable()
	cobra.CheckErr(err)

	return path
}
