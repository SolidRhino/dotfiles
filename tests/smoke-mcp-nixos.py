#!/usr/bin/env python3
"""Exercise the repo's MCP command against the exact Home Manager package."""

import json
from pathlib import Path
import queue
import subprocess
import sys
import tempfile
import threading
import time


root = Path(__file__).resolve().parents[1]
command = json.loads((root / ".omp/mcp.json").read_text())["mcpServers"]["nixos"]
assert command["command"] == "mcp-nixos", "OMP must launch the Nix-provided mcp-nixos executable"
assert command.get("args", []) == [], "MCP-NixOS must not use a package downloader"

bin_path = Path(sys.argv[1]).resolve() / "bin"
assert (bin_path / command["command"]).is_file(), "MCP executable missing from package"

with tempfile.TemporaryDirectory() as state:
    env = {
        "HOME": state,
        "XDG_CONFIG_HOME": f"{state}/config",
        "XDG_DATA_HOME": f"{state}/data",
        "XDG_STATE_HOME": f"{state}/state",
        "XDG_CACHE_HOME": f"{state}/cache",
        "PATH": f"{bin_path}:/usr/bin:/bin",
        "FASTMCP_CHECK_FOR_UPDATES": "off",
        "FASTMCP_SHOW_SERVER_BANNER": "false",
    }
    with subprocess.Popen(
        [command["command"], *command.get("args", [])],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, cwd=state, env=env,
    ) as server:
        lines = queue.Queue()

        def read_stdout():
            for line in server.stdout:
                lines.put(line)
            lines.put(None)

        threading.Thread(target=read_stdout, daemon=True).start()

        def send(message):
            server.stdin.write(json.dumps({"jsonrpc": "2.0", **message}) + "\n")
            server.stdin.flush()

        def response(request_id):
            deadline = time.monotonic() + 60
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise TimeoutError(f"MCP request {request_id} timed out")
                try:
                    line = lines.get(timeout=remaining)
                except queue.Empty as exc:
                    raise TimeoutError(f"MCP request {request_id} timed out") from exc
                if line is None:
                    raise AssertionError("MCP server exited before replying")
                message = json.loads(line)
                if message.get("id") == request_id:
                    assert "error" not in message, message
                    return message["result"]

        try:
            send({"id": 1, "method": "initialize", "params": {
                "protocolVersion": "2025-11-25", "capabilities": {},
                "clientInfo": {"name": "dotfiles-smoke", "version": "1"},
            }})
            initialized = response(1)
            assert initialized["serverInfo"]["name"] == "mcp-nixos"
            send({"method": "notifications/initialized"})
            send({"id": 2, "method": "tools/list", "params": {}})
            tools = response(2)["tools"]
            assert {"nix", "nix_versions"} <= {tool["name"] for tool in tools}, "Expected Nix tools missing"
            print(f"MCP-NixOS stdio initialized; {len(tools)} tools listed")
        finally:
            server.terminate()
            try:
                server.wait(timeout=10)
            except subprocess.TimeoutExpired:
                server.kill()
