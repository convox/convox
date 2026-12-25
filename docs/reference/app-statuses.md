---
title: "App Statuses"
description: "App statuses report each App's lifecycle state (running, updating, rollback, deleting) and the actions allowed in each state."
slug: app-statuses
url: /reference/app-statuses
---
# App Statuses

Every App in Convox has a status that reflects its current lifecycle state. The status is shown in the **Status** column of a Rack's Apps table in the Console, and by the CLI with `convox apps` or `convox apps info`.

## Status Reference

| Status | Description | Available Actions |
|--------|-------------|-------------------|
| `running` | No rollout is in progress. This is the status of an App whose last promote finished, of an App whose failed deploy has been rolled back, and of an App that has no Release yet. | Deploy, scale, restart, promote Releases, update environment, delete. Full Console and CLI access. |
| `updating` | A Release is being promoted: a deploy, a promoted environment change, a rollback you started, or an App parameter change. On AWS Racks at version 3.26.1 or later, when a Release adds [`accessControl.awsPodIdentity`](/reference/primitives/app/service#accesscontrolawspodidentity) to a Service, the App stays in this status for about 90 seconds before any Process changes. | View logs and events. Wait for the update to complete, or stop it with `convox apps cancel`. The Console polls at a faster interval (5s) during this state. |
| `rollback` | The App is returning to its previous Release after a promote that failed or was cancelled. Convox starts this rollback on its own when a promote fails, for example on failing health checks. | View logs and events to diagnose the failure. Wait for the rollback to complete. The Console polls at a faster interval (5s) during this state. |
| `deleting` | The App is being deleted. Kubernetes resources and associated infrastructure are being torn down. On AWS Racks at version 3.26.1 or later, an App with RDS or ElastiCache [Resources](/reference/primitives/app/resource) stays in this status until those Resources and the security and subnet groups Convox created for them are deleted. | Wait for deletion to complete. No other actions are available. |
| `unknown` | The Rack could not map the App's rollout state to one of the statuses above. | Run `convox apps info` again after a moment. |

A V3 Rack never reports `creating` or `failed`. The Console shows `creating` for a newly created App until the Rack lists it. A deploy that fails is rolled back, and the App returns to `running` on its previous Release.

## Status Transitions

```text
running ──► updating ──► running
   │            │
   │            └──► rollback ──► running
   │
   └──► deleting
```

- **running → updating**: A Release is promoted.
- **updating → running**: The promote completes and all Services reach their target state.
- **updating → rollback**: The promote fails or is cancelled. Convox reverts to the previous Release.
- **rollback → running**: The rollback ends and the App runs its previous Release.
- **running → deleting**: `convox apps delete` or Console delete action is invoked.

`convox deploy` and `convox releases promote` exit with an error when the App ends on a Release other than the one promoted, so check the exit status or compare `Release` in `convox apps info` with the Release you promoted.

## Console Behavior by Status

The Console adjusts its behavior based on App status:

- **Polling frequency**: the Apps table refreshes every 5 seconds while any App is `creating`, `updating`, `rollback` or `deleting`, and every 30 seconds otherwise. An App's own pages refresh every 5 seconds during `updating` and `rollback`.
- **Promote and Rollback buttons** on an App's Releases page are disabled while the App is `updating`.
- **Cancel Deployment** appears in the App's row of the Apps table while the App is `updating`.

## CLI Commands

Check the current App status:

```bash
$ convox apps info -a myapp
Name        myapp
Status      running
Generation  3
Locked      false
Release     RABCDEFGHI
Router      0a1b2c3d4e5f.convox.cloud
```

List all Apps with their statuses:

```bash
$ convox apps
APP     STATUS    RELEASE
myapp   running   RABCDEFGHI
worker  updating  RBCDEFGHIJ
```

## See Also

- [Rack Statuses](/reference/rack-statuses) for the Rack lifecycle
- [Release](/reference/primitives/app/release) for understanding the deploy and promote cycle
- [Scaling](/configuration/scaling) for Service scaling configuration
