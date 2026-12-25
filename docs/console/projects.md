---
title: "Projects"
description: "Describe an app and Cortex AI builds and deploys it to a Cloud Machine or Rack. Then edit code, keep versions, add targets and open pull requests."
slug: projects
url: /console/projects
---
# Projects

In a project you describe an app and [Cortex AI](/console/cortex-ai) writes it, builds it and deploys it to a Convox Cloud Machine or a v3 Rack. After the first build you keep working in the project: ask Cortex for a change, edit a file in the browser, deploy a version to another Machine or Rack, or open a pull request.

Open **Development > Projects** in the Console sidebar.

## What a Project Is

A project is a named workspace that belongs to the organization. It has:

| Part | Detail |
|------|--------|
| A primary target | One App on one Cloud Machine or one Rack. Creating the project creates the App, with a name generated from the project name. |
| Source | Stored by the Console as numbered versions. |
| More targets, optional | Further Apps on other Machines or Racks that you deploy versions to. See [Targets](#targets). |

## Create a Project

1. On the Projects page, click **New Project**.
2. Enter a **Name**.
3. Under **Machine or Rack**, choose **Machine** or **Rack** and select one. The Rack list holds the organization's running v3 Racks.
4. Click **Create project**.

The project starts empty and its card reads **No code yet**. Open it and describe the app in the [Builder](#builder), or bring in existing code with [Import From a Repository](#import-from-a-repository).

When the organization has no projects, no Cloud Machine and no running v3 Rack, the page shows **Start onboarding** in place of **New Project**.

### Starting From a Repository in Onboarding

The Console's onboarding for Convox Cloud offers **Import from GitHub or GitLab** as an alternative to describing an app. After you pick the repository and branch it asks how to deploy:

| Choice | Result |
|--------|--------|
| **Import into a project** | The repository is copied into a new project, a `Dockerfile` and `convox.yml` are added if they are missing, and the app is deployed. The repository is not changed. Pushes to it do not redeploy: from then on you change the app in the project. |
| **Deploy directly from Git** | No project is created. The app is built from the branch and redeployed on every push, through a [Deployment Workflow](/deployment/workflows). |

An existing project can also take in a repository: see [Import From a Repository](#import-from-a-repository).

## The Workspace

Opening a project shows the workspace:

| Area | Content |
|------|---------|
| Project menu, left | The sections **Code**, **Versions**, **Deployments** and **Databases**, and below them the primary target's status, its URL and the list of targets. |
| Section, center | The section selected in the menu. |
| **Builder**, right | The chat with Cortex. Drag its edge to resize it, or collapse it. |

## Builder

Type what you want in the Builder. For a first build, describe the app. After that, describe a feature, a fix or a styling change. Cortex writes or edits the files, including the `Dockerfile` and `convox.yml`, and deploys to the primary target.

![The Builder after a first build: the request, the reply from Cortex, the five files it wrote and the live URL of the deployed app](/images/documentation/console/projects/projects-1-first-build.png)

The selector next to the **Builder** title sets the version Cortex starts from. In the Versions table that version carries the tag **editing**.

### Options

Both switches are off by default, are remembered in your browser, and cannot be changed while Cortex is working.

| Switch | On | Off |
|--------|----|-----|
| **Auto deploy changes** | Cortex deploys each change, and creates a managed database when the app needs one, without asking. | Cortex asks before it deploys or creates a database. |
| **Show tool calls** | The transcript lists every tool Cortex runs: file writes, commands and deploys. | The transcript holds messages, files and status only. |

### Questions and Approvals

Cortex pauses and shows a card when it needs something from you. The state above the transcript reads **Waiting for approval** until you answer.

| Card | Buttons | When |
|------|---------|------|
| Questions, headed "Cortex needs a few details before it builds." | **Submit** | Cortex needs details. Answers are text fields, dropdowns, Yes/No switches or masked secret fields. Suggested answers are filled in and can be changed. |
| "Deploy the app to the cloud machine?" or "Deploy the app to the rack?" | **Deploy now**, **Not yet** | **Auto deploy changes** is off and Cortex is ready to deploy. The card names the target, the App and the Machine or Rack. |
| Any other approval, such as creating a database or running SQL | **Approve**, **Reject** | Cortex is about to do something that needs your consent. |

![The Builder waiting for approval, with a card asking whether to deploy the app to the Cloud Machine and the buttons Deploy now and Not yet](/images/documentation/console/projects/projects-4-approval.png)

**Deploy now** saves a version and deploys it. **Not yet** leaves the running app as it is: Cortex finishes the run and saves a version without deploying it.

### How a Run Ends

| State | Meaning |
|-------|---------|
| **Live** | The change is deployed. The transcript shows the URL. |
| **Saved** | A version was saved and not deployed. |
| **Error** | The run failed, or you stopped it. |

Only one run or deploy can be in progress for an App. Starting a second one while Cortex is working, or while a deploy to that App is running, is refused.

The transcript lives in the page. Reloading the page clears it, and a run that is still in progress shows its activity again.

### Stop

**Stop** cancels the run. A run that is stopped can lose the edits Cortex made since the last saved version. A version is saved when a deploy starts and when a run finishes, and answering **Not yet** on the deploy card saves a version without deploying.

Stop does not undo what already happened outside the source: a database that is being created, environment variables that were set, and a Build that already started all remain.

See [Cortex AI](/console/cortex-ai#building-with-cortex) for what Cortex can and cannot do during a run, and for how it handles your data.

## Code

The **Code** section has a file tree and an editor.

| Action | How it works |
|--------|--------------|
| Edit | Select a file and type. A dot marks unsaved changes. There is no new-file button: new files come from an upload, an import or Cortex. |
| **Diff** | Compares your unsaved edits to the file as it is in the open version. **Hide diff** returns to the editor. |
| **Save** | Saves all edited files as one new version, which becomes the latest. |
| **Deploy latest** | Deploys the latest version to the primary target. With an older version open, the button reads **Deploy rev** with that version's number and deploys that version. In a project with more than one target the button opens a list of targets. |
| **Upload files…**, **Upload folder…** | In the **•••** menu. Uploads go onto the latest version and make a new version. Uploading is off until the project has a first version and while you have unsaved edits. Files under a `.git` folder are skipped. |
| **Download project (.tar.gz)** | In the **•••** menu. Downloads the open version as a gzipped tar archive. |

![The Code section with the diff view open on convox.yml: the saved file on the left and an unsaved change to the Service count on the right](/images/documentation/console/projects/projects-2-code-diff.png)

### Saving From an Older Version

The version selector in the toolbar opens any version. **Save** always writes the open version plus your edits as the new latest version. If the open version is not the latest, the new version does not contain the changes made in later versions. Those changes stay in their own versions.

When two saves reach the Console at the same moment, the second one gets a prompt instead:

```text
A newer version (<id>) was created while you were editing <n> file(s).
```

| Button | Result |
|--------|--------|
| **Keep my edits onto latest** | Opens the latest version with your text in each file you edited, replacing the other change in those files. Review it and click **Save**. |
| **Reload latest (discard my edits)** | Opens the latest version and drops your edits. |

## Versions

Every save, upload and import makes a numbered version ("rev"). Cortex saves a version when it starts a deploy and when a run finishes.

![The Versions section listing six versions with their names, origins and version ids, the targets each was deployed to and the targets it is live on](/images/documentation/console/projects/projects-3-versions.png)

The **Origin** column says what made a version:

| Origin | Saved |
|--------|-------|
| **Cortex save** | By Cortex, when a run finished |
| **Saved for deploy** | By Cortex, right before it deployed |
| **Cortex autosave** | By Cortex, while it wrote files |
| **Cortex build** | By Cortex, in a run from before origins were recorded |
| **Editor save** | By you, with **Save** in the Code section |
| **Upload** | By you, with an upload |
| **Import** | By you, with an import from a repository |
| **Sandbox save** | By you, from a Sandbox |

**Show autosaves** controls whether every **Cortex autosave** version is listed. With it off, the list keeps the last autosave of each run. Named, deployed and open versions are always listed.

The rocket button on a row deploys that version to a target. The **•••** menu has the other actions:

| Action | Detail |
|--------|--------|
| **Open in Code** | Opens the version in the Code section. |
| **Download .tgz** | Downloads the version's files. |
| **Open pull request…** | See [Pull Requests](#pull-requests). |
| **Rename** | Gives the version a name of up to 60 characters. |
| **Make latest** | Makes this version the project's latest. |
| **Delete…** | Removes the version's files from storage. Deployments that used it keep running. Not available for the latest version, a version that is live on a target, a version being deployed, or the version open in Code with unsaved edits. |

### Import From a Repository

**Import from repository…** copies a branch or tag of a repository into the project as a new version. Choose the **Integration**, the **Repository** and the **Branch or tag**. Nothing is built or deployed: deploy the new version when you are ready.

The dialog lists the organization's GitHub and GitLab [source integrations](/console/integrations). The new version holds the repository's files only, so files that exist only in earlier versions of the project are not in it.

## Targets

A target is an App on a Cloud Machine or a Rack that the project deploys to. The **Deployments** section lists them.

![The Deployments section with three targets: the primary target on the dev Machine, then staging and production, each with its App, live version, URL and last deploy](/images/documentation/console/projects/projects-5-targets.png)

One target is **primary**. Cortex works on the primary target, and **Deploy latest** goes there. Other targets change only when you deploy to them.

### Add a Target

Click **Add target** and fill in:

| Field | Detail |
|-------|--------|
| **Name** | 1 to 40 characters, unique in the project. `primary` is reserved. |
| **Machine or Rack** | Where the App runs. **Add Machine** creates a new Cloud Machine from the dialog. |
| **App name** | The App to create. If an App with that name already exists there, the dialog offers **Use the existing app**. An App can belong to one project only. |
| **Copy environment variables** | Copies the primary target's variables, secrets included. Applies only when the target's App has no Release yet. |
| **Share the primary's databases** | Shown only when the target is on the same Machine or Rack as the primary target. See the table below. |

| Share the primary's databases | Containerized databases | Managed databases |
|-------------------------------|-------------------------|-------------------|
| Off, or not shown | The target gets its own, from `convox.yml`. | The target gets its own, billed separately. |
| On | The target points at the primary target's database, through its `<NAME>_URL` variable only. | The target gets its own, billed separately. |

Sharing databases is refused on a Rack that has [`network_policy_enable`](/configuration/rack-parameters/aws/network_policy_enable) set to `true`.

### Change or Remove a Target

The **•••** menu on a target row has:

| Action | Detail |
|--------|--------|
| **Rename…** | Changes the target's name. The App is not renamed. |
| **Make primary…** | Makes this target the primary one. The dialog asks for a name for the current primary target. Refused while a deploy or the Builder is running. |
| **Remove…** | Removes the target from the project. The App stays on its Machine or Rack and keeps running. |

## Deploys

A deploy started with a button (**Deploy latest**, a version's rocket button or a target's deploy button) appears under **Recent deploys** in the Deployments section, with its target, version, start time, elapsed time and status. Click a row to see its output. **Stop** ends a deploy that is running. The output of a failed deploy has a **Fix with Cortex** button, which sends the end of the output to the Builder so Cortex can work on the failure.

The list is kept in the browser tab and holds the 20 most recent deploys of the project. Deploys that Cortex starts during a run are shown in the Builder, not in this list.

## Databases

The **Databases** section lists the Resources of a target's App, with the **Type**, the **Tier** (**managed** or **containerized**), the **Status** and the environment variables each one provides. In a project with more than one target, pick the target at the top.

Add a database by asking Cortex for one in the Builder, or by declaring a [Resource](/reference/primitives/app/resource) in `convox.yml` and deploying.

Expand a row for the commands that connect to the database from your computer and for its credentials. **Reveal password** shows the password for one minute and needs write access to the App. Each reveal is recorded in the audit log.

The variables a database provides, such as `DATABASE_URL`, are set in the running containers and are not listed on the App's Environment page. Setting the `<NAME>_URL` variable on that page replaces a containerized database with the URL you entered and removes the container. A managed database is not affected.

## Pull Requests

**Open pull request…** on a version puts that version's files on a new branch of a GitHub repository and opens a pull request.

![The Open a pull request dialog with the integration, repository, base branch, branch name, title and description filled in](/images/documentation/console/projects/projects-6-pull-request.png)

| Rule | Detail |
|------|--------|
| GitHub only | A GitLab integration is listed and cannot be selected. |
| Files | The version's files are added and updated on the branch. Files the repository has and the version lacks stay as they are, unless **Remove files not in this version** is checked. |
| Workflow files | Files under `.github/workflows` are left as they are on the base branch. |
| Size | Up to 500 files. The title is up to 200 characters. |
| Branch | The branch must not exist yet. |

## Limits

| Limit | Value |
|-------|-------|
| Files per upload | 500 |
| Size per upload | 100 MB |
| Size per uploaded file | 25 MB |
| Uploads per user | 20 per minute |
| Source of one version | 256 MB |
| Import from a repository | 32 MB per file, 20,000 files and folders |
| Files in a pull request | 500 |
| Projects per organization | No limit on any plan |

Building with Cortex has smaller size limits. See [Cortex AI: Limits](/console/cortex-ai#limits).

## Delete a Project

**Delete project** in a project card's **•••** menu deletes the project and its primary target's App. The Apps of the project's other targets keep running, and their databases stay and keep billing. Delete those from their App pages.

## Availability and Access

| Topic | Detail |
|-------|--------|
| Plans | Projects are available on console.convox.com on every plan. |
| Self-hosted Console | The **Projects** entry is not shown. Contact Convox about enabling it. |
| Seeing Projects | Needs read access to Racks. Opening a project needs read access to its App. |
| Building and deploying | Starting, answering and stopping a Builder run, and deploying, need write access to the App. |

## See Also

- [Cortex AI](/console/cortex-ai) for what Cortex can do and how it handles your data
- [Convox Cloud](/cloud) for the Machines a project can deploy to
- [Workflows](/deployment/workflows) for deploying from a Git repository on every push
- [Integrations](/console/integrations) for connecting GitHub and GitLab
- [Console Overview](/console/overview) for the rest of the Console
