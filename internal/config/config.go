package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	Endpoint, ActivePortFile string
	Evaluate                 bool
	Hosts, UploadRoots       []string
	MaxTimeout               time.Duration
}

func Load() Config {
	home, _ := os.UserHomeDir()
	endpoint := os.Getenv("VA_BROWSER_ENDPOINT")
	file := os.Getenv("VA_BROWSER_ACTIVE_PORT")
	if file == "" && endpoint == "" {
		file = filepath.Join(home, ".config/google-chrome/DevToolsActivePort")
	}
	if endpoint == "" {
		endpoint = "127.0.0.1:9222"
	}
	c := Config{Endpoint: endpoint, ActivePortFile: file, Evaluate: os.Getenv("VA_BROWSER_EVALUATE") == "1", Hosts: strings.Fields(os.Getenv("VA_BROWSER_HOSTS")), UploadRoots: strings.Fields(os.Getenv("VA_BROWSER_UPLOAD_ROOTS")), MaxTimeout: 2 * time.Minute}
	if d, e := time.ParseDuration(os.Getenv("VA_BROWSER_MAX_TIMEOUT")); e == nil && d > 0 {
		c.MaxTimeout = d
	}
	return c
}
func (c Config) Address() (string, error) {
	address := c.Endpoint
	if c.ActivePortFile != "" {
		if b, e := os.ReadFile(c.ActivePortFile); e == nil {
			parts := strings.Fields(string(b))
			if len(parts) >= 2 && strings.HasPrefix(parts[1], "/devtools/browser/") {
				address = "ws://127.0.0.1:" + parts[0] + parts[1]
			}
		}
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, e := url.Parse(address)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	if (ip == nil || !ip.IsLoopback()) && u.Hostname() != "localhost" {
		return "", fmt.Errorf("endpoint must be loopback")
	}
	if u.Scheme != "http" && u.Scheme != "ws" {
		return "", fmt.Errorf("invalid endpoint scheme")
	}
	return address, nil
}
func (c Config) Navigation(raw string) bool {
	if raw == "about:blank" {
		return true
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if len(c.Hosts) == 0 {
		return true
	}
	for _, host := range c.Hosts {
		if strings.EqualFold(host, u.Hostname()) {
			return true
		}
	}
	return false
}
func (c Config) Upload(path string) (string, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	abs, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return "", e
	}
	for _, root := range c.UploadRoots {
		root, e = filepath.EvalSymlinks(root)
		if e != nil {
			continue
		}
		rel, e := filepath.Rel(root, abs)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			st, e := os.Stat(abs)
			if e == nil && st.Mode().IsRegular() {
				return abs, nil
			}
		}
	}
	return "", fmt.Errorf("file outside configured upload roots")
}
