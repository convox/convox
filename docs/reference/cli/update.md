---
title: "update"
description: "The convox update command updates the Convox CLI to the latest version and links to the workflow for updating a rack one minor version at a time."
slug: update
url: /reference/cli/update
---
# update

## update

Update the Convox CLI to the latest version.

### Usage
```bash
    convox update
```
### Examples
```bash
    $ convox update
    Updating to 3.24.11... OK
```

## Rack Updates

For detailed information about updating racks, see the [Rack Management](/management/cli-rack-management) page.

When updating across minor versions, update one minor version at a time. For example, to go from 3.21.x to 3.23.x, first update to the latest 3.22.x release, then to 3.23.x. Patch version updates within the same minor version can be applied directly.

On AWS, some updates from 3.24.x and 3.25.x need intermediate versions, such as 3.25.14 before any 3.26.x version. See [Required Intermediate Versions on AWS](/management/cli-rack-management#required-intermediate-versions-on-aws). From CLI version 3.26.1, `convox rack update` refuses those direct jumps and prints the versions to update through.

Check your current version with `convox version`. See the [version](/reference/cli/version) command reference.

## See Also

- [CLI Rack Management](/management/cli-rack-management) for rack update best practices
- [Release History](/reference/releases) for all v3 releases and Kubernetes version compatibility
- [Version](/reference/cli/version) for checking CLI and rack versions
