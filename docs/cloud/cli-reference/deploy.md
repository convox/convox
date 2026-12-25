---
title: "Deployment Commands"
description: "The convox cloud deploy command builds and promotes an application in a single step, with flags for app, build args, description, force, and manifest."
slug: deploy
url: /cloud/cli-reference/deploy
---

# Deployment Commands

### deploy

Build and promote in a single command.

```bash
$ convox cloud deploy [dir] -i <machine>
```

**Options:**
- `--app`: Target application (uses directory name if not specified)
- `--build-args`: Build-time arguments
- `--description`: Deployment description
- `--force`: Promote without waiting for the application to be ready. See [deploy](/reference/cli/deploy) for what else it changes
- `--id`: Print only the Release ID on stdout; progress goes to stderr
- `--manifest`: Manifest file
- `--no-cache`: Disable build cache

`--external` is not available on a Cloud machine: the command fails with `--external is not available on Cloud machines; run the command without it`.

**Example:**
```bash
$ convox cloud deploy . -i production --description "weekly release"
Packaging source... OK
Uploading source... OK
Starting build... OK
...
Promoting RABCDEFGHI...
...
OK
```

The command returns when the application is running on the new Release. If the rollout fails, it prints `ERROR: rollout failed for <app>, the previous release was restored` and exits 1.
