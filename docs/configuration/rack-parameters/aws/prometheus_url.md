---
title: "prometheus_url"
description: "The prometheus_url AWS rack parameter sets the external Prometheus URL for KEDA autoscale triggers and the Console GPU columns, defaulting to empty."
slug: prometheus_url
url: /configuration/rack-parameters/aws/prometheus_url
---

# prometheus_url

## Description
External Prometheus URL for KEDA autoscale triggers and observability. Setting this value adds GPU telemetry to the process-list response the rack API returns, which the Convox Console renders as the GPU columns in the service detail pod list. When empty (default), those columns show a dash.

The Rack queries this URL directly; it is not auto-resolved. On a Rack managed through the Console, the Console sets it to the in-cluster service URL when it installs its Prometheus chart and the parameter is empty. To use your own Prometheus, point it at an external aggregator (Grafana Cloud, AWS AMP, federation hub).

The parameter value is treated as a credential. It is stored as a Kubernetes Secret on the rack, never in plaintext, and never logged. Convox telemetry emits only a hash of the value, never the URL itself.

## Default Value
The default is `""` (empty string). When empty, the rack skips the GPU query: there is no error, and the GPU columns show a dash instead of a value.

## Use Cases
- **Convox-Console-managed users**: turning on **Enable Metrics Agent** or **Enable GPU Telemetry Scraper** in **Rack Settings** installs a Prometheus chart on the Rack. The Console then sets this parameter to the chart's in-cluster service URL when the parameter is empty, and clears it when the chart is removed. It does not overwrite a value you set. If the GPU columns still show a dash, set the URL yourself: `http://convox-kube-prometheus-sta-prometheus.convox-monitoring.svc.cluster.local:9090` with the Metrics Agent, `http://prometheus-gpu-metrics-server.kube-system.svc.cluster.local:80` with only the GPU Telemetry Scraper.
- **Grafana Cloud federation**: Point the rack at your Grafana Cloud Prometheus URL (with HTTP Basic auth credentials embedded in the URL) so GPU metrics surface in Convox dashboards while your central observability stack also retains them.
- **AWS Managed Prometheus (AMP)**: Direct rack queries to your AMP workspace for centralized retention and longer query windows than the in-cluster Prometheus offers.
- **Self-hosted federation hub**: When you run a multi-cluster Prometheus federation, point the rack at the federated query endpoint for cross-rack metric aggregation.
- **External DCGM stack**: If you maintain DCGM exporters outside Convox (e.g., on shared GPU nodes outside the rack's control), point the rack at the Prometheus that scrapes them so Convox surfaces remain consistent.

## Setting Parameters
To set a custom Prometheus endpoint:
```bash
$ convox rack params set prometheus_url=https://prometheus.example.com -r rackName
Updating parameters... OK
```

If your Prometheus uses HTTP Basic auth in URL form:
```bash
$ convox rack params set prometheus_url='https://user:token@prom.example.com' -r rackName
Updating parameters... OK
```

To clear the parameter (e.g. switching observability stacks):
```bash
$ convox rack params set prometheus_url='' -r rackName
Updating parameters... OK
```
Note: clearing `prometheus_url` removes KEDA autoscale based on Prometheus metrics and blanks the GPU columns until the parameter is re-set. The rack does not auto-resolve a URL; empty means empty.

## Security: address validation

To prevent the rack from being pointed at a sensitive internal endpoint, the following address types are rejected:

- Private CIDRs (`10/8`, `172.16/12`, `192.168/16`)
- Loopback (`127/8`)
- Link-local (`169.254/16`)
- CGNAT (`100.64/10`)
- Unspecified (`0.0.0.0`)
- The IPv6 loopback, link-local and unique local (`fc00::/7`) ranges
- The name `localhost`, and DNS hostnames that resolve into any of the ranges above

Valid endpoints include public hostnames (Grafana Cloud, AWS AMP, your aggregator) and in-cluster service hostnames matching `*.svc.cluster.local`. The in-cluster pattern is explicitly allowed so the in-cluster Prometheus URLs in the "Use Cases" section work.

If your value is rejected, set the in-cluster service URL or a public hostname instead. The same check runs when the rack starts up, so a value that was applied another way (for example, by editing rack config directly) is rejected at startup and GPU metrics stay disabled until it is corrected.

From Rack version `3.26.3`, the Rack API applies the same rules each time it connects to the endpoint for a GPU query, and to a redirect the endpoint answers with:

| Situation | Result |
|-----------|--------|
| The endpoint's hostname later resolves to a rejected address | The query fails |
| An endpoint outside the cluster redirects to a `*.svc.cluster.local` name or to a rejected address | The query fails |
| An in-cluster `*.svc.cluster.local` URL, including the ones the Console sets | Queried as before |
| The endpoint redirects with 307 or 308 to another public URL | Followed as before |

A query that fails this way leaves the GPU columns showing a dash. `convox rack logs` has a `failed to fetch gpu metrics:` line that contains `address not allowed: <host> (<address>)`.

## Additional Information
- This parameter is AWS-only at this time.
- The value is treated as sensitive: stored as a Kubernetes Secret (not a ConfigMap), never logged in plaintext, and hashed before emission to telemetry.
- The Rack allows 5 seconds for the whole GPU lookup, which runs one query for each metric series below, so a misconfigured or unreachable endpoint cannot stall the process list indefinitely. On a timeout, the response is returned without GPU fields populated and the Console shows a dash rather than an error.
- The Rack queries the standard Prometheus `/api/v1/query` endpoint for ten DCGM metric series: `DCGM_FI_DEV_GPU_UTIL`, `DCGM_FI_DEV_FB_USED`, `DCGM_FI_DEV_FB_FREE`, `DCGM_FI_DEV_FB_RESERVED`, `DCGM_FI_PROF_PIPE_TENSOR_ACTIVE`, `DCGM_FI_PROF_SM_ACTIVE`, `DCGM_FI_PROF_DRAM_ACTIVE`, `DCGM_FI_PROF_PIPE_FP16_ACTIVE`, `DCGM_FI_PROF_PIPE_FP32_ACTIVE`, and `DCGM_FI_DEV_POWER_USAGE`. Total framebuffer is derived as the sum of the three `FB_*` fields. If your external Prometheus does not have these metric series, GPU fields stay empty.
- Whether the DCGM exporter runs inside the rack is controlled by `gpu_observability_enable`; this parameter only configures the query endpoint. Convox Console deploys the Prometheus chart that scrapes DCGM independently of this parameter, and sets `prometheus_url` to that chart's in-cluster service URL when the parameter is empty.

## Related Parameters
- [gpu_observability_enable](/configuration/rack-parameters/aws/gpu_observability_enable): Installs the DCGM exporter that emits the metrics this parameter queries. The two work together but each can be set independently.
- [gpu_observability_chart_version](/configuration/rack-parameters/aws/gpu_observability_chart_version): Pin the DCGM exporter chart version when needed.

## Version Requirements
This parameter requires at least Convox rack version `3.24.6`.
