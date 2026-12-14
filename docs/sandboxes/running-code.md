---
title: "Running Code in Sandboxes"
description: "Run commands and code in a Convox Sandbox, keep shell sessions and terminals, read and write files, use git and read resource metrics."
slug: running-code-in-sandboxes
url: /sandboxes/running-code
---

# Running Code in Sandboxes

A started sandbox takes commands, code snippets, file operations, shell sessions, terminals and git operations through the Sandbox API. These are toolbox calls: they need the sandbox in `started` (409 `sandbox_not_started` otherwise), count as activity for its auto-stop timer, and share a limit of 1200 requests a minute per organization.

Python:

```python
from convox_sandbox import Convox

cx = Convox()
sandbox = cx.create()
res = sandbox.process.exec("python3 --version")
print(res.exit_code, res.result)
```

JavaScript:

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox();
const sandbox = await cx.create();
const res = await sandbox.process.executeCommand("python3 --version");
console.log(res.exitCode, res.result);
```

## The Sandbox Agent

Sandboxes from the built-in images, and from snapshots built with the agent, run `sandboxd`, the sandbox agent, as their main process. Some calls need it:

| Call | Built-in images and agent snapshots | Other images |
|------|-------------------------------------|--------------|
| Commands, code runs, files | yes | yes, through shell commands in the image |
| Sessions, terminals, git, metrics | yes | 400 `requires_sandbox_agent` |

An image without the agent needs `/bin/sh` and the tools the calls use (`base64`, `timeout`, `stat`, `head`, `grep`, `find`, `tar`). A missing tool answers 422 `image_missing_tools` with its name. See [Sandbox Images](/sandboxes/images).

## Commands

`exec` in Python and `executeCommand` in JavaScript run a command with `/bin/sh -c`, as the image's user, in the image's working directory unless `cwd` is given:

| Option | Effect |
|--------|--------|
| `cwd` | Working directory for this command |
| `env` | Extra environment variables for this command |
| `timeout` | Seconds before the command is killed. It then returns exit code `124`, `timed_out` set and the output so far. The SDKs default to 10 seconds; `0` means no limit |
| `on_output` (`onOutput`) | Called with each chunk of output as it arrives |

stdout and stderr are merged into `result`. A non-zero exit code is returned, not raised. Output past 10 MiB is dropped and `truncated` is set.

```python
res = sandbox.process.exec(
    "pip install --quiet requests && python3 -c 'import requests; print(requests.__version__)'",
    timeout=120,
    on_output=lambda chunk: print(chunk, end=""),
)
if res.exit_code != 0:
    print("failed:", res.result)
```

```javascript
const res = await sandbox.process.executeCommand("ls -la && df -h .", {
  cwd: "/home/convox",
  timeout: 60,
  onOutput: (chunk) => process.stdout.write(chunk),
});
```

The API is `POST /apis/v1/sandboxes/{id}/toolbox/process/execute` with `command`, `cwd`, `env` and `timeout`; an absent or `0` timeout there means no limit. With `Accept: application/x-ndjson` the response streams `output` lines, a `heartbeat` every 15 seconds, and a final `exit` line.

The SDKs never retry a command, because a retry could run it twice. A command that runs longer than the sandbox's `auto_stop_interval` with no other calls can be stopped with the sandbox; see [Timers](/sandboxes/lifecycle#timers).

## Code Runs

`code_run` (`codeRun`) writes a snippet to a file under `/tmp/.convox` and runs it with `python3` or `node`, then removes it:

```python
res = sandbox.process.code_run("import sys; print(sys.version)")
print(res.result)
```

```javascript
const sandbox = await cx.create({ snapshot: "convox-node", language: "javascript" });
const res = await sandbox.process.codeRun("console.log(6 * 7)");
console.log(res.result);
```

The SDKs pick the interpreter from the `language` the sandbox was created with: `python` runs `python3`, and `javascript` or `typescript` runs `node`, which runs the snippet as JavaScript. A handle from `get()` or `list()` uses Python. `python3` is in every built-in image; `node` is in `convox-node` and `convox-universal`. Code runs take `argv`, `env` and `timeout` like commands. The Python SDK and the API also return the output in `artifacts.stdout`; the JavaScript SDK returns it in `result` only.

## Sessions

A session keeps a shell's state between commands: the working directory and exported variables carry over. Sessions need the agent, and are available in the Python SDK and the API.

```python
from convox_sandbox import SessionExecuteRequest

sandbox.process.create_session("build")
sandbox.process.execute_session_command("build", SessionExecuteRequest(command="mkdir -p app && cd app && export CI=1"))
res = sandbox.process.execute_session_command("build", SessionExecuteRequest(command="pwd && echo $CI"))
print(res.output)

