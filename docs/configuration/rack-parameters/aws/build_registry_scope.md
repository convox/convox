---
title: "build_registry_scope"
description: "The build_registry_scope AWS rack parameter sets whether a Build can use the images of every App on the Rack or only its own App's. Defaults to rack."
slug: build_registry_scope
url: /configuration/rack-parameters/aws/build_registry_scope
---

# build_registry_scope

## Description

The `build_registry_scope` parameter sets how much of the Rack's registry a [Build](/reference/primitives/app/build) can use.

| Value | Behavior |
|:------|:---------|
| `rack` | A Build can use the images of every App on the Rack |
| `app` | A Build can use only the images of the App being built. Builds and deploys that use another App's image are refused |

On AWS each App has its own ECR repository, `<account>.dkr.ecr.<region>.amazonaws.com/<rack>/<app>`. An image belongs to another App when it is in a different repository under `<rack>/` in the same account and region.

## Default Value

The default value is `rack`.

## What app Refuses

| Where | What is refused | Error |
|:------|:----------------|:------|
| `convox build --external` and `convox deploy --external` | A push or pull of another App's repository with the registry token the Rack returns for the Build | `this token is limited to the repository of app <app>` |
| A Build on the Rack | Another App's image in `FROM`, `COPY --from`, `RUN --mount from=`, `# syntax=` or a Service `image:` | `an image in this build belongs to another app, which is not allowed while build_registry_scope=app: use an image of <app> or one outside the rack registry` |
| Promoting a Release | Another App's image in a Service's `initContainer.image` or in the [`image`](/reference/primitives/app/resource#custom-images) of a containerized Resource | `service web: initContainer: image <image> belongs to another app, which is not allowed while build_registry_scope=app`, or the same text starting with `resource <name>:` |
| [`convox builds import-image`](/reference/cli/builds-import-image) | Another App's image as the image to import, or in a Service `image:` of the Build's manifest | The same text, starting with `build <id>:` or `service <name>:` |

The promote check lists one line for each image it refuses. `convox apps params set`, `convox apps lock` and `convox apps unlock` promote the active Release again and skip the check. `--force` does not skip it.

A Service `image:` is checked when the Build is created, not at promote. Promoting or rolling back to a Release whose Build was created earlier is not refused for a Service `image:`.

An external Build runs Docker on your machine, so the Build check on the Rack does not apply to it. The registry token does.

`app` does not refuse:

- the App's own images
- public images and images in other registries, including registries added with [`convox registries add`](/reference/cli/registries)
- ECR repositories of the same account outside `<rack>/`, such as `mycorp/base`, and the [ecr_docker_hub_cache](/configuration/rack-parameters/aws/ecr_docker_hub_cache) repositories

With `app`, `--build-args BUILD_AUTH` without a value leaves out the Rack's own ECR login. See [Security Warning for BUILD_AUTH](/reference/primitives/app/build#security-warning-for-build_auth).

## Before You Set app

| If you have | Do this first |
|:------------|:--------------|
| A base image that is built as one App and used by other Apps | Push it to an ECR repository outside `<rack>/`, or to another registry. With `app` the other Apps can no longer build from it |
| External Builds of different Apps that run at the same time on one machine | Give each its own Docker configuration directory with `DOCKER_CONFIG`. Docker keeps one login for each registry host, and every App of a Rack pushes to the same host |
| A Service `initContainer.image` or a Resource `image` that names another App's image | Change it to an image outside `<rack>/`. Running Processes are not checked again, so the App keeps running and its next deploy is refused |

A registry token issued for an external Build before the change is not limited to its App. It stays valid for up to 24 hours.

`build_registry_scope` covers registry access only. To separate Apps further, set it together with these parameters:

| Parameter | Value |
|:----------|:------|
| [app_rack_url_disable](/configuration/rack-parameters/aws/app_rack_url_disable) | `true` |
| [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) | `true` |
| [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled) | `true` |
| [pod_security_standard](/configuration/rack-parameters/aws/pod_security_standard) | `baseline` |
| [pod_security_mode](/configuration/rack-parameters/aws/pod_security_mode) | `enforce` |

Read each parameter's page before you turn it on. `pod_security_mode=enforce` refuses pods that do not meet the standard.

## Setting the Parameter

```bash
$ convox rack params set build_registry_scope=app -r rackName
Updating parameters... OK
```

Setting `app` prints a warning on stderr that names the related parameters that are not set. With all of them set, no warning is printed.

```text
WARNING: build_registry_scope=app covers registry access only. To separate apps further, also set app_rack_url_disable=true pod_imds_block_enabled=true build_imds_block_enabled=true pod_security_standard=baseline pod_security_mode=enforce.
```

To go back, set the parameter to `rack`:

```bash
$ convox rack params set build_registry_scope=rack -r rackName
Updating parameters... OK
```

You can also set the parameter from the Rack's settings in the Console.

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

`convox rack params` lists stored values only, so `build_registry_scope` does not appear until you set it. It belongs to the `security` and `build` parameter groups.

## Additional Information

- **Validation:** must be `rack` or `app`, in lowercase. Any other value is rejected with `param 'build_registry_scope' must be 'rack' or 'app'`. The parameter is not clearable: an empty value is rejected with `param 'build_registry_scope' requires an explicit value (omit to keep current)`.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first. On a Rack below `3.26.3` the parameter has no effect, and the Rack update removes it with `NOTICE: removing parameters not supported by version <version>: build_registry_scope`.
- **Downgrade:** downgrading below `3.26.3` removes the parameter with the same `NOTICE`. An external Build that is running during the downgrade can fail at its push. Run it again. A Rack managed through the Console keeps the stored value and applies it again on the next update to `3.26.3` or later. A self-managed Rack drops the value, so set it again after upgrading.
- **Providers:** AWS, GCP, Azure, DigitalOcean and metal. See [GCP](/configuration/rack-parameters/gcp/build_registry_scope), [Azure](/configuration/rack-parameters/azure/build_registry_scope) and [DigitalOcean](/configuration/rack-parameters/do/build_registry_scope). On metal Racks, set it through the CLI. Local Racks do not accept it.

## See Also

- [External Builds](/reference/cli/build#external-builds) for how an external Build pushes to the Rack
- [Build](/reference/primitives/app/build) for build arguments and `BUILD_AUTH`
- [app_rack_url_disable](/configuration/rack-parameters/aws/app_rack_url_disable) for keeping the Rack API password out of App Processes
- [pod_security_standard](/configuration/rack-parameters/aws/pod_security_standard) and [pod_security_mode](/configuration/rack-parameters/aws/pod_security_mode) for Pod Security Standards on App namespaces
- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) and [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled) for blocking instance metadata from App and Build pods
