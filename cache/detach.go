package cache

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// readyFDVariable names the environment variable that holds the file descriptor a detached
// process's server writes to once it's listening.
const readyFDVariable = "BUILD_CACHE_READY_FD"

// detachTimeout is how long `Detach` waits for a detached server to listen.
const detachTimeout = 30 * time.Second

// Detach runs this executable with `args`, which must start a server with `NewServer`, in the
// background and in its own session, logging to the file at `log`. It returns once that server is
// listening, and leaves it running.
func Detach(ctx context.Context, args []string, log string) error {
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

	ready, readyWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	defer ready.Close()

	server := exec.Command(executable, args...)
	server.Env = append(os.Environ(), readyFDVariable+"=3")
	server.ExtraFiles = []*os.File{readyWriter}
	server.Stderr = logFile
	server.Stdout = logFile
	server.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	err = server.Start()
	readyWriter.Close()

	if err != nil {
		return err
	}

	listening := make(chan error, 1)
	go func() {
		_, err := ready.Read(make([]byte, 1))
		listening <- err
	}()

	select {
	case err := <-listening:
		if err != nil {
			return fmt.Errorf("the server stopped before it listened (%v); see %s", server.Wait(), log)
		}

		return server.Process.Release()

	case <-ctx.Done():
		return ctx.Err()

	case <-time.After(detachTimeout):
		return fmt.Errorf("the server isn't listening after %s; see %s", detachTimeout, log)
	}
}

// notifyReady tells the process that detached this one, if one did, that its server is listening.
func notifyReady() {
	variable, ok := os.LookupEnv(readyFDVariable)
	if !ok {
		return
	}

	os.Unsetenv(readyFDVariable)

	fd, err := strconv.Atoi(variable)
	if err != nil {
		return
	}

	if ready := os.NewFile(uintptr(fd), "ready"); ready != nil {
		_, _ = ready.Write([]byte{1})
		ready.Close()
	}
}
