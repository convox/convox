---
title: "env"
description: "The convox env command lists, gets, sets, and unsets an app's environment variables, with masking, per-release scoping, and optional promote."
slug: env
url: /reference/cli/env
---
# env

## env

List env vars

### Usage
```bash
    convox env [--release <id>] [--reveal]
```

### Flags

| Flag | Type | Description |
|------|------|-------------|
| `--release` | string | Show environment from a specific release |
| `--reveal` | bool | Show unmasked values even on a TTY. Ignored for keys not in the mask list |

### Examples
```bash
    $ convox env
    COUNT=0
    FOO=bar
    TEST=dummy

    $ convox env --release RABCDEFGHI
    COUNT=0
    FOO=bar
```

### Masking Sensitive Values

Keys added to the per-app mask list (via `convox env mask set`) render as `****` in terminal output. Piped output always shows real values, so backup and automation flows (`convox env > backup.env`, `convox env | grep FOO`) continue to work without flags. Use `--reveal` on a TTY for one-off inspection when the real value is needed.

```bash
    $ convox env mask set API_TOKEN -a my-app
    Setting masked env keys API_TOKEN... OK

    $ convox env -a my-app
    API_TOKEN=****
    FOO=bar

    $ convox env --reveal -a my-app
    API_TOKEN=sk-live-abcdef123456
    FOO=bar

    $ convox env -a my-app > backup.env    # the CLI does not mask piped output
```

This masking affects display only. The stored value in the Release and in the App's Processes is unchanged. Setting or unsetting the mask list creates no Release and promotes nothing.

#### Roles That Cannot Read Secrets

