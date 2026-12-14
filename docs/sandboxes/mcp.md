---
title: "MCP Server"
description: "Serve Convox sandboxes to any MCP client over stdio with the convox-sandbox mcp command, including its tools, configuration and scope."
slug: mcp-server
url: /sandboxes/mcp
---

# MCP Server

The `convox-sandbox` Python package includes an MCP server. It gives an MCP client tools to create sandboxes on your Rack, run commands and code in them, and move files in and out. The server speaks MCP over stdio, and the client starts it as `convox-sandbox mcp`.

## Installing

```bash
$ pip install 'convox-sandbox[mcp]'
```

The package needs Python 3.10 or later. The `mcp` extra installs the MCP library. Without it, `convox-sandbox mcp` prints `the MCP server needs the extra: pip install 'convox-sandbox[mcp]'` and exits with status `1`.

## Configuring a Client

The server reads its settings from the environment:

| Variable | Required | Value |
|----------|----------|-------|
| `CONVOX_DEPLOY_KEY` | Yes | A Sandbox key, see [Authentication](/sandboxes/authentication) |
| `CONVOX_API_URL` | No | The Console URL. Default `https://console.convox.com` |
| `CONVOX_TARGET` | No | The ID of the Rack to create sandboxes on. Needed when the organization has more than one Rack enabled for sandboxes and none is its default |
| `CONVOX_SANDBOX_MCP_ALL` | No | `1` lets the tools act on every sandbox the key can reach. See [Scope](#scope) |

Most MCP clients take a JSON entry in this form:

```json
{
  "mcpServers": {
    "convox-sandbox": {
      "command": "convox-sandbox",
      "args": ["mcp"],
      "env": {
        "CONVOX_DEPLOY_KEY": "<sandbox key>",
        "CONVOX_TARGET": "<rack id>"
      }
    }
  }
}
```

The client runs `convox-sandbox` itself, so the command must be on the client's `PATH`. If it is not, give the full path that `which convox-sandbox` prints.

Use a Sandbox key for the server and nothing else. The client can run any command in the sandboxes it creates, and the key is refused for Rack and App commands. Use the client's own approval prompts if a person should review commands before they run.

## Tools

| Tool | Arguments | Result |
|------|-----------|--------|
| `create_sandbox` | `name`, `image`, `snapshot`, `language` (`python`, `javascript` or `typescript`), `labels`, `auto_stop_interval` (idle minutes, `0` never stops) | Creates a sandbox and waits until it is started. With no `image` or `snapshot`, the default Python image |
| `list_sandboxes` | `labels` | The sandboxes in scope, filtered to those carrying every given label |
| `get_sandbox` | `sandbox_id` (ID or name) | The sandbox's ID, name, state, target, image and labels |
| `start_sandbox` | `sandbox_id` | Starts a stopped or archived sandbox and waits until it is started |
| `stop_sandbox` | `sandbox_id` | Stops the sandbox. Its files are kept |
| `delete_sandbox` | `sandbox_id` | Deletes the sandbox and its files |
| `execute_command` | `sandbox_id`, `command`, `cwd`, `timeout` (seconds, default `300`) | `exit_code`, `output` (stdout and stderr together) and `timed_out` |
| `code_run` | `sandbox_id`, `code`, `argv`, `timeout` (seconds, default `300`) | Runs the code with `python3`, or `node` in JavaScript sandboxes, and returns the same fields as `execute_command` |
| `write_file` | `sandbox_id`, `path`, `content` | Writes a UTF-8 text file, creating parent directories |
| `read_file` | `sandbox_id`, `path` | The file's text, up to 1 MiB. A longer file is cut with a note giving its size, and invalid UTF-8 is replaced |
| `list_files` | `sandbox_id`, `path` (default `.`) | Each entry's `name`, `path`, `is_dir` and `size` |

## Scope

The tools act only on sandboxes the server created since it started. `list_sandboxes` shows only those, and the other tools refuse any other sandbox with an error that names `CONVOX_SANDBOX_MCP_ALL`. Text that reaches the model through a web page or a file therefore cannot stop, read or delete the organization's other sandboxes. Set `CONVOX_SANDBOX_MCP_ALL=1` to let the server manage every sandbox the key can reach.

Sandboxes outlive the server. A sandbox the server created stops after 15 idle minutes unless `create_sandbox` set another `auto_stop_interval`, and it is kept until it is deleted. A restarted server cannot reach the previous run's sandboxes unless `CONVOX_SANDBOX_MCP_ALL=1` is set. See [Sandbox Lifecycle](/sandboxes/lifecycle) for the stop, archive and delete timers.

## Embedding the Server

`create_server()` returns the server for use in your own Python process:

```python
from convox_sandbox.mcp_server import create_server

server = create_server()
server.run(transport="stdio")
```

`create_server(all_sandboxes=True)` has the same effect as `CONVOX_SANDBOX_MCP_ALL=1`.

## See Also

- [Authentication](/sandboxes/authentication)
- [Running Code](/sandboxes/running-code)
- [Agent Frameworks](/sandboxes/frameworks)
- [LangChain Deep Agents](/sandboxes/langchain)
