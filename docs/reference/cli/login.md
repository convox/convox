---
title: "login"
description: "The convox login command authenticates your CLI against a Convox Console, a prerequisite for most other commands, with token and env-var options for CI."
slug: login
url: /reference/cli/login
---
# login

The `convox login` command authenticates your CLI against a Convox Console. This is required before running most other commands. For CI/CD pipelines, you can set the `CONVOX_HOST` and `CONVOX_PASSWORD` environment variables instead of running `login`. See [Environment Variables](#environment-variables).

## login

Authenticate your CLI with a Console installation

### Usage
```bash
    convox login [hostname]
```

Without a `hostname`, the command logs in to `console.convox.com`.

### Examples
```bash
    $ convox login console.convox.com
    Authenticating with console.convox.com... OK

    $ convox login console.convox.com -t a1234567-acde-1234-abcde-123abc456def
    Authenticating with console.convox.com... OK
```

### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--token` | `-t` | CLI authentication token |

The command takes the token from the first of these that is set:

| Order | Source |
|-------|--------|
| 1 | `--token` |
| 2 | The `CONVOX_TOKEN` environment variable |
| 3 | The token already saved for that host |
| 4 | The `CLI Token: ` prompt |

A successful login saves the token for that host and makes the host the current Console. To remove a saved login, run [`convox logout`](/reference/cli/logout).

## Environment Variables

| Variable | Used by | Effect |
|----------|---------|--------|
| `CONVOX_TOKEN` | `convox login` | The token to log in with, when `--token` is not given |
| `CONVOX_HOST` | Every command that reaches a Console, and `convox logout` | The Console host, in place of the current Console |
| `CONVOX_PASSWORD` | Every command that reaches a Console | A CLI token or [deploy key](/management/deploy-keys), in place of the token saved for the host |

`CONVOX_HOST` and `CONVOX_PASSWORD` are read before the saved login, and neither value is saved. With a CLI token in `CONVOX_PASSWORD`, the CLI still saves a session ID for that host. `convox login` reads neither.

## Where the Login Is Saved

The CLI keeps its logins in its settings directory:

| OS | Settings directory |
|----|--------------------|
| Linux | `~/.config/convox`, or `$XDG_CONFIG_HOME/convox` |
| macOS | `~/Library/Preferences/convox` |
| Windows | `%LOCALAPPDATA%\convox` |

`CONVOX_CONFIG` replaces the settings directory on every OS.

| File | Holds |
|------|-------|
| `auth` | The CLI token for each Console host |
| `session` | A Console session ID for each host. The first command that lists or reaches a Rack in the Console saves it. An account with a security token is asked for the token first |
| `console` | The current Console host |

To remove a login, use [`convox logout`](/reference/cli/logout). Do not delete the settings directory to log out: its `racks` directory holds the Terraform state of the Racks installed from this machine, and that can be the only copy.

## See Also

- [logout](/reference/cli/logout) for removing a saved login
- [Getting Started](/getting-started/introduction) for initial CLI setup
- [Deploy Keys](/management/deploy-keys) for CI/CD authentication
