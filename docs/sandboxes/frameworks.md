---
title: "Agent Frameworks"
description: "Give an agent a Convox sandbox through the OpenAI Agents SDK, Pydantic AI, Google ADK, CrewAI, Mastra or the Vercel AI SDK."
slug: agent-frameworks
url: /sandboxes/frameworks
---

# Agent Frameworks

Each example on this page gives an agent a Convox sandbox through the framework's own tool mechanism: one sandbox per run, a tool that runs shell commands and a tool that runs Python, and the sandbox deleted when the run ends.

| Framework | Language | Install |
|-----------|----------|---------|
| [OpenAI Agents SDK](#openai-agents-sdk) | Python | `pip install convox-sandbox openai-agents` |
| [Pydantic AI](#pydantic-ai) | Python | `pip install convox-sandbox pydantic-ai` |
| [Google ADK](#google-adk) | Python | `pip install convox-sandbox google-adk` |
| [CrewAI](#crewai) | Python | `pip install convox-sandbox crewai` |
| [Mastra](#mastra) | TypeScript | `npm install @convox-dev/sandbox @mastra/core zod` |
| [Vercel AI SDK](#vercel-ai-sdk) | TypeScript | `npm install @convox-dev/sandbox ai zod` |

Every example needs `CONVOX_DEPLOY_KEY` set to a Sandbox key (see [Authentication](/sandboxes/authentication)), `CONVOX_TARGET` set to a Rack ID when the organization has more than one Rack enabled for sandboxes and none is its default, and your model provider's credentials as the framework expects them. Replace `<provider>` and `<model>` with your model.

The tools pass a 300 second timeout, because both SDKs give a command 10 seconds when no timeout is set. For LangChain Deep Agents, use [langchain-convox](/sandboxes/langchain). Any MCP client can use the [MCP server](/sandboxes/mcp).

## OpenAI Agents SDK

```python
import asyncio

from agents import Agent, Runner, function_tool
from convox_sandbox import AsyncConvox


async def main() -> None:
    async with AsyncConvox() as cx:
        sandbox = await cx.create()
        try:

            @function_tool
            async def execute_command(command: str) -> str:
                """Run a shell command in the sandbox and return its exit code and output."""
                res = await sandbox.process.exec(command, timeout=300)
                return f"exit {res.exit_code}\n{res.result}"

            @function_tool
            async def run_python(code: str) -> str:
                """Run Python code in the sandbox and return its output."""
                res = await sandbox.process.code_run(code, timeout=300)
                return f"exit {res.exit_code}\n{res.result}"

            agent = Agent(
                name="coder",
                instructions="Solve the task by running code in the sandbox. Check your work by running it.",
                tools=[execute_command, run_python],
            )
            result = await Runner.run(agent, "What is the 30th Fibonacci number? Compute it.")
            print(result.final_output)
        finally:
            await sandbox.delete()


asyncio.run(main())
```

The agent uses the SDK's default model unless you pass `model=` to `Agent`. The OpenAI Agents SDK also connects to MCP servers: `MCPServerStdio` running `convox-sandbox mcp` gives the agent the full [MCP tool set](/sandboxes/mcp#tools), including creating sandboxes.

## Pydantic AI

```python
from dataclasses import dataclass

from convox_sandbox import Convox, Sandbox
from pydantic_ai import Agent, RunContext


@dataclass
class Deps:
    sandbox: Sandbox


agent = Agent(
    "<provider>:<model>",
    deps_type=Deps,
    instructions="Solve the task by running code in the sandbox. Check your work by running it.",
)


@agent.tool
def execute_command(ctx: RunContext[Deps], command: str) -> str:
    """Run a shell command in the sandbox and return its exit code and output."""
    res = ctx.deps.sandbox.process.exec(command, timeout=300)
    return f"exit {res.exit_code}\n{res.result}"


@agent.tool
def run_python(ctx: RunContext[Deps], code: str) -> str:
    """Run Python code in the sandbox and return its output."""
    res = ctx.deps.sandbox.process.code_run(code, timeout=300)
    return f"exit {res.exit_code}\n{res.result}"


with Convox() as cx, cx.create() as sandbox:
    result = agent.run_sync("How many primes are below 10,000? Compute it.", deps=Deps(sandbox))
    print(result.output)
```

`with cx.create() as sandbox` deletes the sandbox when the block ends.

## Google ADK

ADK turns plain functions into tools from their signatures and docstrings. Put this in `my_agent/agent.py`, with `from . import agent` in `my_agent/__init__.py`:

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams
from google.adk.agents import Agent

sandbox = Convox().create(CreateSandboxFromSnapshotParams(auto_delete_interval=0))


def execute_command(command: str) -> dict:
    """Run a shell command in the sandbox.

    Args:
        command: The command, run by /bin/sh -c.

    Returns:
        The exit code and combined output.
    """
    res = sandbox.process.exec(command, timeout=300)
    return {"exit_code": res.exit_code, "output": res.result}


def run_python(code: str) -> dict:
    """Run Python code in the sandbox.

    Args:
        code: The Python source.

    Returns:
        The exit code and output.
    """
    res = sandbox.process.code_run(code, timeout=300)
    return {"exit_code": res.exit_code, "output": res.result}


root_agent = Agent(
    name="coder",
    model="<model>",
    instruction="Solve the task by running code in the sandbox. Check your work by running it.",
    tools=[execute_command, run_python],
)
```

Run it from the parent directory with `adk run my_agent`, or `adk web`. The sandbox is created when ADK loads the agent. `auto_delete_interval=0` deletes it when it stops, which happens after 15 idle minutes by default. Call `sandbox.delete()` to remove it sooner.

## CrewAI

```python
from convox_sandbox import Convox
from crewai import Agent, Crew, Task
from crewai.tools import tool

sandbox = Convox().create()


@tool("Run a shell command")
def execute_command(command: str) -> str:
    """Run a shell command in the sandbox and return its exit code and output."""
    res = sandbox.process.exec(command, timeout=300)
    return f"exit {res.exit_code}\n{res.result}"


@tool("Run Python code")
def run_python(code: str) -> str:
    """Run Python code in the sandbox and return its output."""
    res = sandbox.process.code_run(code, timeout=300)
    return f"exit {res.exit_code}\n{res.result}"


engineer = Agent(
    role="Software engineer",
    goal="Answer questions by writing and running code",
    backstory="You check every answer by running it.",
    tools=[execute_command, run_python],
)
task = Task(
    description="What is the 30th Fibonacci number? Compute it.",
    expected_output="The number",
    agent=engineer,
)

try:
    print(Crew(agents=[engineer], tasks=[task]).kickoff())
finally:
    sandbox.delete()
```

Configure the crew's LLM as CrewAI expects, with the `llm` argument of `Agent` or CrewAI's environment variables. The Console's **Get started** panel on the **Sandboxes** page shows the same pattern.

## Mastra

```typescript
import { Agent } from "@mastra/core/agent";
import { createTool } from "@mastra/core/tools";
import { Convox, type Sandbox } from "@convox-dev/sandbox";
import { z } from "zod";

function sandboxTools(sandbox: Sandbox) {
  return {
    executeCommand: createTool({
      id: "execute-command",
      description: "Run a shell command in the sandbox and return its exit code and output.",
      inputSchema: z.object({ command: z.string() }),
      execute: async ({ command }) => {
        const res = await sandbox.process.executeCommand(command, { timeout: 300 });
        return { exitCode: res.exitCode, output: res.result };
      },
    }),
    runPython: createTool({
      id: "run-python",
      description: "Run Python code in the sandbox and return its output.",
      inputSchema: z.object({ code: z.string() }),
      execute: async ({ code }) => {
        const res = await sandbox.process.codeRun(code, { timeout: 300 });
        return { exitCode: res.exitCode, output: res.result };
      },
    }),
  };
}

const sandbox = await new Convox().create();
try {
  const agent = new Agent({
    id: "coder",
    name: "coder",
    instructions: "Solve the task by running code in the sandbox. Check your work by running it.",
    model: "<provider>/<model>",
    tools: sandboxTools(sandbox),
  });
  const res = await agent.generate("What is the 30th Fibonacci number? Compute it.");
  console.log(res.text);
} finally {
  await sandbox.delete();
}
```

This uses the Mastra 1.x API. Mastra releases before 1.0 pass a tool's input as `context` (`execute: async ({ context }) => ...`).

## Vercel AI SDK

```typescript
import { Convox } from "@convox-dev/sandbox";
import { generateText, stepCountIs, tool } from "ai";
import { z } from "zod";

const sandbox = await new Convox().create();
try {
  const { text } = await generateText({
    model: "<provider>/<model>",
    stopWhen: stepCountIs(10),
    system: "Solve the task by running code in the sandbox. Check your work by running it.",
    prompt: "How many primes are below 10,000? Compute it.",
    tools: {
      executeCommand: tool({
        description: "Run a shell command in the sandbox and return its exit code and output.",
        inputSchema: z.object({ command: z.string() }),
        execute: async ({ command }) => {
          const res = await sandbox.process.executeCommand(command, { timeout: 300 });
          return { exitCode: res.exitCode, output: res.result };
        },
      }),
      runPython: tool({
        description: "Run Python code in the sandbox and return its output.",
        inputSchema: z.object({ code: z.string() }),
        execute: async ({ code }) => {
          const res = await sandbox.process.codeRun(code, { timeout: 300 });
          return { exitCode: res.exitCode, output: res.result };
        },
      }),
    },
  });
  console.log(text);
} finally {
  await sandbox.delete();
}
```

This uses AI SDK 5 or later, where `model` takes a model string or a provider instance. On AI SDK 4, pass a provider instance as `model`, and use `parameters` instead of `inputSchema` and `maxSteps: 10` instead of `stopWhen`.

## See Also

- [LangChain Deep Agents](/sandboxes/langchain)
- [MCP Server](/sandboxes/mcp)
- [Running Code](/sandboxes/running-code)
- [Secrets and Domain Allow-Lists](/sandboxes/secrets)
