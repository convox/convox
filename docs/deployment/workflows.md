---
title: "CI/CD Workflows"
description: "How to create and run Workflows that build, test, and deploy on GitHub or GitLab events, for pull requests and for branch pushes."
slug: workflows
url: /deployment/workflows
---
# Workflows

Workflows build, test and deploy your applications when code is pushed or a pull request is opened. This page shows how to create and run them. For every setting, its default, and the pull request filters, see the [Workflows reference](/console/workflows).

## Workflow Types

Convox offers two types of workflows:

- **Review Workflows**: Triggered when a pull request is opened or reopened and on each new commit pushed to it, allowing you to test and review changes before merging
- **Deployment Workflows**: Triggered on each push to one branch, including a merge into it, facilitating continuous deployment to staging and production environments

Workflows connect to GitHub and GitLab through a [source integration](/console/integrations). The number of Workflows and of jobs running at once depends on your plan. See [Plans and Limits](/management/plans-and-limits).

## Review Workflows

Review workflows allow you to test new versions of your application based on pull requests. Convox creates a review application for each pull request on a connected repository and builds it on every new commit. Convox can also run tests, and with **Deploy demo** on it promotes each Build so the review application runs the pull request's code.

### Creating a Review Workflow

1. Open **CI/CD > Workflows** in the Console sidebar
2. Select the **Review** tab
3. Click the plus button. The **Create Review** dialog opens
4. Select the **Repository**
5. Select the **Rack/Machine** where review applications are created
6. Change the other settings as needed. **Deploy demo** and **Run tests** are on by default
7. Click **Save**

![The Review dialog with the branch pattern and type, the pull request filters, the Rack/Machine and the options](/images/documentation/console/workflows/review-dialog.png)

