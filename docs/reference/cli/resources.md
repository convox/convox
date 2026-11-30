---
title: "resources"
description: "The convox resources command lists an app's resources and manages per-resource operations such as console, proxy, url, info, and data import or export."
slug: resources
url: /reference/cli/resources
---
# resources

## resources

List resources

### Usage
```bash
    convox resources
```
### Examples
```bash
    $ convox resources
    NAME      TYPE      URL
    database  postgres  postgres://app:123456-7890-abcd-ef01-234567890abc@test-nodejs-resourcedatabase-abcd.efgh.us-east-1.rds.amazonaws.com:5432/app
```
## resources console

Start a console for a resource

### Usage
```bash
    convox resources console <resource>
```
### Examples
```bash
    $ convox resources console database
```
## resources export

Export data from a resource

### Usage
```bash
    convox resources export <resource>
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Export to file |

### Examples
```bash
    $ convox resources export database
```

With CLI 3.26.1 or later, when the database dump fails the command prints the dump tool's error, exits 1, and removes the `--file` output. Earlier CLIs print `OK`, exit 0 and write the error text into the output, so update the CLI with `sudo convox update` before scripting backups.

`--file` empties an existing file before the export starts, so a failed export does not leave the previous contents in place. Write each backup to a new file name when the previous one must survive a failure.

The Rack runs `pg_dump` 16, so a `postgres` or `postgis` Resource on a Postgres version above 16 cannot be exported.

## resources import

Import data to a resource

### Usage
```bash
    convox resources import <resource>
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Import from file |

### Examples
```bash
    $ convox resources import database --file dump.tgz
```

## resources info

Get information about a resource

### Usage
```bash
    convox resources info <resource>
```
### Examples
```bash
    $ convox resources info database
    Name  database
    Type  postgres
    URL   postgres://app:123456-7890-abcd-ef01-234567890abc@test-nodejs-resourcedatabase-abcd.efgh.us-east-1.rds.amazonaws.com:5432/app
```
## resources proxy

Proxy a local port to a resource

### Usage
```bash
    convox resources proxy <resource>
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--port` | `-p` | Local port to listen on |
| `--tls` | `-t` | Wrap connection in TLS |

### Examples
```bash
    $ convox resources proxy database
    proxying localhost:5432 to test-nodejs-resourcedatabase-abcd.efgh.us-east-1.rds.amazonaws.com:5432

    $ convox resources proxy database --port 65432
    proxying localhost:65432 to test-nodejs-resourcedatabase-abcd.efgh.us-east-1.rds.amazonaws.com:5432
```
## resources url

Get url for a resource

### Usage
```bash
    convox resources url <resource>
```
### Examples
```bash
    $ convox resources url database
    postgres://app:123456-7890-abcd-ef01-234567890abc@test-nodejs-resourcedatabase-abcd.efgh.us-east-1.rds.amazonaws.com:5432/app
```

## See Also

- [Resource](/reference/primitives/app/resource) for resource types and configuration
- [proxy](/reference/cli/proxy) for proxying connections to internal services