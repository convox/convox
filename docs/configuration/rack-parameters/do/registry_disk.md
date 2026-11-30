---
title: "registry_disk"
description: "The registry_disk Digital Ocean rack parameter sets the size of the volume the Rack creates for its registry, defaulting to 50Gi."
slug: registry_disk
url: /configuration/rack-parameters/do/registry_disk
---

# registry_disk

## Description
The `registry_disk` parameter sets the size of the persistent volume claim the Rack creates for its built-in registry.

On Digital Ocean the registry stores images in a Spaces bucket the Rack creates, not on this volume, so `registry_disk` does not limit how many images the Rack can hold. From Rack version 3.25.13 the registry does not mount the volume. The Rack still creates it.

## Default Value
The default value for `registry_disk` is `50Gi`.

## Use Cases
- **Resource Configuration**: Ensure that your Convox rack is configured according to your needs and Digital Ocean best practices.

## Setting Parameters
To set the `registry_disk` parameter, use the following command:
```bash
$ convox rack params set registry_disk=50Gi -r rackName
Updating parameters... OK
```
This command sets the `registry_disk` parameter to the specified value.

## See Also
- [Digital Ocean](/installation/production-rack/do) for installing a Digital Ocean Rack
- [Rack Parameters: Digital Ocean](/configuration/rack-parameters/do) for the full list of parameters
