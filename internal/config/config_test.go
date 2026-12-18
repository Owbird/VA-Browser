package config

import "testing"

func TestPolicy(t *testing.T) {
	c := Config{Endpoint: "192.0.2.1:9222", Hosts: []string{"example.com"}}
	if _, err := c.Address(); err == nil {
		t.Fatal("accepted nonlocal endpoint")
	}
	if !c.Navigation("https://example.com/") || c.Navigation("https://example.com.evil.test") || c.Navigation("file:///etc/passwd") {
		t.Fatal("navigation policy failed")
	}
}
