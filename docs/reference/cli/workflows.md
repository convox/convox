---
title: "workflows"
description: "The convox workflows command lists an organization's deployment and review workflows and triggers a workflow run for a given branch or commit."
slug: workflows
url: /reference/cli/workflows
---
# workflows

## workflows

List of workflows for the organization.

### Usage
```bash
    convox workflows
```
### Examples
```bash
    $ convox workflows
    ID                                    KIND        NAME
    55dd9440-eb98-4d9b-816f-9923ee77feff  deployment  deployweb-app
    c828b45a-070b-46ed-9c43-ddaa905ecd68  review      review-web-app
```

## workflows run `<id>`

Trigger workflow run for the specified branch or commit. Specified branch or commit must reside on the workflow repository.

`--app` and one of `--branch` or `--commit` are required. Without `--app` the command fails with `ERROR: app is required`, and without a branch or commit with `ERROR: branch or commit is required`.

### Usage
```bash
    convox workflows run <id> --app <app>
```

### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--app` | `-a` | App name (required) |
| `--branch` | | Git branch to run the workflow for |
| `--commit` | | Git commit to run the workflow for |
| `--title` | | Title for the workflow run |

### Examples
```bash
    $ convox workflows run 55dd9440-eb98-4d9b-816f-9923ee77feff --app myapp --branch feat-branch --title "title"
    Successfully trigger the workflow, job id: 65a4160a-27cd-47c6-ba74-aaaaaaaa
```

## See Also

- [CI/CD Workflows](/deployment/workflows) for workflow configuration
