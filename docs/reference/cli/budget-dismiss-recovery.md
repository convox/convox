---
title: "budget dismiss-recovery"
description: "The convox budget dismiss-recovery command clears the RECOVERED banner shown after a detected auto-shutdown recovery, like the Console Dismiss button."
slug: budget-dismiss-recovery
url: /reference/cli/budget-dismiss-recovery
---
# budget dismiss-recovery

Dismiss the RECOVERED banner that `convox budget show` and the Console display after the accumulator detects an auto-shutdown recovery, which happens when every service the shutdown stopped has been scaled back up by hand. Equivalent to clicking "Dismiss" in the Console banner. Without a dismiss, the banner clears at the next one or two accumulator ticks (10 to 20 minutes).

### Usage
```bash
    convox budget dismiss-recovery <app>
```

### Examples

Dismiss the active recovery banner on myapp:

```bash
    $ convox budget dismiss-recovery myapp
    Banner dismissed for myapp.
```

Idempotent. A second call is a no-op:

```bash
    $ convox budget dismiss-recovery myapp
    Banner already dismissed for myapp.
```

No banner present, including after a `convox budget reset`, which restores the services without showing a banner:

```bash
    $ convox budget dismiss-recovery myapp
    No recovery banner active for myapp.
```

### Behavior

- The dismiss is **per-app**, not per-user. Once dismissed by any user the banner hides for everyone viewing that app.
- The dismiss applies only to the current recovery cycle; a later auto-shutdown and recovery shows a fresh banner. If a banner is stuck from an earlier cycle, see the [troubleshooting recipe](/management/budget-caps#troubleshooting).
- The dismiss is recorded in the app's audit trail with the user who dismissed it.

## See Also

- [budget](/reference/cli/budget): full budget command group
- [Recovery banner persistence](/management/budget-caps#troubleshooting): recovery for racks already in stuck state
