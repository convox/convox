---
title: "Secrets and Domain Allow-Lists"
description: "Let sandboxes call APIs with your keys without holding them, and limit the domains a sandbox can reach, through the Convox Console egress proxy."
slug: secrets-and-domain-allow-lists
url: /sandboxes/secrets
---

# Secrets and Domain Allow-Lists

A sandbox runs code you did not write. A secret lets that code call an API with your key while the sandbox holds only a placeholder. A domain allow-list limits the sandbox to the domains you name.

Both go through the egress proxy in the Convox Console, and both need the sandbox agent, which runs in the [built-in images](/sandboxes/images) and in images built with the SDK's `Image` class. A create that names secrets or a domain allow-list on any other image is refused with `requires_sandbox_agent`.

You create and manage secrets with the Python SDK or the Sandbox API. The JavaScript SDK attaches existing secrets and a domain allow-list when it creates a sandbox.

## How It Works

1. Each secret a sandbox uses is set in its environment under the secret's name, holding a placeholder such as `convox-secret-example-api-key-3f9a1c0d2e4b`. The value never enters the sandbox.
2. The sandbox's clients send traffic through a local proxy at `127.0.0.1:3128` (`HTTPS_PROXY`, `HTTP_PROXY` and their lowercase forms are set). Requests to a secret's hosts leave through the Console over the sandbox agent's connection. With a domain allow-list, every request does. Other hosts are reached directly.
3. For a secret's host, the Console terminates TLS with a certificate from your organization's own CA, which the sandbox trusts through `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO`, `PIP_CERT` and `NODE_EXTRA_CA_CERTS`. It replaces the placeholder with the value in the request headers, then connects to the real host over TLS and verifies its certificate.
4. Traffic to an allow-listed domain that carries no secret is tunnelled, not decrypted.

The Console checks every request against the sandbox's stored secrets and allow-list. Changing the proxy settings inside the sandbox cannot widen either one.

Secret values are sealed at rest, never returned by the API, and never written to logs. Audit records for secrets carry the name and hosts only.

## Secrets

### Creating and Using a Secret

```python
import os

from convox_sandbox import Convox, CreateSandboxFromSnapshotParams

cx = Convox()
cx.secrets.create("EXAMPLE_API_KEY", os.environ["EXAMPLE_API_KEY"], hosts=["api.example.com"])

with cx.create(CreateSandboxFromSnapshotParams(secrets=["EXAMPLE_API_KEY"])) as sandbox:
    print(sandbox.process.exec("echo $EXAMPLE_API_KEY").result)
    print(sandbox.process.exec('curl -s https://api.example.com/v1/me -H "Authorization: Bearer $EXAMPLE_API_KEY"').result)
```

The first command prints the placeholder. The second reaches `api.example.com` with the real value in its `Authorization` header.

From JavaScript, name secrets that already exist:

```javascript
import { Convox } from "@convox-dev/sandbox";

const sandbox = await new Convox().create({ secrets: ["EXAMPLE_API_KEY"] });
```

### Secret Rules

| Field | Rule |
|-------|------|
| Name | 1 to 64 characters of `A-Z`, `0-9` and `_`, starting with a letter or `_`. Names starting with `CONVOX_` are reserved. The name is also the variable the sandbox sees, so a sandbox cannot set an environment variable with the same name |
| Value | Required, at most 16 KiB |
| Hosts | 1 to 10 domain names: `api.example.com`, or `*.example.com` for its subdomains (`*.example.com` does not match `example.com` itself). IP addresses, single-label names, `localhost`, names under `.localhost`, `.internal` and `.local`, and public suffixes such as `co.uk` are refused |

The Console sends the value only:

- to the secret's hosts,
- over HTTPS on port 443,
- inside request header values, where the placeholder appears as written. The URL and the body are passed through unchanged, and a header that encodes the placeholder (HTTP Basic authentication, for example) goes out with the encoded placeholder.

Over plain HTTP, or to any other host, the placeholder goes out unchanged.

> **Important:** List only hosts you trust with the value. A host that echoes request headers back, such as a debugging endpoint, returns the value to the sandbox.

A client that ignores the CA variables above and keeps its own trust store rejects the Console's certificate for a secret's host. Hosts with no secret keep their own certificates.

### Rotating and Removing a Secret

