---
title: "karpenter_consolidate_after"
description: "The karpenter_consolidate_after AWS rack parameter sets the delay before Karpenter consolidation triggers on workload nodes, defaulting to 30s."
slug: karpenter_consolidate_after
url: /configuration/rack-parameters/aws/karpenter_consolidate_after
---

# karpenter_consolidate_after

## Description

The `karpenter_consolidate_after` parameter sets the delay before [Karpenter](/configuration/scaling/karpenter) consolidation triggers on workload nodes.

## Default Value

The default value is `30s`.

## Setting the Parameter

```bash
$ convox rack params set karpenter_consolidate_after=5m -r rackName
Updating parameters... OK
```

## Additional Information

- **Validation:** Must be a duration like `30s`, `5m`, or `1h` (regex: `^\d+[smh]$`).
- A longer delay reduces churn from brief load dips. A shorter delay reclaims unused capacity faster.
- From Rack version `3.25.13`, Karpenter does not move Pods onto a node that is still inside this delay, and it considers nodes for consolidation in a different order. A long delay on a busy Rack consolidates less than it did on earlier versions. At the `30s` default the difference is negligible.
- Build nodes have a separate consolidation delay via [`karpenter_build_consolidate_after`](/configuration/rack-parameters/aws/karpenter_build_consolidate_after).

## See Also

- [Karpenter](/configuration/scaling/karpenter) for the full Karpenter configuration reference
- [karpenter_consolidation_enabled](/configuration/rack-parameters/aws/karpenter_consolidation_enabled)
- [karpenter_build_consolidate_after](/configuration/rack-parameters/aws/karpenter_build_consolidate_after)
