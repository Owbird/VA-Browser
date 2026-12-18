package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Owbird/va-browser/internal/config"
	"github.com/Owbird/va-browser/internal/ipc"
	"github.com/Owbird/va-browser/internal/snapshot"
	"github.com/chromedp/cdproto/target"
)

func TestDisposableChrome(t *testing.T) {
	if os.Getenv("VA_BROWSER_INTEGRATION") != "1" {
		t.Skip("set VA_BROWSER_INTEGRATION=1 to run with disposable Chrome")
	}
	chrome, err := exec.LookPath("google-chrome")
	if err != nil {
		t.Skip("Chrome unavailable")
	}
	profile := t.TempDir()
	active := filepath.Join(profile, "DevToolsActivePort")
	launch := func() *exec.Cmd {
		t.Helper()
		_ = os.Remove(active)
		p := exec.Command(chrome, "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Process.Kill(); _ = p.Wait() })
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			if data, e := os.ReadFile(active); e == nil && len(data) > 10 {
				return p
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("disposable Chrome did not create DevToolsActivePort")
		return nil
	}
	p := launch()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<title>Integration</title><h1>Example</h1><label>Email<input id="email"></label><button onclick="this.remove()">Remove</button><p id="result">Ready</p>`))
	}))
	defer page.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, config.Config{Endpoint: "127.0.0.1:9222", ActivePortFile: active, Evaluate: true})
	call := func(command, tab string, args map[string]string) any {
		t.Helper()
		op, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		data, err := m.Handle(op, ipc.Request{Command: command, Tab: tab, Args: args})
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		return data
	}
	call("attach", "", nil)
	first := m.status().(map[string]any)["connection_generation"]
	data := call("tab new", "", nil).(map[string]any)
	id := string(data["tab_id"].(target.ID))
	call("navigate", id, map[string]string{"url": page.URL})
	snap := call("snapshot", id, nil).(map[string]any)
	var button, field string
	for _, e := range snap["entries"].([]snapshot.Entry) {
		if e.Role == "button" {
			button = e.Ref
		}
		if e.Role == "textbox" {
			field = e.Ref
		}
	}
	if button == "" || field == "" {
		t.Fatal("missing references")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			title, err := m.Handle(op, ipc.Request{Command: "title", Tab: id})
			if err != nil || title != "Integration" {
				t.Errorf("concurrent title: %v %v", title, err)
			}
		}()
	}
	wg.Wait()
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = m.Handle(short, ipc.Request{Command: "wait", Tab: id, Args: map[string]string{"selector": "#absent"}})
	stop()
	if err != context.DeadlineExceeded {
		t.Fatalf("expected operation deadline, got %v", err)
	}
	call("fill", id, map[string]string{"ref": field, "text": "example"})
	call("click", id, map[string]string{"ref": button})
	op, opCancel := context.WithTimeout(ctx, 5*time.Second)
	defer opCancel()
	_, err = m.Handle(op, ipc.Request{Command: "click", Tab: id, Args: map[string]string{"ref": button}})
	if e, ok := err.(*ipc.Error); !ok || e.Code != "STALE_ELEMENT" {
		t.Fatalf("expected stale element, got %v", err)
	}
	if m.status().(map[string]any)["connection_generation"] != first {
		t.Fatal("connection changed")
	}
	call("tab close", id, nil)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		found := false
		for _, tab := range call("tabs", "", nil).([]*target.Info) {
			if string(tab.TargetID) == id {
				found = true
			}
		}
		if !found {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, tab := range call("tabs", "", nil).([]*target.Info) {
		if string(tab.TargetID) == id {
			t.Fatal("closed tab is still listed")
		}
	}
	if err = p.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if !m.status().(map[string]any)["attached"].(bool) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if m.status().(map[string]any)["attached"].(bool) {
		t.Fatal("disconnect not detected")
	}
	_ = launch()
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
		if m.status().(map[string]any)["attached"].(bool) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !m.status().(map[string]any)["attached"].(bool) || m.status().(map[string]any)["connection_generation"] == first {
		t.Fatal("reconnection failed")
	}
	call("detach", "", nil)
}
