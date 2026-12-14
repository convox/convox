---
title: "sandbox"
description: "The convox sandbox commands open an SSH session in a Convox Sandbox or print an SSH config entry for it, through the Convox Console with a deploy key."
slug: sandbox
url: /reference/cli/sandbox
---
# sandbox

The `convox sandbox` commands reach a [Convox Sandbox](/sandboxes) over SSH. They talk to the Console's Sandbox API, not to a Rack, so they need no Rack selected and no `convox login`.

## Requirements

| Requirement | Detail |
|-------------|--------|
| CLI | `3.26.2` or later |
| `CONVOX_DEPLOY_KEY` | A deploy key with sandbox access: the **Sandbox** role, or a role that grants sandbox access. A deploy key with no role is refused. See [Sandbox Authentication](/sandboxes/authentication) |
| `ssh` and `ssh-keygen` | On the `PATH` |
| The sandbox | Started, and running the sandbox agent (a built-in image, or a snapshot built with the agent), with `openssh-server` in the image. SSH goes through the sandbox agent |

Each command takes the sandbox's ID or its name.

## Key Pair and Files

The CLI keeps one ed25519 key pair, `sandbox-ssh/id_ed25519`, in its settings directory, and creates it with `ssh-keygen` the first time a command runs. Each command sends the public key to the Console, which installs it in the sandbox. The same `sandbox-ssh` directory holds the sandboxes' host keys (`known_hosts`) and one access token file per sandbox (`token-<sandbox-id>`).

| OS | Settings directory |
|----|--------------------|
| Linux | `~/.config/convox`, or `$XDG_CONFIG_HOME/convox` |
| macOS | `~/Library/Preferences/convox` |
| Windows | `%LOCALAPPDATA%\convox` |

`CONVOX_CONFIG` replaces the settings directory on every OS.

## Console Address

| Source | Used when |
|--------|-----------|
| `--api-url` | set |
| `CONVOX_API_URL` | `--api-url` is not set |
| `https://console.convox.com` | neither is set |

The address must use `https`. Plain `http` is accepted only for `localhost`, `127.0.0.1` and `::1`:

```text
ERROR: the sandbox api url must use https: http://console.example.com
```

## sandbox ssh

Open an SSH session in a sandbox, or run one command in it.

### Usage
```bash
    convox sandbox ssh <sandbox-id> [-- command...]
```

### Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--expires` | `-e` | `60` | Minutes the SSH access lasts, from `1` to `1440` |
| `--api-url` | | `CONVOX_API_URL`, else `https://console.convox.com` | Console address |

### Examples

Open a shell:
```bash
    $ export CONVOX_DEPLOY_KEY=<deploy key>
    $ convox sandbox ssh 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d
```

Run one command:
```bash
    $ convox sandbox ssh 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d -- whoami
    convox
```

## sandbox ssh-config

Print an SSH config entry for a sandbox, for `scp`, `sftp`, and editors such as VS Code Remote.

### Usage
```bash
    convox sandbox ssh-config <sandbox-id>
```

### Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--expires` | `-e` | `1440` | Minutes the SSH access lasts, from `1` to `1440` |
| `--api-url` | | `CONVOX_API_URL`, else `https://console.convox.com` | Console address |

### Examples

```bash
    $ convox sandbox ssh-config 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d
    # convox sandbox 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d: access expires 2026-12-15T14:02:11Z; run this command again after that.
    Host convox-sandbox-0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d
      HostName 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d
      User convox
      IdentityFile "/home/me/.config/convox/sandbox-ssh/id_ed25519"
      IdentitiesOnly yes
      ProxyCommand /usr/local/bin/convox sandbox proxy 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d --token-file /home/me/.config/convox/sandbox-ssh/token-0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d --api-url https://console.convox.com
      StrictHostKeyChecking accept-new
      UserKnownHostsFile "/home/me/.config/convox/sandbox-ssh/known_hosts"
```

The `Host` name uses the sandbox's ID, also when the command was given its name. Save the entry to a file, or append it to `~/.ssh/config`:

```bash
    $ convox sandbox ssh-config 0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d > sandbox.conf
    $ scp -F sandbox.conf ./data.csv convox-sandbox-0f8c2b6e-4d1a-4c7e-9b3a-2e5f6a7b8c9d:
```

## Access Expiry

`--expires` sets how long new connections are accepted. A session opened before then keeps running. After it, a new connection fails:

```text
ERROR: the SSH access token is invalid or expired; create a new one (unauthorized)
```

Run `convox sandbox ssh` or `convox sandbox ssh-config` again for new access.

## sandbox proxy

`convox sandbox proxy <sandbox-id>` is the `ssh` `ProxyCommand` that the two commands above set up. `ssh` runs it, so you do not run it yourself. It carries the SSH connection through the Console with the access token alone and needs no deploy key.

## See Also

- [Convox Sandboxes](/sandboxes)
- [SSH and Terminal](/sandboxes/ssh-and-terminal) for SSH access from the SDKs and the browser terminal
- [Sandbox Authentication](/sandboxes/authentication) for deploy keys with sandbox access
- [Deploy Keys](/management/deploy-keys)
