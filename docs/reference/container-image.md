---
description: "The tessera container image: its tags, contents, user, entrypoint, ports and labels, and how to check its provenance."
---

# Container image

**tessera** is published as the public image `ghcr.io/gtriggiano/tessera`, for linux/amd64 and linux/arm64, built from the same binaries as the release archives. The image is part of the [public interface](./versioning.md#public-interface): an incompatible change to its entrypoint, user, default configuration path, exposed ports or platforms is a breaking change.

The image of the release that this documentation describes:

```text
ghcr.io/gtriggiano/tessera:{{VERSION}}
```

[Installation](../guide/installation.md#container-image) shows how to run it.

## Tags

| Tag | Example | Points to | Moves? |
| --- | --- | --- | --- |
| `X.Y.Z` | `1.0.0` | That release | Never, once the release is published |
| `X.Y` | `1.0` | The latest patch release of that minor version | Yes, with each patch release of that minor version |
| `X` | `1` | The latest release of that major version | Yes, with each release of that major version |
| `latest` | | The latest release | Yes, with each release |
| `X.Y.Z-rc.N` | `1.1.0-rc.1` | A release candidate, for testing only | Never |

Tags have no `v` prefix. Only releases and release candidates publish an image. The floating tags `X.Y`, `X` and `latest` move to a new release only after its image has passed its checks on both platforms, and never to a [release candidate](./versioning.md#release-candidates). For a reference that never changes, use the digest given in the release notes: `ghcr.io/gtriggiano/tessera@sha256:…`.

## Contents

| Property | Value |
| --- | --- |
| Base image | `gcr.io/distroless/static-debian13:nonroot`, pinned by digest, with no shell and no package manager |
| Binary | `/usr/bin/tessera` |
| Entrypoint | `/usr/bin/tessera` |
| Default command | `serve` |
| Environment | `TESSERA_CONFIG=/etc/tessera/config.yaml` |
| User | `65532:65532` |
| Exposed ports | `9001` (gRPC listener) and `9090` (admin listener) |
| License files | `LICENSE`, `NOTICE` and `THIRD_PARTY_LICENSES`, in `/usr/share/doc/tessera/` |
| Platforms | `linux/amd64`, `linux/arm64` |

- **Configuration.** tessera reads `/etc/tessera/config.yaml`, through `TESSERA_CONFIG`. Mount your file there, or give `--config` after the command ([Configuration file](./cli.md#configuration-file)).
- **Listeners.** The defaults of [`server.listen`](./configuration.md#server-listen) and [`admin.listen`](./configuration.md#admin-listen), `:9001` and `:9090`, listen on every interface of the container. Neither listener has authentication: let only Envoy reach port `9001`, and only your health checks and Prometheus reach port `9090`.
- **Files.** The user `65532` must be able to read the configuration file, the [set files](./configuration.md#sets-name-file) and the [databases](./configuration.md#enrichment-geo-database) that you mount.
- **File system.** tessera writes nothing to disk: run the container with a read-only root file system.
- **Arguments.** Arguments after the image name replace the default command, for example `version`, `config validate` or `eval` ([CLI reference](./cli.md)).
- **No shell.** Probes and hooks cannot run shell commands. Check the health of tessera with the [admin endpoints](./admin-endpoints.md) or the [gRPC health service](./grpc-api.md#health-service).

## Labels

Each image carries these [OCI labels](https://github.com/opencontainers/image-spec/blob/main/annotations.md):

| Label | Value |
| --- | --- |
| `org.opencontainers.image.title` | `tessera` |
| `org.opencontainers.image.description` | `An external authorization service for Envoy` |
| `org.opencontainers.image.version` | The release version, such as `1.0.0` |
| `org.opencontainers.image.revision` | The full commit hash of the release |
| `org.opencontainers.image.created` | The date of that commit |
| `org.opencontainers.image.source` | `https://github.com/gtriggiano/tessera` |
| `org.opencontainers.image.documentation` | `https://gtriggiano.github.io/tessera/` |
| `org.opencontainers.image.licenses` | `Apache-2.0` |

The multi-platform image index carries the description, the source and the licenses as annotations too.

## Provenance and SBOM

The image of each release has a provenance attestation, signed by GitHub, that ties it to the release workflow and to the commit of the release. Check it with the [GitHub CLI](https://cli.github.com/):

```sh
gh attestation verify oci://ghcr.io/gtriggiano/tessera:{{VERSION}} --repo gtriggiano/tessera \
  --cert-identity-regex '^https://github\.com/gtriggiano/tessera/\.github/workflows/release\.yml@refs/(heads/main|tags/v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?)$'
```

The command exits with a status other than 0 when the attestation does not match. Each image also carries an SPDX software bill of materials, attached by the build as an attestation in the registry. [Verify a release](../guide/installation.md#verify-a-release) explains `--cert-identity-regex` and checks the archives too.

## Updates

Only the latest release receives fixes ([Supported versions](./versioning.md#supported-versions)). A new base image is released as a patch release. To follow fixes, track the `X.Y` tag of your minor version and restart your containers when it moves, or update a pinned version tag or digest yourself.
