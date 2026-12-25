---
title: "Cloud CLI Reference"
description: "The convox cloud command namespace manages machines and deploys apps to Convox Cloud, with every command following the convox cloud subcommand pattern."
slug: cli-reference
url: /cloud/cli-reference
---

# Cloud CLI Reference

The `convox cloud` command namespace provides all the tools needed to manage machines and deploy applications to Convox Cloud. All cloud commands follow the pattern `convox cloud <command>`.

## Global Options

All `convox cloud` commands support these global options:

| Option | Alias | Description |
|--------|-------|-------------|
| `--app <name>` | `-a` | Specify the application. Without it, the CLI uses the name in `.convox/app`, then the name of the current directory |
| `--machine <name>` | `-i` | Specify the machine, by its name or as `<organization>/<machine>`. Without it, the CLI reads the `CONVOX_MACHINE` environment variable. With neither, the command fails with `machine not specified` |

`convox cloud machines` is the one command that needs no machine. `--rack`, `CONVOX_RACK` and `convox switch` have no effect on `convox cloud` commands.

## Command Groups

The cloud commands are organized into the following groups. Select a group to see its commands, flags, examples, and output.

- [Machine Management](/cloud/cli-reference/machines) - List machines in your organization.
- [Application Commands](/cloud/cli-reference/apps) - List, create, delete, export, import, and inspect apps and their parameters.
- [Build Commands](/cloud/cli-reference/builds) - Create, list, cancel, export, import, inspect builds and view build logs.
- [Deployment Commands](/cloud/cli-reference/deploy) - Build and promote in a single command.
- [Environment Commands](/cloud/cli-reference/env) - List, edit, get, set, and unset environment variables.
- [Process Management](/cloud/cli-reference/processes) - Exec into, list, stop, and run one-off processes.
- [Release Management](/cloud/cli-reference/releases) - List, create, inspect, promote, and rollback releases.
- [Service Management](/cloud/cli-reference/services) - List, restart, and scale services.
- [Resource Management (Cloud Databases)](/cloud/cli-reference/resources) - Interact with managed Cloud Databases.
- [Monitoring Commands](/cloud/cli-reference/logs) - Stream and filter application logs.
- [Configuration Management](/cloud/cli-reference/config) - Get, set, and list configurations.
- [Utility Commands](/cloud/cli-reference/utility) - Copy files to and from processes, and run test suites.

## Common Patterns

### Complete Deployment Workflow

```bash
# Create machine via Console first (see Machine Management section)
# Create the application
$ convox cloud apps create myapp -i prod

# Set environment variables
$ convox cloud env set API_KEY=... -a myapp -i prod

# Deploy the application
$ convox cloud deploy -a myapp -i prod --description "Initial deployment"

# Scale service
$ convox cloud scale web --count 3 --cpu 500 -a myapp -i prod

# Monitor logs (streams by default; use --no-follow for one-time dump)
$ convox cloud logs -a myapp -i prod --service web
```

### Development Workflow

```bash
# Create dev machine via Console
# Then deploy
$ convox cloud deploy -a myapp -i dev

# Run migrations
$ convox cloud run web "rake db:migrate" -a myapp -i dev

# Debug with shell
$ convox cloud run web bash -a myapp -i dev
```

### Backup and Restore

```bash
# Export application
$ convox cloud apps export -a myapp -i prod --file backup.tgz

# Export database
$ convox cloud resources export database -a myapp -i prod --file db.sql

# Import to new machine
$ convox cloud apps import -a myapp -i staging --file backup.tgz
```

`convox cloud apps export` includes the data of each database Resource, and `convox cloud apps import` loads it into the new application. Do not follow it with `convox cloud resources import` of the same database: that loads the data a second time. Use `resources export` and `resources import` on their own to copy one database into an application that already exists.

## Tips and Best Practices

1. **Always specify the machine**: Most commands require `-i <machine>`
2. **Use aliases**: Set up shell aliases for common commands
3. **Watch a listing**: `--watch <seconds>` on a listing command such as `convox cloud ps` or `convox cloud machines` reruns it at that interval until you stop it
4. **Describe changes**: Use `--description` for builds and deploys
5. **Test in staging**: Deploy to a staging machine before production

## Error Handling

Common error patterns and solutions:

| Error | Solution |
|-------|----------|
| `no machine found matching '<name>'` | Verify machine name with `convox cloud machines` |
| `multiple machines match for '<name>', please be more specific (e.g. <org-name>/<machine-name>)` | Pass the machine as `<organization>/<machine>` |
| `machine not specified` | Add `-i <machine>` or set `CONVOX_MACHINE` |
| "insufficient resources" | Scale down services, or [resize the machine](/cloud/machines/resize) to a larger size in the Console |
| "build timeout" | Optimize Dockerfile or contact support |
| "permission denied" | Ensure you're logged in: `convox login` |

## Getting Help

For detailed help on any command:

```bash
$ convox cloud <command> --help
```

For support:
- Documentation: [Convox Docs](/getting-started/introduction)
- Community: [community.convox.com](https://community.convox.com)
- Email: cloud-support@convox.com