```python
cx.secrets.update("EXAMPLE_API_KEY", value=os.environ["NEW_EXAMPLE_API_KEY"])
cx.secrets.update("EXAMPLE_API_KEY", hosts=["api.example.com", "*.example.net"])
cx.secrets.delete("EXAMPLE_API_KEY")
```

Running sandboxes use a new value or host list within about 30 seconds, without a restart. A secret cannot be renamed.

When a host is removed from a secret's hosts, or the secret is deleted, a running sandbox still sends requests for that host to the Console:

| Sandbox | Request to the removed host |
|---------|-----------------------------|
| No domain allow-list | Refused by the Console with `403` and `<host> is not in this sandbox's domain allow-list`. After the sandbox's next start, the sandbox reaches the host directly and the placeholder goes out unchanged |
| Host on the sandbox's domain allow-list | Sent without the value: the placeholder goes out unchanged |

## Domain Allow-Lists

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams

cx = Convox()
sandbox = cx.create(CreateSandboxFromSnapshotParams(domain_allow_list=["pypi.org", "files.pythonhosted.org"]))
```

```javascript
import { Convox } from "@convox-dev/sandbox";

const sandbox = await new Convox().create({ domainAllowList: ["pypi.org", "files.pythonhosted.org"] });
```

A sandbox with a domain allow-list has no network of its own. The Rack gives its pod an egress limit of `none`, which blocks DNS too, and its only way out is the Console. The Console allows the listed domains and refuses every other host with `403`.

- An allow-list holds 1 to 50 entries, with the same rules as a secret's hosts. `*.example.com` matches subdomains only.
- Listed domains are reachable over HTTPS on port 443 and over plain HTTP on port 80. A domain that resolves to a private, loopback or link-local address is refused even when listed.
- Clients must honour `HTTPS_PROXY`. pip, npm, curl, git, and Python's requests and httpx do. A tool that opens raw sockets or resolves names itself gets no network.
- Secrets work in an allow-listed sandbox for hosts that are also on the allow-list. A secret's host missing from the allow-list is refused.
- `domain_allow_list` cannot be combined with `network_allow_list` or `network_block_all`. Neither can secrets, so use a domain allow-list to limit egress for a sandbox that uses secrets.
- The allow-list is fixed when the sandbox is created.

> **Warning:** A domain allow-list needs a Rack with [`network_policy_enable`](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) set to `true`. A Rack with the parameter off, or a Rack that is not on AWS, runs sandboxes with no network isolation: they can reach other pods, the Rack API and the VPC. On such a Rack, a create with a domain allow-list is refused with `rack_rejected` (`the target refused the sandbox: network egress limits need network_policy_enable on the rack`), and the sandbox is left in the `error` state. Secrets do not limit egress: a sandbox that uses only secrets connects anywhere its Rack allows. Turning `network_policy_enable` off while allow-listed sandboxes run removes their network policies at once, and the allow-list then stops only clients that use the proxy. See [Isolation](/sandboxes/isolation).

### Package Registries

The SDKs carry host lists for common package managers: `convox_sandbox.network` in Python and `network` in `@convox-dev/sandbox`.

| Constant | Hosts | For |
|----------|-------|-----|
| `PYPI` | `pypi.org`, `files.pythonhosted.org` | pip, uv, poetry |
| `NPM` | `registry.npmjs.org` | npm, pnpm |
| `YARN` | `registry.yarnpkg.com`, `repo.yarnpkg.com` | yarn |
| `GO` | `proxy.golang.org`, `sum.golang.org` | Go modules |
| `MAVEN` | `repo.maven.apache.org`, `repo1.maven.org` | Maven, and Gradle dependencies |
| `GRADLE` | `services.gradle.org`, `downloads.gradle.org`, `plugins.gradle.org`, `plugins-artifacts.gradle.org` | Gradle distributions and plugins. Combine with `MAVEN` |
| `NUGET` | `api.nuget.org`, `globalcdn.nuget.org` | `dotnet restore` |
| `CRATES` | `crates.io`, `index.crates.io`, `static.crates.io` | cargo |
| `RUBYGEMS` | `rubygems.org`, `index.rubygems.org` | gem, bundler |
| `PACKAGIST` | `repo.packagist.org`, `packagist.org`, `codeload.github.com` | composer |
| `HEX` | `hex.pm`, `repo.hex.pm`, `builds.hex.pm` | mix |
| `PUB` | `pub.dev`, `pub.dartlang.org` | `dart pub` |
| `CRAN` | `cloud.r-project.org` | `install.packages()` |
| `DEBIAN` | `deb.debian.org`, `security.debian.org` | `apt-get` in the built-in images |
| `GITHUB` | `github.com`, `api.github.com`, `codeload.github.com`, `raw.githubusercontent.com`, `objects.githubusercontent.com` | git over HTTPS, release downloads, raw files |

`combine()` joins lists and your own hosts, drops duplicates, and raises an error when the result holds more than 50 hosts.

```python
from convox_sandbox import CreateSandboxFromSnapshotParams, network

