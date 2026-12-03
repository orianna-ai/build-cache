package cmd

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// detachTimeout is how long detach waits for a detached server to be reachable.
const detachTimeout = 30 * time.Second

// restartDelay is how long supervise waits before it runs a server that stopped again.
const restartDelay = time.Second

var defaultServeLog = func() string {
	home, err := os.UserHomeDir()
	cobra.CheckErr(err)

	return filepath.Join(home, ".build-cache", "serve.log")
}()

// detach starts a supervisor of this command's server in the background, logging to a file, and
// returns once build tools can reach the server. The supervisor keeps running after it returns.
func detach(ctx context.Context, log string) error {
	if reachable() {
		return fmt.Errorf("something already serves on %s", httpAddress)
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		return err
	}

	logFile, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()

	supervisor := exec.Command(executable, append(serverArgs(os.Args[1:]), "--supervise")...)
	supervisor.Stdout = logFile
	supervisor.Stderr = logFile
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := supervisor.Start(); err != nil {
		return err
	}

	exited := make(chan error, 1)
	go func() {
		exited <- supervisor.Wait()
	}()

	timeout := time.NewTimer(detachTimeout)
	defer timeout.Stop()

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-exited:
			return fmt.Errorf("the server stopped before it served (%v); see %s", err, log)
		case <-timeout.C:
			return fmt.Errorf("the server isn't reachable after %s, though it keeps trying; see %s", detachTimeout, log)
		case <-tick.C:
			if reachable() {
				return nil
			}
		}
	}
}

// supervise runs this command's server, and runs it again whenever it stops, until ctx is done.
func supervise(ctx context.Context) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}

	args := serverArgs(os.Args[1:])

	for {
		server := exec.CommandContext(ctx, executable, args...)
		server.Stdout = os.Stdout
		server.Stderr = os.Stderr
		server.Cancel = func() error {
			return server.Process.Signal(syscall.SIGTERM)
		}
		server.WaitDelay = 10 * time.Second

		err := server.Run()
		if ctx.Err() != nil {
			return nil
		}

		fmt.Fprintf(os.Stderr, "build-cache: the server stopped (%v), restarting it in %s\n", err, restartDelay)

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(restartDelay):
		}
	}
}

// serverArgs gets the arguments that run a serve command's server in the foreground.
func serverArgs(args []string) []string {
	var server []string

	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if name == "--detach" || name == "--supervise" {
			continue
		}

		server = append(server, arg)
	}

	return server
}

// reachable reports whether build tools can reach a server on its http address and llvm socket.
func reachable() bool {
	for _, address := range [][2]string{{"tcp", httpAddress}, {"unix", llvmSocket}} {
		conn, err := net.DialTimeout(address[0], address[1], time.Second)
		if err != nil {
			return false
		}

		conn.Close()
	}

	return true
}

