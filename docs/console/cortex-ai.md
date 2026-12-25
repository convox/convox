---
title: "Cortex AI"
description: "Cortex AI is the Console's assistant: what it answers, what it reads and changes with a deploy key, how it builds apps, and how it handles your data."
slug: cortex-ai
url: /console/cortex-ai
---
# Cortex AI

Cortex AI is the assistant built into the Convox Console. Cortex answers questions about Convox, reads and changes your Racks and Apps when you connect a deploy key, and builds and deploys apps in [Projects](/console/projects). In the Console it is labelled **Convox Cortex**.

## Where Cortex Appears

| Place | What Cortex does there |
|-------|------------------------|
| **Development > Convox Cortex** in the sidebar | Answers questions about Convox. With a deploy key connected, it also works on your Racks and Apps. |
| The wand button in the top bar | Opens the same chat in a drawer on any page. The drawer answers questions only, even when a deploy key is connected on the Convox Cortex page. |
| The **Builder** panel in a project | Writes, edits and deploys the project's app. |
| Onboarding for Convox Cloud | Builds the first app from a description or an imported repository. |
| **Fix with Cortex** on a failed deploy in a project | Sends the end of the deploy's output to the Builder. |

![The Convox Cortex page, with the chat list and mode selector on the left and the conversation on the right](/images/documentation/console/cortex-ai/cortex-page.png)

## Asking Cortex About Convox

Open **Convox Cortex** and type a question in the **Message Cortex…** field. Cortex looks up passages of the Convox documentation and answers from them. When any of the passages it finds does not fit the question, it also searches the web and uses the results. With a deploy key connected on this page, it does not search the web.

### Modes

| Mode | Answers about |
|------|---------------|
| **v3** (default) | Convox V3 Racks |
| **v2** | Convox V2 Racks |
| **Cloud** | Convox Cloud |

Switching mode starts a new chat, and the chat list shows only the chats of the selected mode.

### Chats

Chats are kept per user and organization. **New Chat** starts one, **Your chats** lists earlier ones, and **Delete Chat** in a chat's menu removes that chat from your list.

Cortex reads the earlier messages of a chat along with each new question. Without a deploy key, it reads only the first 20 messages of a long chat, so start a new chat for a new subject.

Without a deploy key, Cortex has no access to your organization's Racks, Apps or files, and it cannot change anything.

## Working on Racks and Apps

With a deploy key connected, Cortex on the Convox Cortex page can read your Racks and Apps and make changes to them. Every change waits for your approval.

### Connect a Deploy Key

1. Create a [deploy key](/management/deploy-keys) under **CI/CD > Deploy Keys**, or use one you have.
2. On the Convox Cortex page, click **Connect a deploy key**.
3. Paste the key and click **Connect**.
4. Pick a Rack under **Select a rack**.

The page then shows **Key connected**, the last four characters of the key and its role. **Forget key** disconnects it.

| Topic | Detail |
|-------|--------|
| What the key allows | The key's role is what Cortex can do. Your own role in the organization does not widen or narrow it. |
| Key without a custom role | Cortex can read App info, logs, Builds and Rack parameters. With your approval it can run Workflows, create Builds, promote Releases, run one-off commands and stop Processes. It cannot list Apps or instances, read Releases, environment variables or Services, roll back, or change environment variables or Rack parameters. |
| Key with a custom role | Cortex can use everything in the tables below that the role allows. Custom roles need a Pro plan or higher. |
| How long the key is held | For your login session and this organization, for up to 12 hours after its last use. It is not stored in your browser. |
| Rejected keys | An expired key, a key from another organization, a Sandbox key and a key that is not valid are refused with a message that says which. |
| Key revoked later | The key is checked again on every question and every approval. A key that is no longer valid stops the question or the change. |

Cortex works on one Rack at a time: the one picked under **Select a rack**. The picker lists the organization's Racks. Cloud Machines are not in it. With no Rack picked, Cortex can list your Racks and Machines and cannot open one.

### What Cortex Can Read

Reads do not ask for approval.

| Subject | Any key | Also needs a key with a custom role |
|---------|---------|--------------------------------------|
| Organization | The Racks, Cloud Machines and Workflows the key can see | |
| Rack | Name, provider, region, version, status and domain. Rack parameters. | Instances, capacity, available versions, certificates, Rack logs, system Processes, registries, Rack-level Resources |
| App | Status, Release, router and App parameters. App logs. The status, command and resource use of one Process. | The list of Apps. Services, the list of Processes, balancers and Resources. Service logs and Process logs. Metrics, cost and budget. Deploy diagnostics. |
| Builds | The list of Builds, one Build and its logs | |
| Releases | | The list of Releases, one Release, the difference between two Releases, the `convox.yml` of a Release |
| Environment | | Variable names, each marked `set` or `empty`. Never the values. |

A log read returns at most 300 lines and does not follow the log.

### What Cortex Can Change

Before each change Cortex shows an approval card with the tool name (written with spaces, such as `run workflow`), the target, a risk tag, a table of each setting **Now** and **After**, the effects, how to undo it and the deploy key it will use. Values of settings with secret-looking names are masked on the card. Click **Approve** to run the change or **Cancel** to drop it. Three changes also ask you to type a name before **Approve** is enabled.

