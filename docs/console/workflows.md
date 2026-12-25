---
title: "Workflows"
description: "Reference for Console Workflows: the Workflows list, every setting of Deployment and Review Workflows, pull request filters, and the Jobs page."
slug: workflows
url: /console/workflows
---
# Workflows

Workflows automate building, testing, and deploying your applications when code changes are pushed to your repository. The Console supports two types: **Deployment Workflows** and **Review Workflows**. This page lists every setting of both, and describes the Workflows list and the Jobs page. For the steps to create and run a Workflow, see [CI/CD Workflows](/deployment/workflows).

Workflows require a [source integration](/console/integrations) (GitHub or GitLab) to connect your repositories.

Navigate to **CI/CD > Workflows** in the Console sidebar.

## The Workflows List

The page has a **Deployment** tab and a **Review** tab. Each lists the Workflows of that type.

![The Workflows list on the Deployment tab, with tags, search, and the run and delete buttons](/images/documentation/console/workflows/workflows-list.png)

| Control | What it does |
|---------|--------------|
| Plus button | Opens **Create Deployment** or **Create Review**, for the tab that is open |
| A row | Opens **Edit Deployment** or **Edit Review**, with **Save** and **Delete Workflow** |
| Search field | Filters by name, repository, branch, and tag |
| **Filter by tag** | Shows the Workflows that carry any of the selected tags. It combines with the search |
| **Clear filters** | Removes the search and the tag filter. Shown while one is active |
| Gear button (**Customize columns**) | Chooses the columns shown in the list. **Reset to default** restores them |
| A column header | Sorts by that column. A second click reverses the order |
| Play button (**Run workflow**) | Deployment Workflows only. Starts a run on the latest commit of the Workflow's branch and opens the job. There is no confirmation |
| Trash button (**Delete workflow**) | After a confirmation, deletes the Workflow and its repository webhook |

The list can show these columns:

| Column | Name on the Review tab | Shown by default | Sortable |
|--------|------------------------|------------------|----------|
| Name | Name | Always | Yes |
| Tags | Tags | Yes | No |
| Repository | Repository | No | Yes |
| Branch | Branch filter | No | Yes |
| Targets | Rack | No | No |
| Last updated | Last updated | Yes | Yes |
| Created | Created | No | Yes |

The sort order and the visible columns are saved in the browser, for each organization and each tab. The search and the tag filter are not saved.

A Workflow marked **Error: please recreate** received a repository webhook without a signature. Delete the Workflow and create it again.

The number of Workflows an organization can have, and the number of jobs it can run at once, depend on its plan. See [Plans and Limits](/management/plans-and-limits).

### Tags

Both forms have a **Tags (optional)** field. Tags group and filter Workflows in the list. They do not change how a Workflow runs.

| Rule | Value |
|------|-------|
| Adding a tag | Type it and press Enter or a comma, or click one of the suggestions: `prod`, `stage`, `review`, `dev`, and the tags other Workflows use |
| Tags for each Workflow | Up to 10 |
| Length | Up to 32 characters |
| Characters | Lowercase letters, numbers, `.`, `_` and `-`, starting with a letter or a number. Uppercase letters are saved as lowercase |

## Deployment Workflows

Deployment Workflows build and deploy your application when code is pushed to a specified branch. A Workflow watches one branch, matched by its exact name. A merge into the branch is a push to it. Pushing a tag or deleting the branch does not start a run.

### Configuration

Each Deployment Workflow specifies:

![The Deployment dialog with a repository, name, branch, manifest, tags and one application](/images/documentation/console/workflows/deployment-dialog.png)

