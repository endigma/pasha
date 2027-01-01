package sshagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"sync"
	"syscall"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/ssh/agent"
)

// Loader gets all keys.
type Loader func(ctx context.Context) (agent.ExtendedAgent, error)

// ListenAndServe loads the keys and answers clients on the socket until the
// context ends. Only the current user can connect to the socket. Each signal on
// reload loads the keys again. The agent keeps its keys when that load fails.
func ListenAndServe(ctx context.Context, socket string, load Loader, reload <-chan os.Signal) error {
	ring, err := load(ctx)
	if err != nil {
		return err
	}

	var keys readOnly

	keys.replace(ring)

	ln, err := listen(ctx, socket)
	if err != nil {
		return err
	}

	zerolog.Ctx(ctx).Info().Str("socket", socket).Msg("listening")

	go reloadKeys(ctx, &keys, load, reload)

	return serve(ctx, ln, &keys)
}

func reloadKeys(ctx context.Context, keys *readOnly, load Loader, reload <-chan os.Signal) {
	log := zerolog.Ctx(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-reload:
		}

		log.Info().Msg("loading the keys again")

		ring, err := load(ctx)
		if err != nil {
			log.Error().Err(err).Msg("reload failed, the agent keeps its keys")

			continue
		}

		keys.replace(ring)
		log.Info().Msg("replaced the keys")
	}
}

func listen(ctx context.Context, socket string) (net.Listener, error) {
	if err := removeStale(ctx, socket); err != nil {
		return nil, err
	}

	// The umask makes the socket with mode 0600. A chmod after the call would
	// permit other users to connect for a short time.
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)

	var lc net.ListenConfig

	return lc.Listen(ctx, "unix", socket)
}

// removeStale removes a socket that no process listens on. It keeps all other
// files, and it fails when a process listens on the socket.
func removeStale(ctx context.Context, socket string) error {
	info, err := os.Lstat(socket)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s is not a socket", socket)
	}

	var d net.Dialer

	conn, err := d.DialContext(ctx, "unix", socket)
	if err == nil {
		_ = conn.Close()

		return fmt.Errorf("a different process listens on %s", socket)
	}

	if !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}

	return os.Remove(socket)
}

// serve closes the listener and all connections before it returns.
func serve(ctx context.Context, ln net.Listener, keys agent.Agent) error {
	var conns sync.WaitGroup
	defer conns.Wait()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	context.AfterFunc(ctx, func() { _ = ln.Close() })

	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}

			return nil
		}

		if err != nil {
			return err
		}

		conns.Go(func() { serveConn(ctx, conn, keys) })
	}
}

func serveConn(ctx context.Context, conn net.Conn, keys agent.Agent) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer conn.Close()

	log := zerolog.Ctx(ctx)
	log.Debug().Msg("client connected")

	err := agent.ServeAgent(keys, conn)
	// ServeAgent always returns an error. It is io.EOF when the client disconnects.
	if !errors.Is(err, io.EOF) && ctx.Err() == nil {
		log.Warn().Err(err).Msg("client connection failed")

		return
	}

	log.Debug().Msg("client disconnected")
}
