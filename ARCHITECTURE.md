# Architecture

```
SSH processes             local desktop account
  va-browser CLI ──────── Unix socket
                              │
                        va-browser daemon
                              │
                        browser WebSocket
                              │
                       authenticated Chrome
                          │           │
                     CDP target   CDP target
```

## Lifecycle

The service starts disconnected. An attach request creates a remote chromedp allocator and uses the browser-level target enumeration API to establish a CDP connection without opening a tab. The WebSocket belongs to the daemon lifetime context. Browser discovery and attach are serialized. The connection generation counter increments on each successful browser connection. A monitor detects WebSocket loss; a background loop attempts reconnection using bounded exponential backoff. Explicit detach disables reconnection.

The daemon enumerates page targets by stable CDP target ID. Per-target contexts are created lazily and retained across client operations. Each context uses chromedp's detach-on-cancel option so context cancellation leaves the Chrome tab open. Tab-target destruction events remove the corresponding context and references. A per-tab semaphore serializes operations, allowing separate tabs to run concurrently. Operation contexts propagate request deadlines independently of the daemon's root connection. The daemon handles SIGINT and SIGTERM and the user service restarts on failure.

The socket is `$XDG_RUNTIME_DIR/va-browser-UID/daemon.sock` or the canonical /run/user/UID directory when XDG_RUNTIME_DIR is missing and the user runtime directory is available. Otherwise it uses a private directory beneath the system temporary directory. The directory is owned by the current UID with mode 0700. The socket is mode 0600. Both peers check Linux SO_PEERCRED. A flock-held lock file prevents concurrent daemon ownership and permits recovery of stale sockets.

## IPC protocol v1

One JSON request and one JSON response per Unix stream connection. Each object is terminated by a newline. The CLI derives a request deadline from its timeout. The server clamps durations to the configured maximum. Request input is bounded to 1 MiB and client response input to 128 MiB.

Request example:

```json
{"command":"navigate","tab_id":"TARGET_ID","args":{"url":"https://example.org"},"timeout_ns":30000000000}
```

Command names match the CLI, including spaces in tab subcommands. Arguments are strings, using names identical to the CLI flags, except `full_page`. Tab-less commands omit `tab_id`. An omitted or nonpositive timeout defaults to 30 seconds.

Success response:

```json
{"ok":true,"command":"navigate","data":{"tab_id":"TARGET_ID","url":"https://example.org/","title":"Example Domain"}}
```

Error response:

```json
{"ok":false,"command":"click","error":{"code":"STALE_ELEMENT","message":"Element reference is no longer valid. Take a new snapshot.","retryable":true}}
```

The CLI returns exit code 0 on success, 1 on operation failure, 2 on invalid CLI arguments, and 124 on a server-reported timeout. Screenshot data uses standard base64 PNG. Tab listings use CDP TargetInfo JSON fields (including `targetId`). New-tab returns `tab_id`.

## Accessibility and interaction

Chrome's Accessibility.getFullAXTree provides computed names, roles, conditions, and backend DOM node identifiers. The snapshot code selects useful content and creates numeric references for supported interactive roles and headings. An optional CSS scope filters descendants. Each snapshot replaces its reference map. The daemon uses a monotonic reference counter across tabs so old references cannot be mistaken for recent references while the daemon is running.

The daemon checks the document epoch and resolves the referenced backend DOM node through the current accessibility tree, validating its role and name. The target operation resolves that same backend node to a DOM object and checks connectivity before interaction. It uses CDP mouse and keyboard input for clicking and text insertion. File selection uses DOM.setFileInputFiles, with regular-file validation.

## Security and limitations

- CDP endpoint configuration accepts only loopback hosts. The daemon does not open a TCP listener or launch Chrome.
- Chrome's approval UI controls the initial connection, and fresh connections may prompt again following restart or loss.
- Exact host allowlists apply to explicit navigation. Comprehensive network isolation uses external browser or network policies.
- Snapshots cover the main-frame accessibility tree, not out-of-process iframe trees. DOM mutation and accessible identity checks are best effort across a sequence of CDP calls.
- Console data is a bounded in-memory buffer for attached targets. Browser-generated log records and historical console messages may be incomplete.
- Arbitrary evaluation is disabled by default. Uploads are disabled until roots are configured. Screenshot output is a client-side file operation.
- Shortcuts support single named keys and literal text. Multi-key chord syntax is not implemented.
- The service starts detached on restart. A subsequent explicit attach is needed.
- A CDP connection can expose sensitive page data to the authorized desktop account. The protocol has no credential extraction command; access to SSH and the local Unix socket is the trust boundary.
