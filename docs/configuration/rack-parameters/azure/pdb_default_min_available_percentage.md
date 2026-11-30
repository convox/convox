---
title: "pdb_default_min_available_percentage"
description: "The pdb_default_min_available_percentage Azure rack parameter sets the default minimum available percentage for Pod Disruption Budgets, defaulting to 50."
slug: pdb_default_min_available_percentage
url: /configuration/rack-parameters/azure/pdb_default_min_available_percentage
---

# pdb_default_min_available_percentage

## Description
The `pdb_default_min_available_percentage` parameter sets the default minimum available percentage for Pod Disruption Budgets (PDBs) created by Convox. This controls how many pods must remain available during voluntary disruptions such as node drains and cluster upgrades.

## Default Value
The default value for `pdb_default_min_available_percentage` is `50`.

## Use Cases
- **Cluster Upgrades**: Ensure a minimum percentage of pods remain running during rolling node upgrades.
- **Availability Tuning**: Increase the percentage for critical services that need higher availability during maintenance.
- **Flexibility**: Decrease the percentage to allow faster node drains when availability is less critical.

## Setting Parameters
To set the `pdb_default_min_available_percentage` parameter, use the following command:
```bash
$ convox rack params set pdb_default_min_available_percentage=75 -r rackName
Updating parameters... OK
```

## Additional Information
The value is a percentage (0-100) that determines the `minAvailable` field in Pod Disruption Budgets. A value of `50` means at least 50% of pods must be available during voluntary disruptions. This is passed as the `PDB_DEFAULT_MIN_AVAILABLE_PERCENTAGE` environment variable to the Convox API.

The value applies to Services that run two or more replicas. A Service with one replica gets a PDB that allows its pod to be evicted (`maxUnavailable: 1`), whatever this parameter is. On a Rack with [`high_availability=false`](/configuration/rack-parameters/azure/high_availability), from Rack version `3.26.1` the router and the Rack API always keep one pod available, whatever this parameter is, `0` included.

## Node Drains
When a node is drained, for example by a cluster upgrade or `convox instances terminate`, each Service's PDB decides what happens to its pods on that node:

| Service | During a node drain |
|:--------|:--------------------|
| one replica | the pod is evicted and starts again on another node. The Service is unavailable until the new pod runs |
| two or more replicas, PDB allows the eviction | from Rack version `3.26.1`, only the pod on the drained node is replaced. Before, every replica of the Service could be restarted |
| two or more replicas, PDB refuses the eviction (for example, every replica runs on the drained node) | the Rack restarts the Service with a rolling update, so its pods start again on other nodes |

## See Also
- [high_availability](/configuration/rack-parameters/azure/high_availability)
- [Instance](/reference/primitives/rack/instance#termination-behavior) for how `convox instances terminate` drains a node