The mask list is also the list of keys that an [Application Secrets](/management/rbac#application-secrets) policy hides from a role. The policy is set on a role in the Console and applies to the CLI too: for a role that cannot see an App's secrets, the Console replaces the value of each key on the list with `****` before the answer reaches the CLI. For that role:

| Command | Prints |
|---------|--------|
| `convox env`, on a terminal or piped | `****` for each key on the mask list |
| `convox env --reveal`, `convox releases info --reveal` | `****` for each key on the mask list |
| `convox env get <key>` for a key on the mask list | `****` |
| `convox env > backup.env` | A file that holds `****` in place of those values |

On a Rack that keeps no mask list (a V2 Rack, or a V3 Rack older than 3.19.7), this role gets `****` for every key. A role that can write the App always reads the real values.

## env edit

Edit env interactively

### Usage
```bash
    convox env edit [--release <id>] [--promote]
```

### Flags

| Flag | Short | Type | Description |
|------|-------|------|-------------|
| `--promote` | `-p` | bool | Promote the release after editing |
| `--release` | | string | Start from this Release's environment and Build instead of the App's newest Release. The command creates a new Release |

### Examples
```bash
    $ convox env edit
    Setting ... OK
    Release: RABCDEFGHI
```

## env get

Get an env var

### Usage
```bash
    convox env get <var> [--release <id>]
```

### Flags

| Flag | Type | Description |
|------|------|-------------|
| `--release` | string | Get variable from a specific release |

### Examples
```bash
    $ convox env get FOO
    bar
```

## env set

Set env var(s)

### Usage
```bash
    convox env set <key=value> [key=value]... [--release <id>] [--promote] [--replace]
```

### Flags

| Flag | Short | Type | Description |
|------|-------|------|-------------|
| `--id` | | bool | Output only the release ID |
| `--promote` | `-p` | bool | Promote the release after setting |
| `--release` | | string | Start from this Release's environment and Build instead of the App's newest Release. The command creates a new Release |
| `--replace` | | bool | Replace all environment variables instead of merging |

### Examples
```bash
    $ convox env set FOO=bar
    Setting FOO... OK
    Release: RABCDEFGHI

    $ convox env set FOO=bar --promote
    Setting FOO... OK
    Release: RABCDEFGHI
    Promoting RABCDEFGHI... OK
```

## env unset

Unset env var(s)

### Usage
```bash
    convox env unset <key> [key]... [--release <id>] [--promote]
```

### Flags

| Flag | Short | Type | Description |
|------|-------|------|-------------|
| `--id` | | bool | Output only the release ID |
| `--promote` | `-p` | bool | Promote the release after unsetting |
| `--release` | | string | Start from this Release's environment and Build instead of the App's newest Release. The command creates a new Release |

### Examples
```bash
    $ convox env unset FOO
    Unsetting FOO... OK
    Release: RABCDEFGHI
```

Unsetting without `--promote` leaves the running Release holding variables that the next Build will not inherit, and the CLI reports this on the next `convox build`, `convox deploy`, or `convox test`. See [Environment Drop Guard](/reference/cli/build#environment-drop-guard).

## env mask

List currently masked env keys for the app.

### Usage
```bash
    convox env mask
```

### Examples
```bash
    $ convox env mask -a my-app
    API_TOKEN
    DB_URL
```

Prints one key per line, sorted. Prints nothing when the mask list is empty, when the App has no list, and on a Rack that keeps no mask list.

From CLI version `3.26.3`, when the list cannot be read for any other reason, such as a request that timed out, the command prints the error and exits 1:

```text
ERROR: could not read the masked env keys: <error>
```

## env mask set

Mark one or more environment variable keys as masked. Masked keys render as `****` in `convox env` and `convox releases info` output on a TTY.

### Usage
```bash
    convox env mask set <key> [key]...
```

### Examples
```bash
    $ convox env mask set API_TOKEN DB_URL -a my-app
    Setting masked env keys API_TOKEN, DB_URL... OK
```

### Validation

| Rule | Behavior on violation |
|------|-----------------------|
| Arguments containing `=` | Rejected with ``use `convox env set KEY=VALUE` to set env values. `convox env mask set` takes key names only`` |
| Keys with whitespace | Rejected with `invalid env key name: "<key>" (must not contain whitespace or '=')` |
| Keys with ASCII control characters | Rejected with `invalid env key name: "<key>" (must not contain control characters)` |
| More than 500 keys in one list | Rejected with `too many masked keys (max 500, got <n>)` |

`convox env mask set` does not validate that the keys exist as env vars on the app. Masking is applied by key name whenever an env list is rendered, so keys can be set-masked before or after they are added to the environment.

### When the List Cannot Be Read

`convox env mask set` and `convox env mask unset` read the stored list, change it and write it back. From CLI version `3.26.3`, when the stored list cannot be read, both commands stop with `ERROR: could not read the masked env keys: <error>`, exit 1 and write nothing. An App without a list, or a Rack that keeps no mask list, still counts as an empty list. CLI versions before `3.26.3` treat a list that cannot be read as empty and write the new list over the stored one.

`convox env` and `convox releases info` still print when the list cannot be read. They then print every value unmasked.

### Rack Version Requirements

The mask list is stored on the Rack for each App. On a Rack that keeps no mask list (a V2 Rack, or a V3 Rack older than 3.19.7), `convox env mask set` and `convox env mask unset` print `Warning: this rack version may not support env masking` and exit successfully. On those Racks, `convox env` output is unchanged.

## env mask unset

Remove one or more keys from the mask list. Keys not currently in the list are silently ignored. See [When the List Cannot Be Read](#when-the-list-cannot-be-read) for the case where the stored list cannot be read.

### Usage
```bash
    convox env mask unset <key> [key]...
```

### Examples
```bash
    $ convox env mask unset DB_URL -a my-app
    Unsetting masked env keys DB_URL... OK
```

## See Also

- [Environment Variables](/configuration/environment) for environment configuration
- [releases info](/reference/cli/releases#releases-info) for the `--reveal` flag on release records
- [Application Secrets](/management/rbac#application-secrets) for hiding the values of masked keys from a role