started = sandbox.process.execute_session_command(
    "build", SessionExecuteRequest(command="python3 -m http.server 8000", run_async=True)
)
print(sandbox.process.get_session_command_logs("build", started.cmd_id))
sandbox.process.delete_session("build")
```

| Call | Python | API |
|------|--------|-----|
| Create a session | `create_session(id)` | `POST .../toolbox/process/session` |
| List, describe | `list_sessions()`, `get_session(id)` | `GET .../toolbox/process/session[/{sid}]` |
| Run a command | `execute_session_command(id, req)` | `POST .../session/{sid}/exec` |
| Describe a command | `get_session_command(id, cmd_id)` | `GET .../session/{sid}/command/{cid}` |
| Read its output | `get_session_command_logs`, `follow_session_command_logs` | `GET .../command/{cid}/logs`, with `follow=true` to stream until it exits |
| Write to its stdin | `send_session_command_input` | `POST .../command/{cid}/input` |
| Delete a session | `delete_session(id)` | `DELETE .../session/{sid}`. Its running commands are killed |

A session ID is 1 to 64 letters, digits, `.`, `_` or `-`, starting with a letter or digit. A sandbox holds at most 32 sessions (409 `session_limit`). `run_async` returns the command ID at once; `exit_code` stays empty until the command ends. A command's log keeps its last 10 MiB of output.

## Terminals

A terminal is a pseudo-terminal running the login shell, or a command you name. Terminals need the agent, and are available in the Python SDK and the API. The sandbox's page in the Console also opens one, with **Open terminal**.

```python
from convox_sandbox import PtySize

pty = sandbox.process.create_pty_session(
    "shell", on_data=lambda data: print(data.decode(), end=""), pty_size=PtySize(cols=120, rows=30)
)
pty.send_input("ls -la\nexit\n")
result = pty.wait(timeout=30)
print(result.exit_code)
```

| Call | Python | API |
|------|--------|-----|
| Start a terminal | `create_pty_session(id, ...)` | `POST .../toolbox/process/pty` with `id`, `cwd`, `envs`, `cols`, `rows`, `command` |
| Connect | `connect_pty_session(id)` | `GET .../toolbox/process/pty/{ptyId}/connect` (websocket) |
| Resize | `resize_pty_session(id, size)` | `POST .../pty/{ptyId}/resize` |
| List, describe | `list_pty_sessions()`, `get_pty_session_info(id)` | `GET .../toolbox/process/pty[/{ptyId}]` |
| Kill | `kill_pty_session(id)` | `DELETE .../pty/{ptyId}` |

A sandbox runs at most 16 terminals at once (409 `pty_limit`). The default size is 80 by 24. A terminal keeps running when its connection closes, and a new connection first replays its recent output, up to 1 MiB. The websocket carries terminal bytes in binary frames and ends with the text frame `{"type":"exit","exit_code":n}`. It refuses requests with an `Origin` header, so browsers cannot connect to it directly.

For an interactive shell from your own machine, use `convox sandbox ssh`. See [SSH and Terminal](/sandboxes/ssh-and-terminal).

## Files

Paths are POSIX paths in the sandbox. A relative path resolves from the image's working directory, `/home/convox` in the built-in images. Uploads create missing parent directories.

```python
sandbox.fs.upload_file(b"print('hello')\n", "/home/convox/app/main.py")
sandbox.fs.upload_file("./data.csv", "/home/convox/data.csv", mode="0644")
print(sandbox.fs.download_file("/home/convox/app/main.py"))
for f in sandbox.fs.list_files("/home/convox/app"):
    print(f.name, f.size, f.permissions)
```

```javascript
await sandbox.fs.uploadFile("print('hello')\n", "/home/convox/app/main.py");
const data = await sandbox.fs.downloadFile("/home/convox/app/main.py");
console.log(new TextDecoder().decode(data));
for (const f of await sandbox.fs.listFiles("/home/convox/app")) {
  console.log(f.name, f.size, f.permissions);
}
```

| Operation | Python | JavaScript | API (`/apis/v1/sandboxes/{id}/toolbox/files...`) | Notes |
|-----------|--------|------------|-------------------------------------------------|-------|
| Upload | `upload_file` | `uploadFile` | `PUT /upload?path=&mode=` | Body is the file's bytes. `mode` is octal, such as `0644` |
| Upload several | `upload_files` | | `POST /bulk-upload` | A tar whose member names are absolute paths. Modes are kept. One result per file, in order |
| Download | `download_file` | `downloadFile` | `GET /download?path=` | |
| Download several | `download_files` | | `POST /bulk-download` | 1 to 1000 absolute paths. A tar whose first member is `.convox/manifest.json` |
| List a directory | `list_files` | `listFiles` | `GET ?path=` | Name, path, size, mode, owner, group, modification time |
| Describe | `get_file_info` | `getFileInfo` | `GET /info?path=` | |
| Create a directory | `create_folder` | `createFolder` | `POST /folder` | Creates missing parents |
| Delete | `delete_file` | `deleteFile` | `DELETE ?path=&recursive=` | A directory that is not empty needs `recursive` |
| Move or rename | `move_files` | `moveFiles` | `POST /move` | |
| Change mode or owner | `set_file_permissions` | | `POST /permissions` | `mode`, `owner`, `group` |
| Find lines | `find_files` | | `GET /find?path=&pattern=` | A grep pattern. Returns file, line number and line |
| Find files by name | `search_files` | | `GET /search?path=&pattern=` | A glob, such as `*.py` |
| Replace text | `replace_in_files` | | `POST /replace` | 1 to 1000 files. Replaces every literal occurrence; one result per file |

A single upload is at most 100 MiB; a larger one is refused with 413 `file_too_large` and leaves no file behind. Bulk calls report a failure per file and never raise for one. File errors use these codes:

| Code | Status |
|------|--------|
| `file_not_found` | 404 |
| `permission_denied` | 403 |
| `is_directory`, `not_a_directory`, `invalid_path` | 400 |
| `directory_not_empty` | 409 |
| `file_too_large` | 413 |

## Git

Git operations run `git` in the sandbox. They need the agent, and are available in the Python SDK and the API.

```python
sandbox.git.clone("https://github.com/my-org/my-repo.git", "/home/convox/repo", branch="main",
                  username="x-access-token", password=token)
