"""Discover MCP tools through clients, using private temporary client configuration."""
import argparse
import asyncio
import json
import os
import pathlib
import subprocess
import tempfile
from urllib.parse import urlsplit


async def codex_check(endpoint, directory, env):
    config = directory / "codex"
    config.mkdir(mode=0o700)
    (config / "config.toml").write_text(
        f'[mcp_servers.mongo_gateway]\nurl = {json.dumps(endpoint)}\n'
        'bearer_token_env_var = "MLC_MCP_TOKEN"\n'
    )
    proc = await asyncio.create_subprocess_exec(
        "codex", "app-server", "--listen", "stdio://",
        cwd=directory, env={**env, "CODEX_HOME": str(config)},
        stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.DEVNULL,
    )

    async def send(message):
        proc.stdin.write(json.dumps(message).encode() + b"\n")
        await proc.stdin.drain()

    async def receive(request_id):
        while line := await proc.stdout.readline():
            reply = json.loads(line)
            if reply.get("id") == request_id:
                if "result" not in reply:
                    raise RuntimeError(f"Codex rejected request {request_id} ({reply.get('error', {}).get('code')})")
                return reply["result"]
        raise RuntimeError("Codex exited before tool discovery completed")

    try:
        async with asyncio.timeout(45):
            await send({"id": 1, "method": "initialize", "params": {"clientInfo": {"name": "gateway-check", "version": "1"}}})
            await receive(1)
            await send({"method": "initialized", "params": {}})
            await send({"id": 2, "method": "mcpServerStatus/list", "params": {"serverName": "mongo_gateway", "detail": "toolsAndAuthOnly"}})
            result = await receive(2)
            server = next((s for s in result["data"] if s["name"] == "mongo_gateway"), {})
            if "run_query" not in server.get("tools", {}):
                raise RuntimeError("Codex could not discover run_query")
            print(f"Codex discovered {len(server['tools'])} gateway tools", flush=True)
    finally:
        if proc.returncode is None:
            proc.kill()
        await proc.wait()


def claude_check(endpoint, directory, env):
    config = {"type": "http", "url": endpoint, "headers": {"Authorization": "Bearer ${MLC_MCP_TOKEN}"}}
    run = dict(timeout=40, cwd=directory, env={
        **env, "CLAUDE_CONFIG_DIR": str(directory / "claude"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
    }, capture_output=True, text=True)
    added = subprocess.run(["claude", "mcp", "add-json", "--scope", "user", "mongo_gateway", "-"],
                           input=json.dumps(config), **run)
    if added.returncode != 0:
        raise RuntimeError("Claude Code could not add this temporary server definition")
    status = subprocess.run(["claude", "mcp", "list"], **run)
    if status.returncode != 0 or not any("mongo_gateway:" in line and line.endswith(" Connected") for line in status.stdout.splitlines()):
        raise RuntimeError("Claude Code could not connect to the gateway")
    print("Claude Code reported Connected", flush=True)


def check(endpoint, token):
    url = urlsplit(endpoint)
    if url.path != "/mcp" or url.username or url.password or url.query or url.fragment or not (
        url.scheme == "https" and url.hostname or url.scheme == "http" and url.hostname in ("localhost", "127.0.0.1", "::1")
    ):
        raise ValueError("Supply the HTTPS MCP endpoint or a loopback fixture")
    with tempfile.TemporaryDirectory(prefix="mlc-mcp-clients-") as temp:
        directory = pathlib.Path(temp)
        env = {
            "PATH": os.environ["PATH"], "MLC_MCP_TOKEN": token,
            "XDG_CACHE_HOME": str(directory / "cache"), "XDG_DATA_HOME": str(directory / "data"),
            "XDG_CONFIG_HOME": str(directory / "config"),
        }
        claude_check(endpoint, directory, env)
        asyncio.run(codex_check(endpoint, directory, env))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("endpoint")
    args = parser.parse_args()
    check(args.endpoint, os.environ["MLC_MCP_TOKEN"])
