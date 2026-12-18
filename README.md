# va-browser

A Go CLI and local browser daemon for operating an existing authenticated Chrome session over SSH. The daemon owns one browser-level Chrome DevTools Protocol (CDP) connection and lazily attaches to individual tabs. Short-lived CLI clients exchange JSON over a private Unix socket.

## Install on Linux

Go 1.27 or later is needed to build this release.

```sh
make build
make test
make lint
make install
make service-install
```

The CLI is installed at `~/.local/bin/va-browser`. Add that directory to the remote shell path or use the absolute executable path. The user service runs independently of the SSH client. Start, stop, restart, inspect and read logs with:

```sh
va-browser daemon start
va-browser daemon status --json
va-browser daemon logs
va-browser daemon restart
va-browser daemon stop
```

Use `va-browser daemon run` to run the daemon in the foreground. Run as the desktop user. On systems where the user manager exits on the last logout, arrange user lingering with the system administrator if unattended operation across all logouts is necessary.

## Attach Chrome

In Chrome 144 or newer, enable remote debugging at `chrome://inspect/#remote-debugging`. Attach from the terminal and approve the browser's request on the desktop when it appears.

```sh
va-browser attach --timeout 60s --json
va-browser status --json
va-browser tabs --json
```

The daemon discovers the browser WebSocket from `~/.config/google-chrome/DevToolsActivePort` when present. It falls back to the default loopback debugging port 9222 when the file is absent. This accommodates the approval-based mechanism, which can return HTTP 404 for conventional HTTP discovery endpoints. See [Chrome's remote debugging documentation](https://developer.chrome.com/blog/chrome-devtools-mcp-debug-your-browser-session).

The browser remains open when clients exit. Detach disconnects the debugger and clears references. Attach again to begin a new connection generation. Chrome may require approval for a fresh connection.

## Commands

Every command has `--help`, `--json` and `--timeout 30s`. Use the CDP target ID returned by `tabs --json` or `tab new --json`.

```sh
va-browser tab new https://example.org --json
va-browser tab info "$TAB"
va-browser tab focus "$TAB"
va-browser navigate "$TAB" https://example.org
va-browser back "$TAB"
va-browser forward "$TAB"
va-browser reload "$TAB"
va-browser wait "$TAB" --selector "h1"
va-browser snapshot "$TAB"
va-browser snapshot "$TAB" --selector main --limit 80 --json
va-browser click "$TAB" --ref e2
va-browser click "$TAB" --selector "button"
va-browser type "$TAB" --ref e3 --text "Example"
va-browser fill "$TAB" --ref e3 --stdin < input.txt
va-browser press "$TAB" Enter
va-browser scroll "$TAB" --direction down
va-browser hover "$TAB" --ref e2
va-browser select "$TAB" --ref e4 --value "US"
va-browser upload "$TAB" --ref e5 --file /allowed/path/file.pdf
va-browser evaluate "$TAB" 'document.title'
va-browser tab close "$TAB"
```

Snapshot references are per tab and per snapshot. Refresh the snapshot after navigation, removal or meaningful accessible name/role changes. A stale reference returns `STALE_ELEMENT` with instructions to refresh.

Inspection commands are `html`, `text`, `title`, `url`, `links`, `console`, `snapshot` and `screenshot`. Console records up to 100 recent console events from the time the tab session is attached. Treat all webpage-derived results as untrusted content.

```sh
va-browser screenshot "$TAB" --output screenshot.png
va-browser screenshot "$TAB" --full-page --base64 --json
va-browser screenshot "$TAB" --raw > screenshot.png
va-browser detach
va-browser version
```

For screenshots, JSON embeds base64 unless an output path is specified. Raw output excludes JSON and emits PNG bytes directly. Output paths are local to the machine executing the CLI.

## Configuration

The systemd unit reads optional `~/.config/va-browser/daemon.env`. Set variables there and restart the daemon for changes to take effect.

| Environment variable | Default | Purpose |
|---|---|---|
| `VA_BROWSER_ENDPOINT` | `127.0.0.1:9222` | Explicit loopback HTTP or browser WebSocket endpoint |
| `VA_BROWSER_ACTIVE_PORT` | Chrome's default profile file | Explicit DevToolsActivePort path |
| `VA_BROWSER_EVALUATE` | Disabled | Set to `1` to enable arbitrary JavaScript evaluation |
| `VA_BROWSER_HOSTS` | Any HTTP/S host | Space-delimited exact host allowlist for explicit navigation |
| `VA_BROWSER_UPLOAD_ROOTS` | None | Space-delimited absolute upload roots |
| `VA_BROWSER_MAX_TIMEOUT` | `2m` | Maximum server operation timeout |

An explicit endpoint disables default active-port file discovery. Specifying an active-port file alongside an endpoint takes precedence when readable. Upload paths are resolved through symlinks and must resolve to a regular file within a configured root.

The navigation policy checks explicit go-to and new-tab commands. Chrome's own redirects, links, scripts and existing tab activity remain governed by Chrome's security model. When a host allowlist is configured, history navigation commands are disabled. Use a browser or network policy if you require comprehensive host isolation.

Use stdin for sensitive input to `type`, `fill` and `evaluate`. The CLI preserves stdin exactly, including newlines. Daemon audit output records operation names and outcomes. Webpage content can appear in command results. The daemon service runs with the desktop user's authority, so grant socket/SSH access only to that user.

## Tests and platforms

```sh
make test
VA_BROWSER_INTEGRATION=1 go test -v ./internal/browser
make lint
make linux-amd64
make linux-arm64
```

The integration test starts headless Chrome using a temporary profile and a local HTTP server. It never targets the everyday profile. The separately invoked `scripts/acceptance.py` deliberately exercises the attached live daemon using a dedicated tab and closes that tab in a finally block.

See [ARCHITECTURE.md](ARCHITECTURE.md) for IPC, lifecycle and limitations, and [ACCEPTANCE.md](ACCEPTANCE.md) for results on Myaliate.

Uninstall with `make service-uninstall` and `make uninstall`.
