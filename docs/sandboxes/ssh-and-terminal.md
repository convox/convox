---
title: "SSH and Terminal"
description: "Open SSH sessions in a sandbox with the Convox CLI or the Python SDK, and open a shell from the Console's browser terminal."
slug: ssh-and-terminal
url: /sandboxes/ssh-and-terminal
---

# SSH and Terminal

Besides commands and file calls, there are two ways into a running sandbox: SSH for shells, `scp`, `sftp` and editors, and the terminal on the sandbox's page in the Console.

Both go through the Console and the sandbox agent, so they need a started sandbox that runs the agent: one from a [built-in image](/sandboxes/images), or from a snapshot built with the agent. Other sandboxes answer 400 `requires_sandbox_agent`. Neither needs an inbound route to the sandbox, so they work at every [isolation level](/sandboxes/isolation).

## SSH

### convox sandbox ssh

The `convox sandbox ssh` and `convox sandbox ssh-config` commands need CLI 3.26.2 or later, `ssh` and `ssh-keygen` on the `PATH`, and `CONVOX_DEPLOY_KEY` set to a [Sandbox key](/sandboxes/authentication). They talk to the Console's Sandbox API, so no Rack needs to be selected. SSH also needs `openssh-server` in the sandbox's image, which the built-in images have.

Open a shell, or run one command:

```bash
$ export CONVOX_DEPLOY_KEY=<your sandbox key>
$ convox sandbox ssh <sandbox-id>
$ convox sandbox ssh <sandbox-id> -- python3 --version
```

For `scp`, `sftp` and editors with remote SSH support, print an SSH config entry and use the host name it defines:

```bash
$ convox sandbox ssh-config <sandbox-id> > sandbox.conf
$ scp -F sandbox.conf ./data.csv convox-sandbox-<sandbox-id>:
```

| Command | Access lasts | Notes |
|---------|--------------|-------|
| `convox sandbox ssh` | 60 minutes | `--expires` sets the minutes, up to 1440 |
| `convox sandbox ssh-config` | 1440 minutes (one day) | Run it again after the access expires |

You log in as `convox`, with the home directory `/home/convox`. The CLI keeps one ed25519 key pair in its settings directory (`sandbox-ssh/id_ed25519`), created on first use, and installs its public key in the sandbox. Each connection runs through `convox sandbox proxy` as the `ssh` `ProxyCommand`, over a websocket to the Console. See [sandbox](/reference/cli/sandbox) for every flag.

### SSH Access From the Python SDK

The Python SDK creates the same access for your own SSH setup:

```python
access = sandbox.create_ssh_access(expires_in_minutes=30)
print(access.command)
```

| Call | Effect |
|------|--------|
| `create_ssh_access(expires_in_minutes, public_key)` | Installs `public_key` in the sandbox and returns an access token. Without `public_key`, a key pair is generated and `private_key` is returned this once. Access lasts 60 minutes unless set, up to 1440 |
| `validate_ssh_access(token)` | Reports whether the token still opens the sandbox |
| `revoke_ssh_access(token)` | Revokes the token. Sessions already open stay open until they close |

`access.command` is a complete `ssh` command line. It passes the token to the proxy in the `CONVOX_SANDBOX_SSH_TOKEN` environment variable, needs the Convox CLI for its `ProxyCommand`, and needs the private key in your SSH agent or passed with `-i`. The tunnel accepts the token in place of a deploy key, and sshd in the sandbox then checks the key. An expired or revoked token fails with `the SSH access token is invalid or expired; create a new one`.

The JavaScript SDK does not create SSH access; use the CLI or the API.

## Browser Terminal

The Console opens a shell in a sandbox from its detail page:

1. Open **Sandboxes** in the Console sidebar and click the sandbox's ID.
2. On the **Terminal** card, click **Open terminal**.

Each connection gets its own shell, which ends with `exit` or **Disconnect**. The terminal needs write access to the sandbox, and a started sandbox that runs the agent; otherwise the card says why it cannot open. For terminals from your own code, use the PTY sessions in [Running Code in Sandboxes](/sandboxes/running-code).

## Important Considerations

- Traffic in either direction on a terminal or SSH session counts as sandbox activity, so a command that keeps printing, such as `top` or `tail -f`, keeps the sandbox from auto-stopping. A shell idle at its prompt does not. See [Timers](/sandboxes/lifecycle#timers).

## See Also

- [Sandboxes](/sandboxes) for the Console's Sandboxes page and a sandbox's detail page
- [sandbox](/reference/cli/sandbox) for the `convox sandbox` commands
- [Running Code in Sandboxes](/sandboxes/running-code) for commands, sessions and PTY terminals from the SDKs
- [Sandbox Images](/sandboxes/images) for the images that carry the sandbox agent
- [Sandbox Authentication](/sandboxes/authentication) for the keys these calls need