| Change | Tool | Risk tag | Type to confirm | Key |
|--------|------|----------|-----------------|-----|
| Run a Workflow | `run_workflow` | high | | Any |
| Build from source already uploaded | `create_build` | medium | | Any |
| Promote a Release | `promote_release` | high | | Any |
| Run a one-off command | `run_job` | medium | | Any |
| Stop a Process | `stop_process` | medium | | Any |
| Create an App | `create_app` | low | | Custom role |
| Delete an App | `delete_app` | destructive | The App name | Custom role |
| Cancel a Build | `cancel_build` | low | | Custom role |
| Cancel an App update | `cancel_app` | low | | Custom role |
| Roll back to a Release | `rollback_release` | high | | Custom role |
| Set environment variables | `set_env` | high | | Custom role |
| Remove environment variables | `unset_env` | high | | Custom role |
| Restart a Service | `restart_service` | medium | | Custom role |
| Restart every Service of an App | `restart_app` | medium | | Custom role |
| Scale a Service | `scale_service` | medium | | Custom role |
| Lock or unlock an App | `set_app_lock` | low | | Custom role |
| Set App parameters | `set_app_params` | medium | | Custom role |
| Renew a certificate | `renew_certificate` | low | | Custom role |
| Set a budget | `set_budget` | medium, or high with `auto-shutdown` | | Custom role |
| Clear a budget recovery notice | `budget_dismiss_recovery` | low | | Custom role |
| Set Rack parameters | `rack_params_set` | destructive | The Rack name | Custom role |
| Update the Rack version | `rack_update_version` | destructive | The Rack name | Custom role |
| Refresh the Console's record of a V2 Rack | `rack_sync` | low | | Custom role |

An approved change is written to the organization's audit log as `Approved <tool> in Cortex`, with the user who approved it. The Console and the Rack still refuse anything the key's role does not allow.

Cortex does not change the Rack parameters `private`, `cidr`, `high_availability`, `vpc_id`, `internet_gateway_id`, `private_subnets_ids` or `public_subnets_ids`, and it does not update a Rack across more than one minor version at a time.

On a V2 Rack, Cortex reads, runs Workflows and refreshes the Console's record of the Rack. For other changes it gives you the CLI command to run.

### What Cortex Cannot Do

Cortex has no tool to open a shell, run `convox exec`, use `kubectl`, open a proxy or a database console, create deploy keys, install or uninstall a Rack, or terminate an instance.

### While a Question Is Running

| Situation | Result |
|-----------|--------|
| Cortex is still working on a question | The send button is disabled. A question sent from another tab gets `I am still working on your last question. Ask again once it has finished.` |
| You send another question while an approval card is open | The run stops and the card is discarded without making the change. |
| You leave the page, start a new chat, or switch mode or chat | The run stops, and an open approval card is discarded without making the change. |

## Building With Cortex

In a project's **Builder**, and in onboarding, Cortex writes an app and deploys it to a Cloud Machine or a Rack. [Projects](/console/projects) describes the workflow: the options, the approval cards, versions and **Stop**.

| Cortex can | Detail |
|------------|--------|
| Read, write, edit and search the project's files | Including the `Dockerfile` and `convox.yml` |
| Keep a plan | Shown as a checklist above the transcript |
| Ask you questions | In a card, with text, dropdown, Yes/No and masked secret answers |
| Set environment variables on the App | It asks first when the change restarts the App or overwrites a variable it saved earlier in the run |
| Create a managed database | It asks first unless **Auto deploy changes** is on |
| List databases and read a database's schema | It does not read rows |
| Run SQL | It asks before every script, also with **Auto deploy changes** on |
| Deploy | It saves a version, builds, promotes the Release and checks health. After a failed deploy it reads the log, fixes the files and deploys again, up to 4 attempts per run. |

Cortex cannot run shell commands. It checks the app with the Build that a deploy starts. Opening a pull request is an action on a version in the Console, not something Cortex does.

Cortex refuses SQL that reads or writes files on the database server, runs a program, changes server configuration, drops the database or creates a superuser. It runs SQL at most 6 times per run.

A build started from a description in onboarding runs without questions and approvals, and does not run SQL that drops or truncates data.

## How Cortex Handles Your Data

Cortex uses a model provider to generate its answers and its code and, for questions asked without a deploy key, a web search provider.

### What Is Sent to the Model Provider

| Case | Sent |
|------|------|
| A Builder run | Your request and any attached context. The contents of the project files Cortex opens or writes. The names of environment variables, and the values of non-secret variables Cortex sets itself. After a failed deploy, an excerpt of the build log. When a Release is unhealthy, an excerpt of recent Service logs. A database's schema, without row data. The error text of a failed SQL script. |
| A deploy started with a button in a project, when it fails | The end of the build log, the end of the App's logs, and the start of up to five source files named in those logs, so that Cortex can explain the failure. |
| A question without a deploy key, on the page or in the drawer | The question and the earlier messages of the chat. When any of the documentation passages Cortex finds does not fit the question, a search query built from the question goes to the web search provider. |
| A question with a deploy key | The question and the earlier messages of the chat, plus what Cortex reads from the Rack to answer. See the next table. |

