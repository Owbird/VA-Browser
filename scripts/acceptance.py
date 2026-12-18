#!/usr/bin/env python3
"""Exercise the installed daemon with a dedicated local test tab."""
import base64
import http.server
import json
import os
import pathlib
import subprocess
import threading
import time

CLI = os.environ.get("VA_BROWSER_CLI", str(pathlib.Path.home() / ".local/bin/va-browser"))
PAGE = b"""<!doctype html><title>VA browser acceptance</title>
<h1>Browser acceptance</h1><label>Name <input id=name></label>
<button onclick="document.querySelector('#result').textContent='Clicked'">Confirm</button>
<p id=result>Ready</p>"""

class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.end_headers()
        self.wfile.write(PAGE)

    def log_message(self, *_):
        pass

def call(*args):
    p = subprocess.run([CLI, *args, "--json"], capture_output=True, text=True)
    result = json.loads(p.stdout)
    if not result["ok"]:
        raise RuntimeError(result)
    return result.get("data")

def ids():
    return {tab["targetId"] for tab in call("tabs")}

def main():
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    before = ids()
    generation = call("status")["connection_generation"]
    print(f"Existing tabs: {len(before)}; connection generation: {generation}", flush=True)
    tab = call("tab", "new")["tab_id"]
    try:
        url = f"http://127.0.0.1:{server.server_port}/"
        navigation = call("navigate", tab, url)
        assert navigation["title"] == "VA browser acceptance", navigation
        snapshot = call("snapshot", tab)
        print("Snapshot:", json.dumps(snapshot), flush=True)
        button = next(e["ref"] for e in snapshot["entries"] if e["role"] == "button" and e["name"] == "Confirm")
        field = next(e["ref"] for e in snapshot["entries"] if e["role"] == "textbox")
        call("fill", tab, "--ref", field, "--text", "Test value")
        call("click", tab, "--ref", button)
        assert "Clicked" in call("text", tab)
        png = base64.b64decode(call("screenshot", tab, "--base64"))
        assert png.startswith(b"\x89PNG\r\n\x1a\n")
        print(f"Captured PNG ({len(png)} bytes)", flush=True)
        assert call("title", tab) == "VA browser acceptance"
        assert call("status")["connection_generation"] == generation
        print("Independent CLI processes retained connection generation", flush=True)
        ssh = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "localhost", CLI, "status", "--json"], capture_output=True, text=True)
        if ssh.returncode == 0:
            assert json.loads(ssh.stdout)["data"]["connection_generation"] == generation
            assert call("status")["connection_generation"] == generation
            print("SSH session exited; daemon and CDP generation retained", flush=True)
        else:
            print("SSH acceptance blocked:", ssh.stderr.strip(), flush=True)
        print("Dedicated page interactions passed", flush=True)
    finally:
        call("tab", "close", tab)
        for _ in range(20):
            if tab not in ids():
                break
            time.sleep(.1)
        after = ids()
        assert after == before, (len(before), len(after))
        assert call("status")["connection_generation"] == generation
        print(f"Dedicated tab closed; all {len(before)} existing tab IDs preserved", flush=True)
        server.shutdown()

if __name__ == "__main__":
    main()
