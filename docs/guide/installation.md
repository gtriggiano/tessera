---
description: "Install tessera from the container image, from a release archive for Linux or macOS, or from source, and verify what you download."
---

# Installation

Install **tessera** from the container image, from a release archive, or by building it from source. The image and the archives of a release contain the same binaries.

| Method | Platforms |
| --- | --- |
| [Container image](#container-image) | linux/amd64, linux/arm64 |
| [Release archive](#release-archive) | Linux and macOS, amd64 and arm64 |
| [Build from source](#build-from-source) | Any platform with Go, Git and Make |

The commands on this page install the release that this documentation describes. The [releases page](https://github.com/gtriggiano/tessera/releases) lists every release, and [Versioning](../reference/versioning.md) explains what a version number promises.

## Container image

The image `ghcr.io/gtriggiano/tessera` is public: pulling it needs no login.

```sh
docker pull ghcr.io/gtriggiano/tessera:{{VERSION}}
```

The image runs `tessera serve` and reads its configuration from `/etc/tessera/config.yaml`. It runs as an unprivileged user and has no shell. tessera writes nothing to disk, so the container works with a read-only root file system. The [container image reference](../reference/container-image.md) lists its tags, paths and labels.

Save a configuration as `config.yaml`, such as the policy of the [Quickstart](./quickstart.md#write-a-policy). Then mount it into the container and start tessera:

```sh
docker run --rm --read-only \
  -p 127.0.0.1:9001:9001 -p 127.0.0.1:9090:9090 \
  -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}}
```

tessera logs one event per line on standard output, and a [`ready`](../reference/logs.md#ready) event once both listeners are open. Leave it running, and check it from a second terminal:

```sh
curl http://127.0.0.1:9090/readyz
```

```text
ready
```

Port `9001` is the gRPC listener, for Envoy, and port `9090` the admin listener, for health checks and metrics. Stop tessera with Ctrl-C.

::: danger Publish each port only to its clients
Neither listener has authentication, and both listen on every interface of the container by default. Let only Envoy reach port `9001`, and only your health checks and Prometheus reach port `9090`. The command above publishes both on the loopback address of your machine only.
:::

Run another command by giving it after the image name, for example to check the configuration:

```sh
docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}} config validate
```

```text
configuration valid
```

In production, refer to the image by the digest given in the release notes, which never changes, or by the version tag. Tags such as `latest` move to newer releases ([Tags](../reference/container-image.md#tags)).

## Release archive

Each release attaches an archive per platform, with the `tessera` binary, `LICENSE`, `NOTICE`, `THIRD_PARTY_LICENSES`, `README.md` and `CHANGELOG.md`. Download the archive for your platform and the checksums file, check the archive, then extract and install the binary:

::: code-group

```sh [Linux amd64]
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_linux_amd64.tar.gz
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_checksums.txt
sha256sum --check --ignore-missing tessera_{{VERSION}}_checksums.txt
tar -xzf tessera_{{VERSION}}_linux_amd64.tar.gz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [Linux arm64]
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_linux_arm64.tar.gz
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_checksums.txt
sha256sum --check --ignore-missing tessera_{{VERSION}}_checksums.txt
tar -xzf tessera_{{VERSION}}_linux_arm64.tar.gz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [macOS amd64]
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_darwin_amd64.tar.gz
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_checksums.txt
shasum -a 256 --check --ignore-missing tessera_{{VERSION}}_checksums.txt
tar -xzf tessera_{{VERSION}}_darwin_amd64.tar.gz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [macOS arm64]
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_darwin_arm64.tar.gz
curl -fLO https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_checksums.txt
shasum -a 256 --check --ignore-missing tessera_{{VERSION}}_checksums.txt
tar -xzf tessera_{{VERSION}}_darwin_arm64.tar.gz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

:::

The check prints the name of the archive followed by `OK`. Then check the installed binary:

```sh
tessera version
```

`tessera version` prints the version you downloaded, the commit it was built from, the Go version and the date of that commit ([CLI reference](../reference/cli.md#tessera-version)).

::: tip macOS and downloads from a browser
An archive downloaded with `curl` runs as is. If you download it with a browser instead, macOS marks the binary as quarantined and refuses to run it. Remove the mark with `xattr -d com.apple.quarantine tessera`.
:::

## Verify a release

Every archive and every image has a provenance attestation, signed by GitHub. It ties the file or the image to the release workflow of the tessera repository and to the commit of the release. Check one with the [GitHub CLI](https://cli.github.com/), here the Linux amd64 archive and the image:

```sh
gh attestation verify tessera_{{VERSION}}_linux_amd64.tar.gz --repo gtriggiano/tessera \
  --cert-identity-regex '^https://github\.com/gtriggiano/tessera/\.github/workflows/release\.yml@refs/(heads/main|tags/v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?)$'
gh attestation verify oci://ghcr.io/gtriggiano/tessera:{{VERSION}} --repo gtriggiano/tessera \
  --cert-identity-regex '^https://github\.com/gtriggiano/tessera/\.github/workflows/release\.yml@refs/(heads/main|tags/v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?)$'
```

Each command exits with a status other than 0 when the attestation does not match. `--cert-identity-regex` accepts only an attestation made by the release workflow, run on the `main` branch or on a release tag. Without it, an attestation made by any workflow of the repository, on any branch, would pass. `--signer-workflow` is not enough: it checks the workflow file, but not the branch it ran on.

Releases are immutable: once published, their tag and their files never change. GitHub attests each release as a whole, and each of its files:

```sh
gh release verify v{{VERSION}} --repo gtriggiano/tessera
gh release verify-asset v{{VERSION}} tessera_{{VERSION}}_linux_amd64.tar.gz --repo gtriggiano/tessera
```

Each archive also has an SPDX software bill of materials, `tessera_<version>_<os>_<arch>.tar.gz.sbom.json`, attached to the release and listed in the checksums file.

## Build from source

You need Git, Make and Go 1.21 or later, which downloads the Go version that `go.mod` requires:

```sh
git clone https://github.com/gtriggiano/tessera.git
cd tessera
make build
bin/tessera version
```

`make build` writes the binary to `bin/tessera`. A build from source reports the version `dev`, with the commit it was built from and the date of that commit:

```text
tessera dev (revision 1ef3243fd10921f8ca1c9eda2df3f7ef74b26302; go1.27.4; built 2026-11-30T14:33:01Z)
```

To build the code of a release, check out its tag (`git checkout v{{VERSION}}`) before `make build`. [CONTRIBUTING.md](https://github.com/gtriggiano/tessera/blob/main/CONTRIBUTING.md) describes the other targets and the checks.

## Next steps

- [Connect Envoy](./connect-envoy.md): add tessera to your Envoy configuration.
- [Deploy and shut down](./deployment.md): run tessera in production, with probes and a shutdown that cuts no request.
- [Quickstart](./quickstart.md): decide a first request, then run tessera behind Envoy.
- [Container image reference](../reference/container-image.md): tags, contents and labels of the image.
