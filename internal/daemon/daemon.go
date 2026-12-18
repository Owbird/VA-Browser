package daemon

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Owbird/va-browser/internal/config"
	"github.com/Owbird/va-browser/internal/ipc"
	"golang.org/x/sys/unix"
)

type Handler func(context.Context, ipc.Request) (any, error)

func Serve(ctx context.Context, path string, cfg config.Config, handler Handler) error {
	if os.Getuid() == 0 {
		return ipc.Fail("ROOT_DENIED", "Run as the desktop user.", false)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return ipc.Fail("ALREADY_RUNNING", "Daemon already owns this socket.", false)
	}
	if st, e := os.Lstat(path); e == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return ipc.Fail("UNSAFE_SOCKET", "Socket path is occupied.", false)
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	go func() { <-ctx.Done(); listener.Close() }()
	for {
		c, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !ipc.Peer(c) {
			c.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer c.Close()
			c.SetReadDeadline(time.Now().Add(5 * time.Second))
			var req ipc.Request
			if err := json.NewDecoder(io.LimitReader(c, 1<<20)).Decode(&req); err != nil {
				return
			}
			timeout := req.Timeout
			if timeout <= 0 {
				timeout = 30 * time.Second
			}
			if timeout > cfg.MaxTimeout {
				timeout = cfg.MaxTimeout
			}
			op, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			c.SetWriteDeadline(time.Now().Add(timeout + 5*time.Second))
			data, err := handler(op, req)
			res := ipc.Result(req.Command, data, err)
			log.Printf("operation=%q success=%t", auditCommand(req.Command), res.OK)
			_ = json.NewEncoder(c).Encode(res)
		}()
	}
}

func auditCommand(command string) string {
	switch command {
	case "attach", "detach", "status", "tabs", "tab new", "tab close", "tab focus", "tab info", "navigate", "back", "forward", "reload", "wait", "snapshot", "screenshot", "html", "text", "title", "url", "links", "console", "click", "type", "fill", "press", "scroll", "hover", "select", "upload", "evaluate":
		return command
	default:
		return "unknown"
	}
}
