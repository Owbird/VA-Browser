package daemon

import (
	"context"
	"encoding/json"
	"github.com/Owbird/va-browser/internal/config"
	"github.com/Owbird/va-browser/internal/ipc"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestConcurrentIPC(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("daemon requires unprivileged user")
	}
	p := filepath.Join(t.TempDir(), "daemon.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, p, config.Config{MaxTimeout: time.Second}, func(ctx context.Context, r ipc.Request) (any, error) {
			if r.Command == "wait" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return r.Command, nil
		})
	}()
	deadline := time.Now().Add(time.Second)
	for {
		if st, e := os.Stat(p); e == nil && st.Mode().Perm() == 0600 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket not ready")
		}
		time.Sleep(time.Millisecond)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, e := net.Dial("unix", p)
			if e != nil {
				t.Error(e)
				return
			}
			defer c.Close()
			json.NewEncoder(c).Encode(ipc.Request{Command: "echo", Timeout: time.Second})
			var r ipc.Response
			if e = json.NewDecoder(c).Decode(&r); e != nil || !r.OK || r.Data != "echo" {
				t.Errorf("bad response %v %v", r, e)
			}
		}()
	}
	wg.Wait()
	c, e := net.Dial("unix", p)
	if e != nil {
		t.Fatal(e)
	}
	json.NewEncoder(c).Encode(ipc.Request{Command: "wait", Timeout: 10 * time.Millisecond})
	var r ipc.Response
	if e = json.NewDecoder(c).Decode(&r); e != nil || r.Error == nil || r.Error.Code != "TIMEOUT" {
		t.Fatalf("bad timeout %v %v", r, e)
	}
	c.Close()
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown timeout")
	}
	if _, e = os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("socket not removed")
	}
}
