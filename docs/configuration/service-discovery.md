---
title: "Service Discovery"
description: "Find a Service's load balancer hostname with convox services and connect to it to distribute traffic across all Processes of that Service."
slug: service-discovery
url: /configuration/service-discovery
---
# Service Discovery

## Load Balancer

The load balancer hostname for a particular [Service](/reference/primitives/app/service) can
be found using `convox services`.

Connecting to this hostname will distribute traffic across all processes of a given
[Service](/reference/primitives/app/service).

For an app named `myapp` with a `convox.yml` like this:
```yaml
services:
  auth:
    port: 5000
  web:
    port: 3000
```
You would see a `convox services` output similar to this:
```bash
$ convox services
SERVICE  DOMAIN                                PORTS
auth     auth.myapp.0a1b2c3d4e5f.convox.cloud  443:5000
web      web.myapp.0a1b2c3d4e5f.convox.cloud   443:3000
```
The `web` [Service](/reference/primitives/app/service) could reach the `auth`
[Service](/reference/primitives/app/service) using `https://auth.myapp.0a1b2c3d4e5f.convox.cloud:443`

> Both of these [Services](/reference/primitives/app/service) are available to the public internet.

### Internal Services

You can make a [Service](/reference/primitives/app/service) accessible only inside the Rack
by setting its `internal` attribute to `true`.

For an app named `myapp` with a `convox.yml` like this:
```yaml
services:
  auth:
    internal: true
    port: 5000
  web:
    port: 3000
```
You would see a `convox services` output similar to this:
```bash
$ convox services
SERVICE  DOMAIN                                PORTS
auth     auth.myapp.convox.local               5000
web      web.myapp.0a1b2c3d4e5f.convox.cloud   443:3000
```
The `web` [Service](/reference/primitives/app/service) could reach the `auth` [Service](/reference/primitives/app/service) using the following URL:

- `http://auth.myapp.convox.local:5000`

> The internal port of the `auth` [Service](/reference/primitives/app/service) is not receiving
> automatic SSL termination. If you want this connection to be encrypted you would need to handle SSL
> inside the [Service](/reference/primitives/app/service).

### Kubernetes Service Names

Every [Service](/reference/primitives/app/service) with a port can also be reached from inside the Rack at `<service>.<rack>-<app>.svc.cluster.local:<port>`. A call to this name goes straight to the Service's Processes on the Service's own port, without the router and without SSL termination. For the `myapp` App on a Rack named `convox`, as in the examples above:

- `http://auth.convox-myapp.svc.cluster.local:5000`
- `http://web.convox-myapp.svc.cluster.local:3000`

Use this form on a Rack with [`disable_convox_resolver=true`](/configuration/rack-parameters/aws/disable_convox_resolver), where `.local` names do not resolve, and on an AWS Rack with [`proxy_protocol=true`](/configuration/rack-parameters/aws/proxy_protocol) before Rack version 3.26.2, where a call from inside the Rack to a Service's router hostname fails. From Rack version 3.26.2, that call works on a `proxy_protocol=true` Rack but leaves the cluster and comes back in through the load balancer; this form keeps it inside the cluster. With [`network_policy_enable=true`](/configuration/rack-parameters/aws/network_policy_enable), a call to this name from another App is blocked.
