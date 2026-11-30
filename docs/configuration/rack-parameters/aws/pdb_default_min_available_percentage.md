---
title: "pdb_default_min_available_percentage"
description: "The pdb_default_min_available_percentage AWS rack parameter sets the default minimum available replicas for Pod Disruption Budgets rack-wide, defaulting to 50."
slug: pdb_default_min_available_percentage
url: /configuration/rack-parameters/aws/pdb_default_min_available_percentage
---

# pdb_default_min_available_percentage

## Description
The `pdb_default_min_available_percentage` parameter sets the default minimum percentage of available replicas that must be maintained for Pod Disruption Budgets (PDBs) across all namespaces within a Rack. This parameter helps manage pod disruptions during voluntary events such as node drains, updates, or autoscaling.

By configuring this parameter, you can control the balance between maintaining service availability and allowing efficient cluster operations like scaling down nodes when they're underutilized.

## Default Value
The default value for `pdb_default_min_available_percentage` is `50`.

## Use Cases
- **Optimized Node Scaling**: Configure lower percentages in environments with large scaling variance to allow unused nodes to be scaled down more quickly.
- **Cost Optimization**: Enable more aggressive node consolidation during low-traffic periods while maintaining an acceptable level of service availability.
- **High Availability**: Set higher percentages for production environments where service disruption must be minimized.
- **Cluster Updates**: Balance between maintaining service availability and enabling efficient cluster maintenance operations.

## Setting Parameters
To set the default minimum available percentage for Pod Disruption Budgets, use the following command:
```bash
$ convox rack params set pdb_default_min_available_percentage=40 -r rackName
Updating parameters... OK
```

## Choosing a Value
Lower values favor cost and scaling speed; higher values favor availability. Pick based on which matters more for the Rack.

| Value | Effect |
|-------|--------|
| Lower (e.g., 25%) | Allow more aggressive scaling and faster node removal, which can reduce costs but potentially impact availability. |
| Higher (e.g., 75%) | Provide greater assurance of service availability during scaling events but may limit the ability to scale down quickly. |

## Additional Information
- Pod Disruption Budgets (PDBs) protect applications from voluntary disruptions that might reduce availability below specified thresholds.
- This parameter sets the default for every Service on the Rack that runs two or more replicas. A Service with one replica gets a PDB that allows its pod to be evicted (`maxUnavailable: 1`), whatever this parameter is.
- The value represents the percentage of pods that must remain available during voluntary disruptions, relative to the desired number of replicas.
- For example, with a value of 50% and a service with 10 replicas, at least 5 replicas must remain available during any voluntary disruption.
- On a Rack with [`high_availability=false`](/configuration/rack-parameters/aws/high_availability), from Rack version `3.26.1` the router, internal router, Rack API and resolver always keep one pod available, whatever this parameter is, `0` included.
- This parameter is particularly beneficial in environments with:
  - Large differences between peak and off-peak traffic
  - Cost-sensitive operations
  - Frequent scaling events
  - Automated node management
- The parameter affects only voluntary disruptions (like draining a node for updates) and does not provide protection against involuntary disruptions (like node failures).

## Node Drains
When a node is drained, for example by a node group roll or `convox instances terminate`, each Service's PDB decides what happens to its pods on that node:

| Service | During a node drain |
|:--------|:--------------------|
| one replica | the pod is evicted and starts again on another node. The Service is unavailable until the new pod runs |
| two or more replicas, PDB allows the eviction | from Rack version `3.26.1`, only the pod on the drained node is replaced. Before, every replica of the Service could be restarted |
| two or more replicas, PDB refuses the eviction (for example, every replica runs on the drained node) | the Rack restarts the Service with a rolling update, so its pods start again on other nodes |

The cluster autoscaler does not cordon a node before it removes it. It removes a node only when every pod on the node can be evicted under its PDB, and otherwise leaves the node in place.

## See Also
- [high_availability](/configuration/rack-parameters/aws/high_availability)
- [Instance](/reference/primitives/rack/instance#termination-behavior) for how `convox instances terminate` drains a node