| Field | Default | Description |
|-------|---------|-------------|
| **Repository** | | The source repository (from your connected integration). Required. It cannot be changed after the Workflow is created |
| **Workflow Name** | `deploy <owner/repo>`, filled in when you select a repository | A label for this Workflow. Required |
| **Branch** | `master` | The branch to watch for pushes (e.g. `main`, `production`). Required |
| **Manifest** | `convox.yml` | The `convox.yml` file path. Required |
| **Tags (optional)** | | See [Tags](#tags) |
| **Build Args** | | Custom `--build-arg` flags passed to Docker at build time. See [Build Args](#build-args) |

### Application Tasks

Each Deployment Workflow contains one or more applications. Click **Add Application** to add one. Each application has:

| Field | Default | Description |
|-------|---------|-------------|
| **App** | | The App to deploy to. The list holds existing Apps on your Racks, as `rack/app`, and on your Cloud Machines |
| **Promote** | **Automatic** | **Automatic** promotes the Release after the Build. **Manual** creates the Release and leaves it for you to promote. The Before Promote and After Promote commands do not run, and the job goes on to the next application |
| **Run tests** | On | Before the Build that is deployed, the job creates a separate test Build and runs [`convox test`](/reference/cli/test) on it. A failed test ends the job before the deploy Build. Services without a `test` command are skipped |
| **Before Promote - Service** and **Before Promote - Command** | | A command to run on a Service of the new Release before promotion (e.g. `bin/migrate`). It runs only when both fields are set and **Promote** is **Automatic** |
| **After Promote - Service** and **After Promote - Command** | | A command to run on a Service after promotion, under the same two conditions |
| **Rollback if fails** | Off | When the After Promote command fails, rolls the App back to its previous Release |

A single Deployment Workflow can deploy to multiple Apps from one repository push. Each App gets its own promotion strategy and pre/post-deploy hooks. The applications run one after another in the order listed, and a failure ends the job before the applications that follow. The first application is built. On Racks, each later application receives a copy of that Build. On Cloud Machines, each application is built.

### Build Args

Expand the **Build Args** section to pass custom arguments to your Dockerfile, one `KEY=value` on each line. Each argument must be declared with `ARG KEY` in your Dockerfile.

```text
ARG1=value1
ARG2=value2
```

Enable **Make Convox Managed Build Args Available** to also pass `BUILD_APP`, `BUILD_AUTH`, `BUILD_DEVELOPMENT`, `BUILD_GENERATION`, `BUILD_ID`, `BUILD_MANIFEST`, `BUILD_RACK` and `BUILD_GIT_SHA`. Each still needs its own `ARG` line. `BUILD_AUTH` holds registry credentials: read [Convox-Managed Build Arguments](/reference/primitives/app/build#convox-managed-build-arguments) and its security warning before you use it.

## Review Workflows

Review Workflows trigger on pull requests, building your application and optionally deploying a temporary preview environment for each PR. A run starts when a pull request is opened or reopened and on each new commit pushed to it. The review App is named `<repository>-<pull request number>` and is deleted when the pull request is closed, merged or not.

On a public GitHub repository, a pull request event starts a run only when the person who caused it has write or admin access to the repository.

### Configuration

![The Review dialog with the branch pattern and type, the pull request filters, the Rack/Machine and the options](/images/documentation/console/workflows/review-dialog.png)

| Field | Default | Description |
|-------|---------|-------------|
| **Repository** | | The source repository. Required. It cannot be changed after the Workflow is created. A Review Workflow has no name field and is named after its repository |
| **Manifest** | `convox.yml` | The `convox.yml` file path. Required |
| **Tags (optional)** | | See [Tags](#tags) |
| **Branch Pattern** | Empty | A regex to filter which PRs trigger this Workflow. Empty matches every branch. The pattern matches anywhere in the branch name unless you anchor it with `^` and `$` |
| **Branch Type** | **Source Branch** | Match the pattern against the PR's **Source Branch** (feature branch) or **Target Branch** (base branch) |
| **Rack/Machine** | | The Rack or Cloud Machine where preview Apps are created. A run fails when none is selected |

### Pull Request Filters

| Field | Works with | Description |
|-------|------------|-------------|
| **Exclude branches matching** | GitHub and GitLab | A regex matched against the branch selected in **Branch Type**. A pull request that matches is skipped. Example: `^dependabot/` |
| **Skip draft pull requests** | GitHub | Skips pull requests that are drafts. Off by default |
| **Skip pull requests with labels** | GitHub | Label names separated by commas, such as `wip, do-not-deploy`. A pull request with any of them is skipped. Letter case is ignored |
| **Exclude titles matching** | GitHub | A regex matched against the pull request title. A pull request that matches is skipped. Start the pattern with `(?i)` to ignore case. Example: `(?i)^\[wip\]` |

The three GitHub fields are shown once a GitHub repository is selected. Patterns are Go regular expressions, which have no lookahead.

| Situation | Result |
|-----------|--------|
| A pull request is skipped by a filter | No job is created |
| A draft is marked ready, a label is removed, or a title is edited, and the pull request no longer matches a filter | A Build starts |
| On a Workflow with a draft, label or title filter, a queued job starts and its pull request now matches one of them, or is closed | The job ends as `skipped`, with the reason |
| A pull request excluded by **Branch Pattern** or **Exclude branches matching** is closed | Its review App is not deleted. After changing a branch filter, delete the review Apps of the open pull requests it now excludes with `convox apps delete` |

### Options

| Option | Default | Description |
|--------|---------|-------------|
| **Deploy demo** | On | Deploys the review App for each PR. With it off, the App is still created and built for each PR, but the Release is not promoted and the Promote Commands do not run |
| **Run tests** | On | Runs [`convox test`](/reference/cli/test) on the review Build. On GitHub, the state of the job is reported on the pull request as a commit status named `convox` |
| **Wildcard Domain** | Off | Generates a unique subdomain for each review App on V2 Racks with wildcard DNS configured. It has no effect on a V3 Rack |

### Promote Commands

Run commands before or after the Release is promoted. They run only when **Deploy demo** is on and both the Service and the Command field of a pair are set.

| Fields | Description |
|--------|-------------|
| **Before Promote - Service** and **Before Promote - Command** | Service and command to run before promotion (e.g. database migrations) |
| **After Promote - Service** and **After Promote - Command** | Service and command to run after promotion (e.g. cache clearing) |

### Build Args

Same as Deployment Workflows. Pass custom `--build-arg` flags and optionally enable Convox-managed build variables. See [Build Args](#build-args).

### Build Parameters

Override the default Build resource allocation for review Apps. Leave the fields empty to use the Rack defaults.

| Field | Description |
|-------|-------------|
| **Inherit build parameters from an existing app** and **Source App** | At each run, copies the [`BuildCpu`](/configuration/app-parameters/aws/BuildCpu), [`BuildMem`](/configuration/app-parameters/aws/BuildMem) and [`BuildLabels`](/configuration/app-parameters/aws/BuildLabels) App parameters of the source App to the review App |
| **Build CPU (millicores)** | Sets `BuildCpu` on the review App (e.g. `4096`). Shown while the inherit checkbox is off |
| **Build Memory (MB)** | Sets `BuildMem` on the review App (e.g. `8192`) |
| **Build Node Labels** | Sets `BuildLabels` on the review App (e.g. `convox.io/build-node=large`) |

### Environment

Set environment variables for review Apps in **Environment Variables**, one `KEY=value` on each line. The job applies them with `convox env set` before the Build, on top of the review App's existing environment, so removing a line here does not remove that variable from a review App that already exists.

```text
DATABASE_URL=postgres://review-db:5432/myapp
RAILS_ENV=staging
```

**Environment Override** is on by default and applies the variables again on every new commit pushed to the PR. With it off, they are applied when the review App is created and when the PR is opened or reopened.

## Workflow Execution

When a Workflow triggers, it creates a **Job** visible under **CI/CD > Jobs**. The Job tracks each step: fetching the source, build, test, promote, and any pre/post-deploy commands. A Deployment Workflow runs one job at a time, and a Review Workflow runs one job at a time for each pull request. Review Builds and the test Build of a Deployment Workflow are development Builds, as with `convox build --development`: when the Dockerfile has a stage named `development`, that stage is the build target. Jobs that finish, fail or are cancelled send a `workflow:complete` event to configured [notification integrations](/console/notifications). A skipped job sends nothing.

### The Jobs Page

The Jobs page lists jobs newest first, 15 to a page, with the columns **Workflow**, **Created** and **Elapsed**. The icon beside the elapsed time shows the status: `pending`, `starting`, `running`, `complete`, `failed`, `cancelled`, or `skipped` with its reason.

Click a job to open its details: the status, the scheduled and start times, the duration, a link to the commit or pull request, one expandable step with its log for each part of the run, and the Service URLs of a review App.

| Button | Shown | What it does |
|--------|-------|--------------|
| **Rerun** | Once the job has stopped | Starts a new job and switches the dialog to it. A job that came from a push or a pull request runs the same commit again with the Workflow's current settings, and the draft, label and title filters are not applied. A job that was started by hand builds the latest commit of the branch |
| **Cancel** | While the job is pending or running | Cancels the job |

Both buttons need write access to Jobs.

## See Also

- [CI/CD Workflows](/deployment/workflows) for creating and running Workflows
- [Integrations](/console/integrations)
- [Notifications](/console/notifications)
- [Service](/reference/primitives/app/service)
- [Plans and Limits](/management/plans-and-limits)