The dialog also holds a branch pattern, pull request filters, promote commands, build arguments, build parameters, and environment variables for the review applications. See [Review Workflows](/console/workflows#review-workflows) for each field.

### Review Workflow Behavior

When a review workflow is triggered:

1. Convox creates the review application, named `<repository>-<pull request number>`, if it does not exist yet
2. If build parameters are configured, they are set on the review application
3. Convox fetches the code from the pull request
4. If environment variables are configured, they are applied to the review application
5. Convox builds the application
6. If **Run tests** is on, tests are run against the Build. On GitHub, the state of the job is reported on the pull request as a commit status
7. If **Deploy demo** is on, Convox runs the Before Promote command, promotes the Release, and runs the After Promote command
8. When the PR is closed, merged or not, the review application is automatically deleted

## Deployment Workflows

Deployment workflows automate the process of deploying your application to staging and production environments. They are triggered when code is pushed to a specified branch in your repository. A merge into the branch is a push to it.

### Creating a Deployment Workflow

1. Open **CI/CD > Workflows** in the Console sidebar
2. Select the **Deployment** tab
3. Click the plus button. The **Create Deployment** dialog opens
4. Select the **Repository**, then set the **Workflow Name**, the **Branch** that triggers the workflow, and the **Manifest**
5. In the application card, select the **App** to deploy to and choose **Automatic** or **Manual** under **Promote**
6. Click **Add Application** for each further application the workflow deploys to
7. Click **Save**

![The Deployment dialog with a repository, name, branch, manifest, tags and one application](/images/documentation/console/workflows/deployment-dialog.png)

Each application also has **Run tests**, Before Promote and After Promote commands, and **Rollback if fails**. See [Deployment Workflows](/console/workflows#deployment-workflows) for each field.

### Deployment Workflow Behavior

When a deployment workflow is triggered, Convox fetches the code and then works through the applications in the order listed:

1. If **Run tests** is on, Convox creates a test Build and runs the tests on it
2. Convox builds the application. On Racks, each application after the first receives a copy of the first application's Build
3. If **Promote** is **Automatic**, Convox runs the Before Promote command, promotes the Release, and runs the After Promote command. With **Manual**, the job leaves the new Release for you to promote

A step that fails ends the job, and the applications that follow are not deployed.

### Manually Running a Workflow

You can manually trigger a deployment workflow at any time:

1. Open **CI/CD > Workflows** in the Console sidebar and select the **Deployment** tab
2. Find the desired workflow
3. Click the play button (**Run workflow**) on its row

The run starts at once on the latest commit of the workflow's branch, and the Jobs page opens on the new job.

## Workflow Jobs

Each workflow run creates a job that can be monitored and managed through the Convox Console.

### Viewing Workflow Jobs

1. Open **CI/CD > Jobs** in the Console sidebar
2. View all workflow jobs with their status and timestamps
3. Click on any job to see detailed logs and outcomes

### Job Details

The job details dialog provides:

- The status, the scheduled and start times, and the duration
- A link to the commit or pull request
- Step-by-step execution logs
- Deployment URLs for review applications
- **Rerun**, once the job has stopped, to start it again
- **Cancel**, while the job is pending or running

![The details of a job with its status, times, commit, steps and the Rerun button](/images/documentation/deployment/workflows/job-details.png)

See [The Jobs Page](/console/workflows#the-jobs-page) for what a rerun builds.

## Command Line Interface

You can also manage workflows via the Convox CLI:

### List Workflows

```bash
$ convox workflows
ID                                    KIND        NAME
55dd9440-eb98-4d9b-816f-9923ee77feff  deployment  deployweb-app
c828b45a-070b-46ed-9c43-ddaa905ecd68  review      review-web-app
```

### Trigger a Workflow Run

```bash
$ convox workflows run 55dd9440-eb98-4d9b-816f-9923ee77feff --app myapp --branch feat-branch --title "title"
Successfully trigger the workflow, job id: 65a4160a-27cd-47c6-ba74-aaaaaaaa
```

`--app` and one of `--branch` or `--commit` are required. See [workflows](/reference/cli/workflows) for the flags.

## Common Workflow Patterns

### Review Workflow for Pull Request Testing

This workflow automatically deploys a temporary version of your application for each pull request:

1. Create a review workflow for your repository
2. Assign it to your development or staging rack
3. Leave "Run tests" and "Deploy demo" on
4. Configure any necessary environment variables

When a pull request is opened, a fully functional version of your application is deployed with the changes from the PR, allowing thorough testing before merging.

### GitFlow Deployment Strategy

For teams using GitFlow:

#### Staging Deployment
1. Create a deployment workflow for your `develop` branch
2. Configure it to deploy to your staging application with automatic promotion
3. Enable test running if desired

#### Production Deployment
1. Create a deployment workflow for your `master` branch
2. Configure it to deploy to your production application
3. Choose manual promotion for additional safety

### Build-Once Deploy-Many Strategy

This strategy builds your application once and deploys it to multiple environments:

1. Create a deployment workflow for your `master` branch
2. Add your staging application with automatic promotion
3. Add your production application with manual promotion

With this approach, code pushed to master is built and promoted on staging first. The job then copies that Build to the production application and creates a Release there without promoting it. If the staging step fails, nothing reaches production. Once validated in staging, promote the Release on the production application to run the identical Build. Applications on Cloud Machines are each built from the source instead of receiving a copy.

## Best Practices

- **Use Clear Naming**: Name workflows and jobs descriptively to make them easy to identify
- **Use Environment Variables**: Use different environment configurations for review, staging, and production deployments
- **Implement Before/After Commands**: Use these hooks for database migrations and post-deployment tasks
- **Monitor Job Logs**: Regularly check job logs to identify and resolve issues quickly
- **Consider Resource Usage**: Review applications can consume significant resources; set appropriate scaling limits
- **Test Workflows**: Manually trigger workflows after creation to ensure they work as expected

## See Also

- [Workflows reference](/console/workflows) for every Workflow setting and the Jobs page
- [Headless CMS Integration](/integrations/headless-cms) for automating content-driven deployments with CI/CD workflows
- [Plans and Limits](/management/plans-and-limits) for the number of Workflows and concurrent jobs on each plan
