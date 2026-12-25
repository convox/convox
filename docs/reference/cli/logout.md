---
title: "logout"
description: "The convox logout command removes a saved Console login from this machine. The CLI token stays valid until it is reset in the Console."
slug: logout
url: /reference/cli/logout
---
# logout

The `convox logout` command removes a saved Console login from this machine. It requires CLI version `3.26.3` or later and works with every Rack version.

## logout

Remove a saved Console login from this machine

### Usage
```bash
    convox logout [hostname]
```

The command has no flags. It logs out of the first host it finds in this order:

| Order | Host |
|-------|------|
| 1 | The `hostname` argument |
| 2 | The `CONVOX_HOST` environment variable |
| 3 | The current Console, which is the one `convox login` last logged in to |

`convox logout` has no default host. `convox login` falls back to `console.convox.com`, and `convox logout` does not.

### Examples
```bash
    $ convox logout
    Logging out of console.convox.com... OK

    $ convox logout console.example.com
    Logging out of console.example.com... OK
```

### Output

| Case | Output | Exit code |
|------|--------|-----------|
| A login was saved for the host | `Logging out of console.convox.com... OK` | 0 |
| No login was saved for the host | `Logging out of console.convox.com... not logged in` | 0 |
| No `hostname`, no `CONVOX_HOST` and no current Console | ``no current host, use `convox logout <hostname>` to log out of a saved one`` | 0 |

Type the hostname exactly as you typed it at login, including upper and lower case. A hostname that differs is reported as `not logged in`.

### What Logout Changes

| On this machine | After `convox logout` |
|-----------------|-----------------------|
| The CLI token and the Console session saved for that host | Removed |
| Logins saved for other Console hosts | Kept. The command logs out of one host at a time |
| Racks installed from the CLI, and their Terraform state | Kept |
| The Rack selected with `convox switch` | Kept. After the next login to the same Console, commands go to the same Rack |
| A kubeconfig file saved with [`convox rack kubeconfig`](/reference/cli/rack#rack-kubeconfig) | Not changed. For a Rack in the Console, that file contains the CLI token |

Logging out changes this machine only. The CLI token stays valid until you reset it, so when a machine is lost or retired, reset the token as well: in the Console, click the person icon in the top bar to open **Account Settings**, then click the refresh button in the **CLI Token** row.

`CONVOX_HOST` and `CONVOX_PASSWORD` are read before the saved login. While both are set, commands keep working after `convox logout`.

### After Logging Out

`convox racks` does not ask for a login. It lists the Racks kept on this machine and no Console Racks.

A command that needs a Console Rack fails:

| Rack chosen with | Error |
|------------------|-------|
| `convox switch` | `no such console rack: <organization>/<rack>` |
| `-r`, `CONVOX_RACK` or a local `.convox/rack` file | `could not find rack: <name>` |

Run [`convox login`](/reference/cli/login) to log in again.

## See Also

- [login](/reference/cli/login) for logging in, and for where the CLI saves a login
- [Deploy Keys](/management/deploy-keys) for CI/CD authentication without a saved login
- [Direct Kubernetes Access](/management/direct-k8s-access) for the kubeconfig file that `convox rack kubeconfig` writes
