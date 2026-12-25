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

The console is available for the containerized types: `mariadb`, `memcached`, `mysql`, `postgis`, `postgres` and `redis`. On an `rds-*` or `elasticache-*` Resource the command returns `console not available for resources of type: <type>`. Use [`convox resources proxy`](#resources-proxy) and a local client there.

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
    $ convox resources import database --file dump.sql
    Importing resource data... OK
```

Without `--file`, the command reads the dump from standard input.

| Topic | Behavior |
| ----- | -------- |
| Supported types | `mariadb`, `mysql`, `postgis`, `postgres`, `rds-mariadb`, `rds-mysql` and `rds-postgres`. Any other type returns `import not available for resources of type: <type>` |
| File format | Plain SQL, uncompressed. The Rack passes the file to `psql` or `mysql` as it is. A `pg_dump` custom-format archive fails with `ERROR: ERROR: import failed` and loads nothing: convert it first with `pg_restore --no-owner --no-acl -f dump.sql dump.dump` |
| An SQL error inside a Postgres dump | The rest of the dump still loads and the CLI prints `OK` |
| An SQL error inside a MySQL dump | The import stops there with `ERROR: ERROR: import failed`. What ran before the error stays |

### Interrupted and Long Imports

From Rack version 3.26.3, with any CLI version, the Rack receives the whole dump before it runs the first statement.

| Situation | Result |
| --------- | ------ |
| The connection drops during the upload | Nothing is imported. Run the import again |
| Through the Console, the import takes longer than 55 seconds after the upload | The CLI prints `rack api did not respond in time and the request may still be running on the rack, check its result before running it again`. The import finishes on the Rack. Running it again, while it is still going or after it finished, loads the data twice |
| Through the Console, a dump of several GB that takes longer than 55 seconds to reach the Rack API | The same message, and nothing is imported. Import it over a direct Rack login |
| The same import over a direct Rack login | The CLI waits and prints `OK` |
| Ctrl-C after the upload | The import still finishes on the Rack. To stop it, end its session in the database |
| The node has no space for the upload | `could not save import data, nothing was imported: <cause>` |

The message is the same for a Rack and for a Convox Cloud Machine.

A direct Rack login is a `RACK_URL` from [`convox rack access`](/reference/cli/rack#rack-access-credential), which reaches the Rack API without the Console.

To find out whether an import has finished, read the Rack logs. An import writes this line when it ends, and `response=500` on it means the import failed:

```bash
    $ convox rack logs
    2026-01-15T13:44:15Z service/api/api-6b96cd84c4-jcnv7 id=8d3ec85dc324 ns=api at=ResourceImport method="PUT" path="/apps/myapp/resources/database/data" response=200 elapsed=412873.512
```

The upload is all or nothing. The SQL is not: an import that fails part of the way through is not rolled back.

On earlier Rack versions the Rack runs the dump as it arrives, so an upload that is cut off can leave part of the dump loaded.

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