What Cortex reads from a Rack with a deploy key:

| Data | How it is sent |
|------|----------------|
| Log lines read from an App, Service, Process, Build or Rack log | Redacted line by line |
| The `convox.yml` of a Release, read from the Release | Redacted |
| Environment variables | Names only, each marked `set` or `empty` |
| Resources and registries | Password, token and secret fields removed, passwords inside URLs masked |
| Rack parameters | With their values. The Console removes stored credentials such as [`docker_hub_password`](/configuration/rack-parameters/aws/docker_hub_password) and [`webhook_signing_key`](/configuration/rack-parameters/aws/webhook_signing_key) first. |
| Everything else: Apps, Builds (with the `convox.yml` each was built from), deploy diagnostics (with the container logs they include), Processes and their commands, Services, instances and their addresses, metrics, costs, Workflows | As returned by the Rack |

### What Is Never Sent

| Data | What happens instead |
|------|----------------------|
| An answer typed into a secret field of a Builder question | The model sees a placeholder. The value is written to the App's environment. |
| Credentials Cortex generates for the app | Written to the App's environment |
| Your deploy key | The model is told the key's last four characters and its role name |
| Values of environment variables read with a deploy key | The model gets the names only, each marked `set` or `empty` |

Cortex does not read rows from your databases. A database error message can quote a value from a row, and error messages are sent after redaction.

### What Redaction Covers

Redaction replaces JSON Web Tokens, AWS access key IDs, GitHub tokens, Stripe-style keys, webhook signing secrets, hex strings of 64 characters or more, PEM private keys, and values assigned to names such as `password`, `secret`, `token` or `api_key`.

| Where | What is redacted |
|-------|------------------|
| A Builder run | The build and Service log excerpts, and SQL errors |
| A question with a deploy key | Log lines, and the `convox.yml` of a Release |
| The Builder and the Convox Cortex chat with a deploy key | What they stream back to the Console |

Cortex sends project files and chat messages as they are. Keep secrets out of source files and out of chat messages: use environment variables or a secret answer field.

### What Is Kept

| Data | Kept |
|------|------|
| Chats on the Convox Cortex page and in the drawer: your questions and the final answers | Per user and organization. **Delete Chat** removes a chat from your list. |
| What Cortex read from a Rack during a chat with a deploy key | Not kept with the chat |
| Project source | As versions in the Console. Versions Cortex saves leave out dependency and build folders such as `node_modules`, `dist`, `build`, `vendor` and `bin`, version control folders, `*.log` files and `.env.local`. A `.env` file is saved. |
| The Builder transcript | Reloading the page clears it. The Cortex service keeps the record of a run (your request, its activity and its questions) for 3 days. |
| The record of a question asked with a deploy key, and of a deploy started with a button, with its log excerpts | Kept by the Cortex service for 3 days |

### Whose Access Cortex Uses

| Where | Access |
|-------|--------|
| Builder | Your own. Cortex acts as the signed-in user, and starting, answering or stopping a run needs write access to the project's App. |
| Convox Cortex page with a deploy key | The deploy key's role |

## Limits

Cortex has no usage quota on any plan.

| Limit | Value |
|-------|-------|
| Deploy attempts per Builder run | 4 |
| SQL executions per Builder run | 6 |
| Largest file in a project Cortex builds | 10 MiB |
| Total size of a project Cortex builds | 100 MiB |
| Files in a project Cortex builds | 10,000 |
| Questions at a time on the Convox Cortex page with a deploy key | 1 per user and organization |
| Lines returned by one log read | 300 |

Dependency and build folders do not count toward the three project limits.

The project limits are smaller than what [Projects](/console/projects#limits) accepts as an upload, so a project can be too large for Cortex. Nothing warns you when a run starts. When Cortex saves, the run ends in **Error** with one of these lines in the Builder, and the edits of that run are not saved:

```text
Project too large to save: <path> is <n> MiB, over the 10 MiB per-file limit. Remove it or add it to a build step instead of committing it.
Project too large to save: the project exceeds the 100 MiB total limit (reached at <path>). Remove generated or vendored files.
Project too large to save: the project exceeds 10000 files (reached at <path>). Remove generated or vendored directories.
```

Earlier versions of the project are not affected.

## Availability

| Topic | Detail |
|-------|--------|
| Plans | Cortex is available on console.convox.com on every plan. |
| Asking questions | Open to every member of the organization. |
| Deploy keys | Free has no deploy keys. Keys with a custom role need Pro or higher. See [Plans and Limits](/management/plans-and-limits). |
| Builder | Needs read access to Racks to open Projects and write access to the project's App to run. |
| Self-hosted Console | The Convox Cortex and Projects entries are not shown. Contact Convox about enabling them. |

## See Also

- [Projects](/console/projects) for building and deploying an app with Cortex
- [Deploy Keys](/management/deploy-keys) for creating a key and giving it a role
- [RBAC](/management/rbac) for custom roles
- [Console Overview](/console/overview) for the rest of the Console
