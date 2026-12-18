package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Owbird/va-browser/internal/config"
	"github.com/Owbird/va-browser/internal/ipc"
	"github.com/Owbird/va-browser/internal/snapshot"
	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/chromedp/chromedp/remote"
)

type Manager struct {
	cfg        config.Config
	ctx        context.Context
	mu         sync.Mutex
	connect    chan struct{}
	conn       *connection
	wanted     bool
	generation uint64
	next       atomic.Uint64
}
type connection struct {
	ctx     context.Context
	cancel  context.CancelFunc
	browser *chromedp.Browser
	mu      sync.Mutex
	tabs    map[string]*tab
}
type tab struct {
	ctx           context.Context
	cancel        context.CancelFunc
	gate          chan struct{}
	refs          map[string]snapshot.Ref
	epoch         atomic.Uint64
	snapshotEpoch uint64
	consoleMu     sync.Mutex
	console       []string
}

func New(ctx context.Context, cfg config.Config) *Manager {
	m := &Manager{ctx: ctx, cfg: cfg, connect: make(chan struct{}, 1)}
	go m.reconnect()
	return m
}
func (m *Manager) reconnect() {
	delay := time.Second
	for {
		select {
		case <-m.ctx.Done():
			m.detach()
			return
		case <-time.After(delay):
		}
		m.mu.Lock()
		wanted, conn := m.wanted, m.conn
		m.mu.Unlock()
		if !wanted || conn != nil {
			delay = time.Second
			continue
		}
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		err := m.attach(ctx, false)
		cancel()
		if err != nil {
			delay = min(delay*2, 30*time.Second)
		} else {
			delay = time.Second
		}
	}
}
func (m *Manager) detach() {
	m.mu.Lock()
	m.wanted = false
	c := m.conn
	m.conn = nil
	m.mu.Unlock()
	if c != nil {
		c.cancel()
	}
}
func (m *Manager) attach(ctx context.Context, explicit bool) error {
	select {
	case m.connect <- struct{}{}:
		defer func() { <-m.connect }()
	case <-ctx.Done():
		return ctx.Err()
	}
	m.mu.Lock()
	if explicit {
		m.wanted = true
	}
	if !m.wanted || m.conn != nil {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	address, err := m.cfg.Address()
	if err != nil {
		return ipc.Fail("INVALID_ENDPOINT", "CDP endpoint must be a valid loopback address.", false)
	}
	alloc, ac := remote.NewAllocator(m.ctx, address, remote.WithDialTimeout(20*time.Second))
	root, rc := chromedp.NewContext(alloc, chromedp.WithDetachOnCancel(), chromedp.WithLogf(func(string, ...any) {}), chromedp.WithErrorf(func(string, ...any) {}))
	var once sync.Once
	cancel := func() { once.Do(func() { rc(); ac() }) }
	result := make(chan error, 1)
	go func() { _, err := chromedp.Targets(root); result <- err }()
	select {
	case err = <-result:
	case <-ctx.Done():
		go cancel()
		return ctx.Err()
	}
	if err != nil {
		go cancel()
		return ipc.Fail("ATTACH_FAILED", "Chrome debugging is unavailable. Check the endpoint and approve Chrome's debugging dialogue if shown.", true)
	}
	b := chromedp.FromContext(root).Browser
	c := &connection{ctx: root, cancel: cancel, browser: b, tabs: map[string]*tab{}}
	if err = chromedp.ListenBrowser(root, func(ev any) {
		if event, ok := ev.(*target.EventTargetDestroyed); ok {
			c.mu.Lock()
			t := c.tabs[string(event.TargetID)]
			delete(c.tabs, string(event.TargetID))
			c.mu.Unlock()
			if t != nil {
				go t.cancel()
			}
		}
	}); err != nil {
		go cancel()
		return err
	}
	if _, err = cdp.Call(ctx, b, target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true}); err != nil {
		go cancel()
		return err
	}
	m.mu.Lock()
	if !m.wanted {
		m.mu.Unlock()
		go cancel()
		return ipc.Fail("DETACHED", "Browser detached.", true)
	}
	m.conn = c
	m.generation++
	m.mu.Unlock()
	go func() {
		select {
		case <-b.LostConnection:
		case <-root.Done():
		}
		m.mu.Lock()
		if m.conn == c {
			m.conn = nil
		}
		m.mu.Unlock()
		c.cancel()
	}()
	return nil
}
func (m *Manager) status() any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]any{"attached": m.conn != nil, "reconnect_enabled": m.wanted, "connection_generation": m.generation}
}
func (c *connection) tab(id string) *tab {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.tabs[id]; t != nil && t.ctx.Err() == nil {
		return t
	}
	ctx, cancel := chromedp.NewContext(c.ctx, chromedp.WithTargetID(target.ID(id)), chromedp.WithDetachOnCancel())
	t := &tab{ctx: ctx, cancel: cancel, gate: make(chan struct{}, 1)}
	c.tabs[id] = t
	return t
}
func (m *Manager) Handle(ctx context.Context, r ipc.Request) (any, error) {
	switch r.Command {
	case "attach":
		err := m.attach(ctx, true)
		if err != nil {
			m.mu.Lock()
			if m.conn == nil {
				m.wanted = false
			}
			m.mu.Unlock()
		}
		return m.status(), err
	case "detach":
		m.detach()
		return m.status(), nil
	case "status":
		return m.status(), nil
	}
	m.mu.Lock()
	c := m.conn
	m.mu.Unlock()
	if c == nil {
		return nil, ipc.Fail("NOT_ATTACHED", "Run va-browser attach and approve Chrome debugging if requested.", true)
	}
	if r.Command == "tabs" {
		res, err := cdp.Call(ctx, c.browser, target.GetTargets, target.GetTargetsParams{})
		pages := []*target.Info{}
		for _, t := range res.TargetInfos {
			if t.Type == "page" {
				pages = append(pages, t)
			}
		}
		return pages, err
	}
	if r.Command == "tab new" {
		u := r.Args["url"]
		if u == "" {
			u = "about:blank"
		}
		if !m.cfg.Navigation(u) {
			return nil, ipc.Fail("NAVIGATION_DENIED", "URL is outside the configured navigation policy.", false)
		}
		res, err := cdp.Call(ctx, c.browser, target.CreateTarget, target.CreateTargetParams{URL: u})
		return map[string]any{"tab_id": res.TargetID}, err
	}
	info, err := cdp.Call(ctx, c.browser, target.GetTargetInfo, target.GetTargetInfoParams{TargetID: target.ID(r.Tab)})
	if err != nil || info.TargetInfo == nil || info.TargetInfo.Type != "page" {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ipc.Fail("TAB_NOT_FOUND", "No page target with that ID.", true)
	}
	t := c.tab(r.Tab)
	select {
	case t.gate <- struct{}{}:
		defer func() { <-t.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	switch r.Command {
	case "tab info":
		return info.TargetInfo, nil
	case "tab close":
		_, err := cdp.Call(ctx, c.browser, target.CloseTarget, target.CloseTargetParams{TargetID: target.ID(r.Tab)})
		return nil, err
	case "tab focus":
		_, err := cdp.Call(ctx, c.browser, target.ActivateTarget, target.ActivateTargetParams{TargetID: target.ID(r.Tab)})
		return nil, err
	}
	if chromedp.FromContext(t.ctx).Target == nil {
		ready := make(chan error, 1)
		go func() {
			ready <- chromedp.Listen(t.ctx, func(ev any) {
				switch event := ev.(type) {
				case *dom.EventDocumentUpdated:
					t.epoch.Add(1)
				case *page.EventFrameNavigated, *page.EventNavigatedWithinDocument:
					t.epoch.Add(1)
				case *runtime.EventConsoleAPICalled:
					message := string(event.Type)
					for _, arg := range event.Args {
						if len(arg.Value) > 0 {
							message += " " + string(arg.Value)
						}
					}
					if len(message) > 2048 {
						message = message[:2048]
					}
					t.consoleMu.Lock()
					t.console = append(t.console, message)
					if len(t.console) > 100 {
						t.console = t.console[1:]
					}
					t.consoleMu.Unlock()
				}
			})
		}()
		var initErr error
		select {
		case initErr = <-ready:
		case <-ctx.Done():
			initErr = ctx.Err()
		}
		if initErr != nil {
			c.mu.Lock()
			if c.tabs[r.Tab] == t {
				delete(c.tabs, r.Tab)
			}
			c.mu.Unlock()
			go t.cancel()
			return nil, initErr
		}
	}
	op, cancel := context.WithCancel(t.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	data, err := m.operation(op, t, r)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return data, err
}
func metadata(ctx context.Context) (map[string]any, error) {
	return chromedp.Run(ctx, chromedp.Evaluate[map[string]any](`({title:document.title,url:location.href})`))
}
func selectorNode(ctx context.Context, s *chromedp.Target, selector string) (cdp.BackendNodeID, error) {
	root, err := cdp.Call(ctx, s, dom.GetDocument, dom.GetDocumentParams{})
	if err != nil {
		return 0, err
	}
	found, err := cdp.Call(ctx, s, dom.QuerySelector, dom.QuerySelectorParams{NodeID: root.Root.NodeID, Selector: selector})
	if err != nil || found.NodeID == 0 {
		return 0, ipc.Fail("ELEMENT_NOT_FOUND", "Selector did not match an element.", true)
	}
	n, err := cdp.Call(ctx, s, dom.DescribeNode, dom.DescribeNodeParams{NodeID: found.NodeID})
	if err != nil {
		return 0, err
	}
	return n.Node.BackendNodeID, nil
}
func resolve(ctx context.Context, s *chromedp.Target, t *tab, args map[string]string) (cdp.BackendNodeID, error) {
	if ref := args["ref"]; ref != "" {
		stale := ipc.Fail("STALE_ELEMENT", "Element reference is no longer valid. Take a new snapshot.", true)
		r, ok := t.refs[ref]
		if !ok || t.snapshotEpoch != t.epoch.Load() {
			return 0, stale
		}
		ax, err := cdp.Call(ctx, s, accessibility.GetPartialAXTree, accessibility.GetPartialAXTreeParams{BackendNodeID: r.Backend})
		if err != nil {
			return 0, stale
		}
		for _, n := range ax.Nodes {
			if n.BackendDOMNodeID == r.Backend && !n.Ignored && snapshot.Value(n.Role) == r.Role && snapshot.Value(n.Name) == r.Name {
				return r.Backend, nil
			}
		}
		return 0, stale
	}
	return selectorNode(ctx, s, args["selector"])
}
func (m *Manager) operation(ctx context.Context, t *tab, r ipc.Request) (any, error) {
	a := r.Args
	switch r.Command {
	case "navigate":
		if !m.cfg.Navigation(a["url"]) {
			return nil, ipc.Fail("NAVIGATION_DENIED", "URL is outside the configured navigation policy.", false)
		}
		t.refs = nil
		if err := chromedp.Do(ctx, chromedp.Navigate(a["url"])); err != nil {
			return nil, err
		}
		data, err := metadata(ctx)
		if err == nil {
			data["tab_id"] = r.Tab
		}
		return data, err
	case "back", "forward", "reload":
		if len(m.cfg.Hosts) > 0 {
			return nil, ipc.Fail("NAVIGATION_DENIED", "History operations require an unrestricted host policy.", false)
		}
		t.refs = nil
		action := map[string]chromedp.Action[chromedp.Void]{"back": chromedp.NavigateBack(), "forward": chromedp.NavigateForward(), "reload": chromedp.Reload()}[r.Command]
		if err := chromedp.Do(ctx, action); err != nil {
			return nil, err
		}
		return metadata(ctx)
	case "wait":
		return nil, chromedp.Do(ctx, chromedp.WaitVisible(chromedp.CSS(a["selector"])))
	case "title":
		return chromedp.Run(ctx, chromedp.Title())
	case "url":
		return chromedp.Run(ctx, chromedp.Location())
	case "html":
		return chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.outerHTML`))
	case "text":
		return chromedp.Run(ctx, chromedp.Evaluate[string](`document.body?.innerText || ""`))
	case "links":
		return chromedp.Run(ctx, chromedp.Evaluate[any](`Array.from(document.links,a=>({text:a.innerText,url:a.href}))`))
	case "console":
		t.consoleMu.Lock()
		defer t.consoleMu.Unlock()
		return append([]string{}, t.console...), nil
	case "evaluate":
		if !m.cfg.Evaluate {
			return nil, ipc.Fail("EVALUATION_DISABLED", "Set VA_BROWSER_EVALUATE=1 in the daemon environment to enable JavaScript evaluation.", false)
		}
		return chromedp.Run(ctx, chromedp.Evaluate[any](a["javascript"]))
	case "screenshot":
		if a["full_page"] == "true" {
			return chromedp.Run(ctx, chromedp.FullScreenshot(100))
		}
		return chromedp.Run(ctx, chromedp.CaptureScreenshot())
	case "snapshot":
		return chromedp.Run(ctx, func(ctx context.Context, s *chromedp.Target) (any, error) {
			var root cdp.BackendNodeID
			var err error
			if a["selector"] != "" {
				root, err = selectorNode(ctx, s, a["selector"])
				if err != nil {
					return nil, err
				}
			}
			epoch := t.epoch.Load()
			ax, err := cdp.Call(ctx, s, accessibility.GetFullAXTree, accessibility.GetFullAXTreeParams{})
			if err != nil {
				return nil, err
			}
			limit, _ := strconv.Atoi(a["limit"])
			if limit <= 0 || limit > 1000 {
				limit = 200
			}
			start := m.next.Add(uint64(limit)) - uint64(limit)
			entries, refs, truncated := snapshot.Build(ax.Nodes, root, limit, &start)
			if epoch != t.epoch.Load() {
				return nil, ipc.Fail("STALE_ELEMENT", "Page changed during snapshot. Retry.", true)
			}
			t.refs = refs
			t.snapshotEpoch = epoch
			data, err := metadata(ctx)
			if err != nil {
				return nil, err
			}
			data["entries"] = entries
			data["truncated"] = truncated
			return data, nil
		})
	case "press":
		key := a["key"]
		keys := map[string]string{"Enter": kb.Enter, "Tab": kb.Tab, "Escape": kb.Escape, "Backspace": kb.Backspace, "ArrowDown": kb.ArrowDown, "ArrowUp": kb.ArrowUp, "ArrowLeft": kb.ArrowLeft, "ArrowRight": kb.ArrowRight, "Delete": kb.Delete, "Home": kb.Home, "End": kb.End, "PageUp": kb.PageUp, "PageDown": kb.PageDown}
		if v, ok := keys[key]; ok {
			key = v
		}
		return nil, chromedp.Do(ctx, chromedp.KeyEvent(key))
	case "scroll":
		x, y := 0, 0
		switch a["direction"] {
		case "up":
			y = -600
		case "down":
			y = 600
		case "left":
			x = -600
		case "right":
			x = 600
		default:
			return nil, ipc.Fail("INVALID_ARGUMENT", "Direction must be up, down, left or right.", false)
		}
		return chromedp.Run(ctx, chromedp.Evaluate[any](fmt.Sprintf("window.scrollBy(%d,%d)", x, y)))
	case "click", "hover", "type", "fill", "select", "upload":
		return chromedp.Run(ctx, func(ctx context.Context, s *chromedp.Target) (any, error) {
			id, err := resolve(ctx, s, t, a)
			if err != nil {
				return nil, err
			}
			if r.Command == "upload" {
				file, err := m.cfg.Upload(a["file"])
				if err != nil {
					return nil, ipc.Fail("FILE_DENIED", "File must be within an allowed upload directory.", false)
				}
				_, err = cdp.Call(ctx, s, dom.SetFileInputFiles, dom.SetFileInputFilesParams{BackendNodeID: id, Files: []string{file}})
				return nil, err
			}
			obj, err := cdp.Call(ctx, s, dom.ResolveNode, dom.ResolveNodeParams{BackendNodeID: id})
			if err != nil {
				return nil, ipc.Fail("STALE_ELEMENT", "Element no longer exists. Take a new snapshot.", true)
			}
			defer cdp.Call(ctx, s, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: obj.Object.ObjectID})
			call := func(fn string) (any, error) {
				res, err := cdp.Call(ctx, s, runtime.CallFunctionOn, runtime.CallFunctionOnParams{ObjectID: obj.Object.ObjectID, FunctionDeclaration: fn, ReturnByValue: new(true)})
				if err != nil {
					return nil, err
				}
				if res.ExceptionDetails != nil {
					return nil, ipc.Fail("ELEMENT_ACTION_FAILED", "Element is disconnected or cannot perform the action.", true)
				}
				var v any
				if len(res.Result.Value) > 0 {
					_ = json.Unmarshal(res.Result.Value, &v)
				}
				return v, nil
			}
			if _, err = call("function(){if(!this.isConnected)throw Error();this.scrollIntoView({block:'center',inline:'center'})}"); err != nil {
				if a["ref"] != "" {
					return nil, ipc.Fail("STALE_ELEMENT", "Element no longer exists. Take a new snapshot.", true)
				}
				return nil, err
			}
			switch r.Command {
			case "click", "hover":
				box, err := cdp.Call(ctx, s, dom.GetBoxModel, dom.GetBoxModelParams{BackendNodeID: id})
				if err != nil {
					return nil, err
				}
				q := box.Model.Content
				if len(q) < 8 {
					return nil, ipc.Fail("ELEMENT_NOT_VISIBLE", "Element is not visible.", true)
				}
				x, y := (q[0]+q[4])/2, (q[1]+q[5])/2
				if r.Command == "hover" {
					return nil, chromedp.Do(ctx, chromedp.MouseEvent(input.DispatchMouseEventTypeMouseMoved, x, y))
				}
				return nil, chromedp.Do(ctx, chromedp.MouseClickXY(x, y))
			case "type", "fill":
				if _, err = call("function(){if(!this.isConnected)throw Error();this.focus();" + map[bool]string{true: "if(this.select)this.select();else if(this.isContentEditable){const s=getSelection();s.selectAllChildren(this)}", false: ""}[r.Command == "fill"] + "}"); err != nil {
					return nil, err
				}
				if r.Command == "fill" {
					if err = chromedp.Do(ctx, chromedp.KeyEvent(kb.Backspace)); err != nil {
						return nil, err
					}
				}
				_, err = cdp.Call(ctx, s, input.InsertText, input.InsertTextParams{Text: a["text"]})
				return nil, err
			case "select":
				value, _ := json.Marshal(a["value"])
				return call("function(){if(!this.isConnected||this.tagName!=='SELECT')throw Error();this.value=" + string(value) + ";if(this.selectedIndex<0)throw Error();this.dispatchEvent(new Event('input',{bubbles:true}));this.dispatchEvent(new Event('change',{bubbles:true}));return this.value}")
			}
			return nil, nil
		})
	}
	return nil, ipc.Fail("UNKNOWN_COMMAND", "Unknown command.", false)
}
