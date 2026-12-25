---
title: "Machine Management"
description: "The convox cloud machines command lists the machines you can reach; create, resize, and delete machines from the Convox Console."
slug: machines
url: /cloud/cli-reference/machines
---

# Machine Management

### machines

List all machines in your organization.

```bash
$ convox cloud machines
NAME                  CPU   MEMORY  AGE
mycompany/production  4000  8192    339h12m41s
mycompany/staging     1000  2048    744h3m9s
```

| Column | Content |
|--------|---------|
| `NAME` | `<organization>/<machine>`. Pass either the machine name or this full form to `-i` |
| `CPU` | The machine's CPU in millicores |
| `MEMORY` | The machine's memory in MB |
| `AGE` | Time since the machine was created |

**Options:**
- `--watch`: Rerun the command every given number of seconds

**Note**: To create, resize, or delete machines, use the Convox Console. Log in at [console.convox.com](https://console.convox.com) and open **Cloud Machines**. See [Machine Management](/cloud/machines) and [Resize a Cloud Machine](/cloud/machines/resize). After a resize, this command shows the new `CPU` and `MEMORY` values.
