package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

type Request struct {
	Command string            `json:"command"`
	Tab     string            `json:"tab_id,omitempty"`
	Args    map[string]string `json:"args,omitempty"`
	Timeout time.Duration     `json:"timeout_ns"`
}
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *Error) Error() string                     { return e.Message }
func Fail(code, message string, retry bool) *Error { return &Error{code, message, retry} }

type Response struct {
	OK      bool   `json:"ok"`
	Command string `json:"command,omitempty"`
	Data    any    `json:"data,omitempty"`
	Error   *Error `json:"error,omitempty"`
}

func Result(command string, data any, err error) Response {
	if err == nil {
		return Response{OK: true, Command: command, Data: data}
	}
	var e *Error
	if !errors.As(err, &e) {
		if errors.Is(err, context.DeadlineExceeded) {
			e = Fail("TIMEOUT", "Operation timed out.", true)
		} else {
			e = Fail("OPERATION_FAILED", "Browser operation failed. Check browser state and retry.", true)
		}
	}
	return Response{Command: command, Error: e}
}
func Socket() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		// SSH sessions may lack XDG_RUNTIME_DIR even while the desktop user
		// manager is active. Use its canonical runtime directory when available.
		candidate := fmt.Sprintf("/run/user/%d", os.Getuid())
		var stat unix.Stat_t
		if unix.Lstat(candidate, &stat) == nil && stat.Uid == uint32(os.Getuid()) && stat.Mode&unix.S_IFMT == unix.S_IFDIR && stat.Mode&0077 == 0 {
			base = candidate
		} else {
			base = os.TempDir()
		}
	}
	dir := filepath.Join(base, fmt.Sprintf("va-browser-%d", os.Getuid()))
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	var stat unix.Stat_t
	if err = unix.Lstat(dir, &stat); err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 || stat.Uid != uint32(os.Getuid()) {
		return "", fmt.Errorf("insecure runtime directory")
	}
	return filepath.Join(dir, "daemon.sock"), nil
}
func Peer(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	err = raw.Control(func(fd uintptr) { cred, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return err == nil && cred != nil && cred.Uid == uint32(os.Getuid())
}
func Call(ctx context.Context, r Request) (Response, error) {
	path, err := Socket()
	if err != nil {
		return Response{}, err
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return Response{}, err
	}
	defer c.Close()
	if !Peer(c.(*net.UnixConn)) {
		return Response{}, fmt.Errorf("invalid daemon peer")
	}
	if deadline, ok := ctx.Deadline(); ok {
		c.SetDeadline(deadline)
	}
	if err = json.NewEncoder(c).Encode(r); err != nil {
		return Response{}, err
	}
	var res Response
	err = json.NewDecoder(io.LimitReader(c, 128<<20)).Decode(&res)
	return res, err
}