sandbox = cx.create(
    CreateSandboxFromSnapshotParams(
        snapshot="convox-node",
        domain_allow_list=network.combine(network.NPM, network.GITHUB, ["api.example.com"]),
    )
)
```

```javascript
import { Convox, network } from "@convox-dev/sandbox";

const sandbox = await new Convox().create({
  snapshot: "convox-node",
  domainAllowList: network.combine(network.NPM, network.GITHUB, ["api.example.com"]),
});
```

Allow-listed traffic passes through the Console, so large downloads are slower than on an open network. Install heavy dependencies into an [image](/sandboxes/images) and allow-list only what the sandbox needs at run time.

## Proxy Responses

| Status | Message | Cause |
|--------|---------|-------|
| `403` | `<host> is not in this sandbox's domain allow-list` | The host is not on the allow-list, or no secret of the sandbox lists it any more |
| `403` | `only port 443 can be reached through Convox` | An HTTPS request to another port |
| `403` | `only port 80 can be reached over plain http through Convox` | A plain HTTP request to another port |
| `502` | `could not reach <host>:<port>: the host resolves to a private address` | The host resolves to a private, loopback or link-local address |
| `503` | `egress unavailable: the console is not connected yet; retry shortly` | The Console did not connect to the sandbox within 20 seconds of the request, usually right after a start |
| `503` | `too many concurrent egress connections` | The sandbox has 256 proxied connections open |

## Limits

| Limit | Value |
|-------|-------|
| Secrets per organization | 100 |
| Secret value size | 16 KiB |
| Hosts per secret | 10 |
| Secrets per sandbox | 50 |
| Domains per allow-list | 50 |
| Proxied connections open at once, per sandbox | 256 |

## Sandbox API

Send these requests to the Console with a Sandbox key, as described in [Authentication](/sandboxes/authentication).

| Method | Path | Python SDK | Effect |
|--------|------|------------|--------|
| `POST` | `/apis/v1/secrets` | `cx.secrets.create(name, value, hosts)` | Creates a secret from `name`, `value` and `hosts` |
| `GET` | `/apis/v1/secrets` | `cx.secrets.list()` | Lists secrets with their hosts, without values |
| `GET` | `/apis/v1/secrets/{name}` | `cx.secrets.get(name)` | Returns one secret's hosts and timestamps |
| `PUT` | `/apis/v1/secrets/{name}` | `cx.secrets.update(name, value=..., hosts=...)` | Changes the value, the hosts, or both |
| `DELETE` | `/apis/v1/secrets/{name}` | `cx.secrets.delete(name)` | Deletes a secret |

A sandbox create takes `secrets` (secret names) and `domain_allow_list` (domains). Errors these endpoints and fields return:

| Code | Status | Cause |
|------|--------|-------|
| `invalid_name` | `400` | The secret name breaks the name rule |
| `invalid_hosts` | `400` | A host breaks the host rule, or there are more than 10 |
| `secret_exists` | `409` | A secret with that name exists. Update it instead |
| `secret_limit` | `409` | The organization has 100 secrets |
| `invalid_secret` | `400` | A create names a secret that does not exist, or one that is also in `env_vars` |
| `invalid_network` | `400` | A create combines secrets or `domain_allow_list` with `network_allow_list` or `network_block_all`, or the allow-list breaks the host rule |
| `requires_sandbox_agent` | `400` | The sandbox's image does not run the sandbox agent |

## See Also

- [Isolation](/sandboxes/isolation)
- [Sandbox Lifecycle](/sandboxes/lifecycle)
- [Images](/sandboxes/images)
- [Authentication](/sandboxes/authentication)
- [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes)
