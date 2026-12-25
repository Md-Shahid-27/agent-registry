package socket

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePathPrecedence(t *testing.T) {
	t.Setenv(EnvSocketPath, "env/custom.sock")

	got, err := ResolvePath("explicit/override.sock")
	if err != nil {
		t.Fatalf("ResolvePath override: %v", err)
	}
	want, _ := filepath.Abs("explicit/override.sock")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	got, err = ResolvePath("")
	if err != nil {
		t.Fatalf("ResolvePath env: %v", err)
	}
	want, _ = filepath.Abs("env/custom.sock")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	t.Setenv(EnvSocketPath, "")
	got, err = ResolvePath("")
	if err != nil {
		t.Fatalf("ResolvePath default: %v", err)
	}
	want, _ = filepath.Abs(DefaultSocketPath)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestListenCreatesPrivateDirAndSocket(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "private")
	sockPath := filepath.Join(dir, "agent-registry.sock")

	ln, err := Listen(sockPath)
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}

	dirInfo, err := os.Lstat(dir)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("lstat dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		_ = ln.Close()
		t.Fatalf("dir mode = %#o, want 0700", dirInfo.Mode().Perm())
	}

	sockInfo, err := os.Lstat(sockPath)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("lstat socket: %v", err)
	}
	if sockInfo.Mode()&os.ModeSocket == 0 {
		_ = ln.Close()
		t.Fatalf("expected socket mode, got %v", sockInfo.Mode())
	}
	if sockInfo.Mode().Perm() != 0o600 {
		_ = ln.Close()
		t.Fatalf("socket mode = %#o, want 0600", sockInfo.Mode().Perm())
	}

	if err := ln.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := os.Lstat(sockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected socket file removed on Close, got err=%v", err)
	}
}

func TestListenRejectsWorldOrGroupAccessibleDir(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "public")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	sockPath := filepath.Join(dir, "agent-registry.sock")
	if _, err := Listen(sockPath); err == nil {
		t.Fatal("expected error for 0755 directory, got nil")
	}
}

func TestListenRejectsSymlinkDir(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	sockPath := filepath.Join(linkDir, "agent-registry.sock")
	if _, err := Listen(sockPath); err == nil {
		t.Fatal("expected error for symlink directory, got nil")
	}
}

func TestListenCleansUpStaleSocket(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	sockPath := filepath.Join(dir, "agent-registry.sock")

	staleLn, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("create stale socket: %v", err)
	}
	staleLn.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := staleLn.Close(); err != nil {
		t.Fatalf("close stale listener: %v", err)
	}

	if _, err := os.Lstat(sockPath); err != nil {
		t.Fatalf("expected stale socket file to remain on disk: %v", err)
	}

	ln, err := Listen(sockPath)
	if err != nil {
		t.Fatalf("Listen should recover from stale socket, got: %v", err)
	}
	defer ln.Close()

	info, err := os.Lstat(sockPath)
	if err != nil {
		t.Fatalf("lstat recovered socket: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("recovered socket mode = %#o, want 0600", info.Mode().Perm())
	}
}

func TestListenRejectsSocketAlreadyInUse(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "run")
	sockPath := filepath.Join(dir, "agent-registry.sock")

	first, err := Listen(sockPath)
	if err != nil {
		t.Fatalf("first Listen: %v", err)
	}
	defer first.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := first.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	_, err = Listen(sockPath)
	if !errors.Is(err, ErrAlreadyInUse) {
		t.Fatalf("expected ErrAlreadyInUse, got %v", err)
	}
	<-done
}

func TestListenRejectsRegularFileWithoutDeletingIt(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	sockPath := filepath.Join(dir, "agent-registry.sock")
	content := []byte("do not delete")
	if err := os.WriteFile(sockPath, content, 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}

	if _, err := Listen(sockPath); err == nil {
		t.Fatal("expected error when regular file exists at socket path, got nil")
	}

	got, err := os.ReadFile(sockPath)
	if err != nil {
		t.Fatalf("regular file should not have been deleted: %v", err)
	}
	if string(got) != string(content) {
		t.Fatalf("regular file content changed: got %q, want %q", got, content)
	}
}
