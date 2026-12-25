// Package socket provides a hardened private Unix domain socket listener.
package socket

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	// EnvSocketPath overrides the default Unix socket location.
	EnvSocketPath = "AGENT_REGISTRY_SOCKET"
	// DefaultSocketPath is used when neither an override nor EnvSocketPath is set.
	DefaultSocketPath = "run/agent-registry.sock"

	dirMode     = 0o700
	socketMode  = 0o600
	dialTimeout = 200 * time.Millisecond
)

var (
	// ErrAlreadyInUse is returned when another live listener holds the socket path.
	ErrAlreadyInUse = errors.New("unix socket already in use")
)

// ResolvePath returns the absolute socket path using override, AGENT_REGISTRY_SOCKET,
// or DefaultSocketPath in order of precedence.
func ResolvePath(override string) (string, error) {
	path := override
	if path == "" {
		path = os.Getenv(EnvSocketPath)
	}
	if path == "" {
		path = DefaultSocketPath
	}
	return filepath.Abs(path)
}

// Listen creates a private Unix domain socket listener at path (or ResolvePath("") when empty).
//
// The parent directory is created with mode 0700 if missing and verified via os.Lstat to be a
// real directory (not a symlink) owned by the current UID with no group/other permission bits.
// If a stale Unix socket file exists at path, it is removed; live sockets and non-socket files
// are never removed.
func Listen(path string) (net.Listener, error) {
	absPath, err := ResolvePath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve socket path: %w", err)
	}

	dir := filepath.Dir(absPath)
	if err := ensurePrivateDir(dir); err != nil {
		return nil, err
	}

	if err := prepareSocketPath(absPath); err != nil {
		return nil, err
	}

	listener, err := net.Listen("unix", absPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix socket %s: %w", absPath, err)
	}

	unixListener, ok := listener.(*net.UnixListener)
	if ok {
		unixListener.SetUnlinkOnClose(true)
	}

	if err := os.Chmod(absPath, socketMode); err != nil {
		_ = listener.Close()
		_ = os.Remove(absPath)
		return nil, fmt.Errorf("chmod unix socket %s: %w", absPath, err)
	}

	return &privateListener{Listener: listener}, nil
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create socket directory %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("lstat socket directory %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("socket directory %s must be a real directory", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("socket directory %s must be private (0700), got %#o", dir, info.Mode().Perm())
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		if int(stat.Uid) != os.Getuid() {
			return fmt.Errorf("socket directory %s must be owned by uid %d, got %d", dir, os.Getuid(), stat.Uid)
		}
	}
	return nil
}

func prepareSocketPath(absPath string) error {
	info, err := os.Lstat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("lstat socket path %s: %w", absPath, err)
	}

	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("socket path %s exists and is not a unix socket", absPath)
	}

	conn, err := net.DialTimeout("unix", absPath, dialTimeout)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("%w: %s", ErrAlreadyInUse, absPath)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("probe existing socket %s: %w", absPath, err)
	}

	if err := os.Remove(absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale socket %s: %w", absPath, err)
	}
	return nil
}

type privateListener struct {
	net.Listener
}

func (l *privateListener) Close() error {
	return l.Listener.Close()
}
