---
title: "Configuration Management"
description: "The convox cloud config commands get, set, and list configuration values for an application on a Convox Cloud machine."
slug: config
url: /cloud/cli-reference/config
---

# Configuration Management

### config get

Get a configuration value.

```bash
$ convox cloud config get <name> -a <app> -i <machine>
```

### config set

Set a configuration value.

```bash
$ convox cloud config set <name> -a <app> -i <machine>
```

**Options:**
- `--file`: Configuration file
- `--restart`: Restart after setting
- `--value`: Configuration value

### configs

List configurations.

```bash
$ convox cloud configs -a <app> -i <machine>
```

**Options:**
- `--watch`: Rerun the command every given number of seconds
