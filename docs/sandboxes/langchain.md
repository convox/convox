---
title: "LangChain Deep Agents"
description: "Run a LangChain Deep Agents agent's shell commands and file tools in a Convox sandbox with the langchain-convox package."
slug: langchain-deep-agents
url: /sandboxes/langchain
---

# LangChain Deep Agents

The `langchain-convox` package is a sandbox backend for LangChain Deep Agents. With `ConvoxSandbox` as the backend, the agent's shell commands and file tools run in a Convox sandbox on your Rack instead of on the machine that runs the agent.

## Installing

```bash
$ pip install langchain-convox
```

`langchain-convox` 0.1.0 needs Python 3.11 or later. It installs `convox-sandbox` 0.1 and `deepagents` 0.7 (0.7.32 or later).

Set `CONVOX_DEPLOY_KEY` to a Sandbox key (see [Authentication](/sandboxes/authentication)), `CONVOX_TARGET` to a Rack ID when the organization has more than one Rack enabled for sandboxes and none is its default, and your model provider's credentials as Deep Agents expects them.

## Example

```python
from deepagents import create_deep_agent
from langchain_convox import ConvoxSandbox, create_client

with create_client().create() as sandbox:
    agent = create_deep_agent(model="<provider>:<model>", backend=ConvoxSandbox(sandbox=sandbox))
    result = agent.invoke({"messages": [{"role": "user", "content": "Write fizzbuzz.py and run it."}]})
    print(result["messages"][-1].content)
```

Replace `<provider>:<model>` with your model. The sandbox is deleted when the `with` block ends.

`create_client()` returns a `convox_sandbox.Convox` client that names this integration in its User-Agent. Any `Convox` client works. `create()` takes the usual create parameters, so the sandbox can use another image, more resources, [secrets or a domain allow-list](/sandboxes/secrets):

```python
from convox_sandbox import CreateSandboxFromSnapshotParams, network

params = CreateSandboxFromSnapshotParams(snapshot="convox-node", domain_allow_list=network.combine(network.NPM))

with create_client().create(params) as sandbox:
    backend = ConvoxSandbox(sandbox=sandbox)
```

To use a sandbox that already exists, pass `create_client().get("<sandbox id or name>")`. See [Sandbox Lifecycle](/sandboxes/lifecycle) for the create parameters.

## Behavior

| Area | Behavior |
|------|----------|
| Command timeout | 30 minutes when the agent gives none. `ConvoxSandbox(sandbox=sandbox, timeout=600)` changes the default, and `0` means no limit |
| Timed-out command | Returns exit code `124` and output that starts `Command timed out after <n> seconds`, followed by the output so far |
| Command output | stdout and stderr are merged. A non-zero exit code is returned to the agent, not raised |
| File uploads and downloads | Per-file errors: `file_not_found`, `permission_denied`, `is_directory`, `invalid_path`. A relative path is refused with `invalid_path` without a request |
| Platform failures | An expired key, a deleted sandbox or a network failure raise `convox_sandbox.ConvoxError` |

To have a person approve each command before it runs, pass Deep Agents' own `interrupt_on={"execute": True}` to `create_deep_agent`, with a checkpointer so the paused run can resume.

## See Also

- [Agent Frameworks](/sandboxes/frameworks)
- [MCP Server](/sandboxes/mcp)
- [Running Code](/sandboxes/running-code)
- [Secrets and Domain Allow-Lists](/sandboxes/secrets)
