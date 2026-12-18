# Myaliate acceptance test

Date: 2026-12-18. Fedora Linux desktop, KDE Wayland, user owbird (UID 1000), Linux AMD64, Go 1.27.0.

| Check | Result |
|---|---|
| Existing Chrome debugging endpoint | PASS – DevToolsActivePort present, port 9222; HTTP /json/version returned 404 |
| Install local executable and enable user service | PASS – service active under UID 1000 |
| Initial attach | PASS – generation 1; user confirmed Chrome approval dialog appeared and approved it |
| List existing tabs | PASS – 9 existing page target IDs |
| Open dedicated tab and navigate to local test page | PASS |
| Accessibility snapshot | PASS – heading, textbox and button refs generated |
| Interact through refs | PASS – filled textbox and clicked button; page text changed to Clicked |
| Screenshot | PASS – 13,119-byte PNG returned |
| Independent CLI invocations | PASS – all retained generation 1 |
| Repeated approval dialogs | PASS – user confirmed no additional dialog during independent invocations |
| SSH session teardown | PASS – two independent Virtual Army SSH executions returned the same active daemon PID 358104 and attached CDP generation 1 after each session exited |
| Dedicated tab closed | PASS – all 9 original target IDs preserved, test target removed |
| Existing authenticated sessions | Existing tabs remained present and daemon performed only test-tab actions; session cookies were not inspected or modified |

User service is enabled. User manager reports Linger=no. The daemon survived independent Virtual Army SSH sessions during the desktop login. Survival after the last desktop/SSH session exits has not been demonstrated.

The final upgraded service was restarted (PID 365362), attached again, and verified to have retained all nine original Chrome page target IDs. The dedicated-tab acceptance was repeated successfully against the final installed executable, returning a 13,110-byte PNG. The client also succeeded with XDG_RUNTIME_DIR unset. A final Virtual Army SSH execution without XDG_RUNTIME_DIR returned active PID 365362 and generation 1; after that session ended, a local CLI invocation returned the same PID and generation. Socket mode was verified as 0600, owned by owbird.

## Automated integration

A disposable headless Chrome profile and local HTTP test server passed attach, tab creation/navigation, accessibility snapshot, stdin-equivalent fill, reference click, stale-reference rejection, concurrent same-tab title requests, operation timeout, persistent generation, tab closure, process termination/disconnection, relaunch/reconnection and detach. IPC tests passed concurrent requests, structured JSON errors, operation deadlines, socket mode and graceful shutdown. All automated tests and go vet passed. Both Linux AMD64 and ARM64 executables built successfully. No automated test used the live profile.

## SSH verification detail

Localhost SSH authentication was unavailable. Virtual Army's configured Myaliate SSH connection succeeded without modifying Virtual Army, SSH configuration or authorization keys. No additional debugging approval was needed during the initial test's independent CLI calls.
