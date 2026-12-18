package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Owbird/va-browser/internal/browser"
	"github.com/Owbird/va-browser/internal/config"
	"github.com/Owbird/va-browser/internal/daemon"
	"github.com/Owbird/va-browser/internal/ipc"
	"github.com/spf13/cobra"
)

const version = "0.1.0"

var jsonOutput bool
var timeout time.Duration
var exitCode int

func emit(r ipc.Response) {
	if jsonOutput {
		_ = json.NewEncoder(os.Stdout).Encode(r)
	} else if !r.OK {
		fmt.Fprintln(os.Stderr, r.Error.Code+": "+r.Error.Message)
	} else if s, ok := r.Data.(string); ok {
		fmt.Println(s)
	} else if r.Data != nil {
		if r.Command == "snapshot" {
			d, ok := r.Data.(map[string]any)
			if ok {
				fmt.Printf("Page: %v\nURL: %v\n\n", d["title"], d["url"])
				if entries, ok := d["entries"].([]any); ok {
					for _, entry := range entries {
						e := entry.(map[string]any)
						ref, _ := e["ref"].(string)
						if ref != "" {
							fmt.Printf("[%s] ", ref)
						}
						fmt.Printf("%v %q", e["role"], e["name"])
						if e["states"] != nil {
							fmt.Printf(" %v", e["states"])
						}
						fmt.Println()
					}
				}
				if d["truncated"] == true {
					fmt.Println("(truncated)")
				}
				return
			}
		}
		b, _ := json.MarshalIndent(r.Data, "", "  ")
		fmt.Println(string(b))
	}
	if !r.OK {
		exitCode = 1
		if r.Error.Code == "TIMEOUT" {
			exitCode = 124
		}
	}
}
func invoke(command, tab string, args map[string]string) ipc.Response {
	ctx, cancel := context.WithTimeout(context.Background(), timeout+time.Second)
	defer cancel()
	r, err := ipc.Call(ctx, ipc.Request{Command: command, Tab: tab, Args: args, Timeout: timeout})
	if err != nil {
		return ipc.Result(command, nil, ipc.Fail("DAEMON_UNAVAILABLE", "Daemon IPC failed. Check va-browser daemon status.", true))
	}
	return r
}
func rootCommand() *cobra.Command {
	root := &cobra.Command{Use: "va-browser", Short: "Control an existing Chrome browser via a persistent local daemon", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "JSON response")
	root.PersistentFlags().DurationVar(&timeout, "timeout", 30*time.Second, "operation timeout")
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		if timeout <= 0 {
			return fmt.Errorf("timeout must be positive")
		}
		return nil
	}
	group := &cobra.Command{Use: "daemon", Short: "Manage the systemd user daemon"}
	root.AddCommand(group)
	for _, name := range []string{"start", "stop", "restart", "status", "logs", "run"} {
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			if name == "run" {
				ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
				defer cancel()
				path, err := ipc.Socket()
				if err != nil {
					return err
				}
				cfg := config.Load()
				return daemon.Serve(ctx, path, cfg, browser.New(ctx, cfg).Handle)
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			executable := "systemctl"
			arguments := []string{"--user", name, "va-browser.service"}
			if name == "logs" {
				executable = "journalctl"
				arguments = []string{"--user", "-u", "va-browser.service", "--no-pager", "-n", "100"}
			}
			out, err := exec.CommandContext(ctx, executable, arguments...).CombinedOutput()
			if err != nil {
				emit(ipc.Result("daemon "+name, nil, ipc.Fail("SERVICE_ERROR", strings.TrimSpace(string(out)), true)))
				return nil
			}
			emit(ipc.Result("daemon "+name, string(out), nil))
			return nil
		}}
		group.AddCommand(cmd)
	}
	root.AddCommand(&cobra.Command{Use: "version", Args: cobra.NoArgs, Run: func(*cobra.Command, []string) { emit(ipc.Result("version", version, nil)) }})
	tabGroup := &cobra.Command{Use: "tab", Short: "Manage tabs by CDP target ID"}
	root.AddCommand(tabGroup)
	add := func(parent *cobra.Command, name, use string, minArgs, maxArgs int, tab bool, params []string, flags map[string]string) {
		cmd := &cobra.Command{Use: use, Args: cobra.RangeArgs(minArgs, maxArgs)}
		values := map[string]*string{}
		for flag, def := range flags {
			values[flag] = cmd.Flags().String(flag, def, flag)
		}
		var stdin, full, base, raw bool
		var output string
		if name == "type" || name == "fill" || name == "evaluate" {
			cmd.Flags().BoolVar(&stdin, "stdin", false, "read sensitive text from stdin")
		}
		if name == "screenshot" {
			cmd.Flags().StringVar(&output, "output", "", "write PNG to local path")
			cmd.Flags().BoolVar(&full, "full-page", false, "capture full page")
			cmd.Flags().BoolVar(&base, "base64", false, "return base64")
			cmd.Flags().BoolVar(&raw, "raw", false, "write binary PNG to stdout")
		}
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			data := map[string]string{}
			id := ""
			if tab {
				id = args[0]
				args = args[1:]
			}
			for i, v := range args {
				data[params[i]] = v
			}
			for k, v := range values {
				data[k] = *v
			}
			if stdin {
				b, e := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
				if e != nil {
					return e
				}
				key := "text"
				if name == "evaluate" {
					key = "javascript"
				}
				data[key] = string(b)
			}
			if name == "evaluate" && data["javascript"] == "" {
				return fmt.Errorf("provide JavaScript or --stdin")
			}
			if name == "type" || name == "fill" || name == "click" || name == "hover" || name == "select" || name == "upload" {
				if (data["selector"] == "") == (data["ref"] == "") {
					return fmt.Errorf("provide exactly one of --ref or --selector")
				}
			}
			if name == "wait" && data["selector"] == "" {
				return fmt.Errorf("--selector is required")
			}
			if name == "screenshot" {
				if raw && (jsonOutput || base || output != "") {
					return fmt.Errorf("--raw cannot be combined with other output modes")
				}
				data["full_page"] = strconv.FormatBool(full)
			}
			r := invoke(name, id, data)
			if r.OK && name == "screenshot" {
				encoded, ok := r.Data.(string)
				if !ok {
					return fmt.Errorf("invalid screenshot response")
				}
				png, e := base64.StdEncoding.DecodeString(encoded)
				if e != nil {
					return e
				}
				if raw {
					_, e = os.Stdout.Write(png)
					return e
				}
				if output != "" {
					if e = os.WriteFile(output, png, 0600); e != nil {
						return e
					}
					r.Data = map[string]any{"output": output, "bytes": len(png)}
				} else if !base && !jsonOutput {
					return fmt.Errorf("choose --output, --base64, --raw or --json")
				}
			}
			emit(r)
			return nil
		}
		parent.AddCommand(cmd)
	}
	for _, n := range []string{"attach", "detach", "status", "tabs"} {
		add(root, n, n, 0, 0, false, nil, nil)
	}
	add(tabGroup, "tab new", "new [url]", 0, 1, false, []string{"url"}, nil)
	for _, n := range []string{"close", "focus", "info"} {
		add(tabGroup, "tab "+n, n+" <tab-id>", 1, 1, true, nil, nil)
	}
	add(root, "navigate", "navigate <tab-id> <url>", 2, 2, true, []string{"url"}, nil)
	for _, n := range []string{"back", "forward", "reload", "screenshot", "html", "text", "title", "url", "links", "console"} {
		add(root, n, n+" <tab-id>", 1, 1, true, nil, nil)
	}
	add(root, "snapshot", "snapshot <tab-id>", 1, 1, true, nil, map[string]string{"selector": "", "limit": "200"})
	add(root, "wait", "wait <tab-id>", 1, 1, true, nil, map[string]string{"selector": ""})
	for _, n := range []string{"click", "hover", "type", "fill", "select", "upload"} {
		f := map[string]string{"ref": "", "selector": ""}
		switch n {
		case "type", "fill":
			f["text"] = ""
		case "select":
			f["value"] = ""
		case "upload":
			f["file"] = ""
		}
		add(root, n, n+" <tab-id>", 1, 1, true, nil, f)
	}
	add(root, "press", "press <tab-id> <key>", 2, 2, true, []string{"key"}, nil)
	add(root, "scroll", "scroll <tab-id>", 1, 1, true, nil, map[string]string{"direction": "down"})
	add(root, "evaluate", "evaluate <tab-id> [javascript]", 1, 2, true, []string{"javascript"}, nil)
	return root
}
func main() {
	cmd := rootCommand()
	if err := cmd.Execute(); err != nil {
		emit(ipc.Result("cli", nil, ipc.Fail("INVALID_ARGUMENT", err.Error(), false)))
		exitCode = 2
	}
	os.Exit(exitCode)
}