sandbox.process.exec("cd /home/convox/repo && make test", timeout=600)
status = sandbox.git.status("/home/convox/repo")
sandbox.git.add("/home/convox/repo", ["src/app.py"])
sandbox.git.commit("/home/convox/repo", "Fix the parser", author="Review Bot", email="bot@example.com")
sandbox.git.push("/home/convox/repo", username="x-access-token", password=token)
```

| Operation | Python | API (`.../toolbox/git/...`) | Notes |
|-----------|--------|-----------------------------|-------|
| Clone | `clone(url, path, branch, commit_id, username, password)` | `POST /clone` | `url` is an `http(s)`, `ssh`, `git` or `file` URL. `commit_id` checks out a detached commit |
| Status | `status(path)` | `GET /status?path=` | Current branch, commits ahead and behind, whether the branch is published, changed files |
| Stage | `add(path, files)` | `POST /add` | Paths relative to the repository |
| Commit | `commit(path, message, author, email)` | `POST /commit` | Returns the new commit's sha. `allow_empty` permits an empty commit |
| Push | `push(path, username, password)` | `POST /push` | Pushes the current branch, setting its upstream on `origin` when it has none |
| Pull | `pull(path, username, password)` | `POST /pull` | Merges the upstream; never rebases |
| Branches | `branches`, `create_branch`, `delete_branch`, `checkout_branch` | `GET`, `POST`, `DELETE /branches`; `POST /checkout` | A new branch starts at the current commit without switching to it. Only fully merged branches are deleted |

`username` and `password` are used for the one call and are not stored in the repository's configuration. Code running in the sandbox can read them while the call runs, so pass a token scoped to the repository. An image without `git` answers `image_missing_tools`.

## Metrics

Metrics need the agent:

```python
m = sandbox.get_metrics()
print(m.cpu_utilization, m.memory_usage, m.disk_usage)
```

```javascript
const m = await sandbox.getMetrics();
console.log(m.cpu_utilization, m.memory_usage, m.disk_usage);
```

`GET /apis/v1/sandboxes/{id}/toolbox/metrics` samples for 200 ms and returns:

| Field | Unit |
|-------|------|
| `cpu_utilization` | percent of `cpu_limit` |
| `cpu_limit` | vCPU |
| `memory_usage`, `memory_limit` | bytes |
| `memory_utilization` | percent |
| `disk_usage`, `disk_limit` | bytes used under the home directory, and the disk limit in bytes |
| `disk_utilization` | percent |
| `disk_approximate` | `true` when the home directory was too large to measure in time; `disk_usage` is then a lower bound |

## Important Considerations

- The JavaScript SDK covers commands, code runs and the file calls listed above. Use the Python SDK or the API for sessions, terminals, git and the other file calls.
- Toolbox calls answer 409 `sandbox_not_started` on a sandbox that is not `started`. Start it first; see [Sandbox Lifecycle](/sandboxes/lifecycle).
- Files written outside the home directory do not survive a stop. Install tools in the image instead; see [Sandbox Images](/sandboxes/images).
- Toolbox requests past 1200 a minute per organization answer 429 `rate_limited` with `Retry-After`. The SDKs wait and retry calls that are safe to repeat, and never retry a command.

## See Also

- [Sandboxes](/sandboxes)
- [Sandbox Lifecycle](/sandboxes/lifecycle)
- [Sandbox Images](/sandboxes/images)
- [SSH and Terminal](/sandboxes/ssh-and-terminal)
- [Secrets and Domain Allow-Lists](/sandboxes/secrets)
