package cache

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/orianna-ai/build-cache/cache/http"
	"github.com/orianna-ai/build-cache/cache/llvm"
	"github.com/orianna-ai/build-cache/store"
)

// restartDelay is how long a server waits before it serves a cache that failed again.
const restartDelay = time.Second

// Server serves a store to every build tool it has an address for, each in the protocol that tool
// speaks.
type Server struct {
	config       Config
	httpCache    *http.Cache
	httpListener net.Listener
	llvmCache    *llvm.Cache
	llvmListener net.Listener
	logger       *zap.Logger
}

// NewServer constructs a server for `store`, and listens on the HTTP address and LLVM socket in
// `config` so that an address in use or a bad socket path fails before anything is served. Once
// it's listening, it tells the process that detached it, if one did, that it's ready.
func NewServer(config Config, store store.Store) (*Server, error) {
	logger, err := zap.NewProduction()
	if err != nil {
		return nil, err
	}

	server := &Server{logger: logger}

	if config.HTTPAddress != "" {
		if server.httpListener, err = net.Listen("tcp", config.HTTPAddress); err != nil {
			return nil, err
		}

		// A restart listens on the port the server got, even if the address asked for any port.
		config.HTTPAddress = server.httpListener.Addr().String()

		server.httpCache = &http.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	if config.LLVMSocket != "" {
		if server.llvmListener, err = listenLLVM(config.LLVMSocket); err != nil {
			server.close()
			return nil, err
		}

		server.llvmCache = &llvm.Cache{
			Logger: logger,
			Store:  store,
		}
	}

	server.config = config

	notifyReady()

	return server, nil
}

// Serve serves the caches until `ctx` is done. A cache that fails is served again a second later,
// on the same address.
func (s *Server) Serve(ctx context.Context) error {
	var group sync.WaitGroup

	if s.httpCache != nil {
		group.Go(func() {
			s.keepServing(ctx, "http cache", s.httpListener, s.httpCache.Serve, func() (net.Listener, error) {
				return net.Listen("tcp", s.config.HTTPAddress)
			})
		})
	}

	if s.llvmCache != nil {
		group.Go(func() {
			s.keepServing(ctx, "llvm cache", s.llvmListener, s.llvmCache.Serve, func() (net.Listener, error) {
				return listenLLVM(s.config.LLVMSocket)
			})
		})
	}

	group.Wait()

	return nil
}

// keepServing serves a cache on `listener` until `ctx` is done, and whenever it fails, listens
// again with `listen` and serves it again.
func (s *Server) keepServing(
	ctx context.Context,
	name string,
	listener net.Listener,
	serve func(context.Context, net.Listener) error,
	listen func() (net.Listener, error),
) {
	for {
		s.logger.Info("serving "+name, zap.Stringer("address", listener.Addr()))

		err := serve(ctx, listener)
		listener.Close()

		for {
			if ctx.Err() != nil {
				return
			}

			s.logger.Error("failed to serve "+name+", restarting it", zap.Error(err))

			select {
			case <-ctx.Done():
				return
			case <-time.After(restartDelay):
			}

			if listener, err = listen(); err == nil {
				break
			}
		}
	}
}

// listenLLVM listens on the LLVM socket at `path`, replacing a socket left behind at it.
func listenLLVM(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return net.Listen("unix", path)
}

// close closes the server's listeners, for a server that won't be served.
func (s *Server) close() {
	if s.httpListener != nil {
		s.httpListener.Close()
	}

	if s.llvmListener != nil {
		s.llvmListener.Close()
	}
}
