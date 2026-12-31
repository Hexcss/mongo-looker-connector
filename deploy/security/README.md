# Release security checks

[Verify](../../.github/workflows/verify.yml) runs the checks on pull requests and manual runs. The job scans the archive used by the standalone lifecycle test. Before publishing, run the same checks from the staging checkout with the **actual release archive** and its adjacent trusted `SHA256SUMS`. Rebuilding locally can produce a different archive.

Use Linux/amd64, Docker with BuildKit, Python 3.10+, curl, tar, the Go toolchain from `go.mod` and Node.js 22 with npm. Allow access to GitHub releases, the Go module mirror and checksum database, npm, the Go advisory database, Trivy's advisory database, Docker Hub and the Ubuntu snapshot service.

```sh
umask 077
work=$(mktemp -d)
python3 -B deploy/security/check_test.py
python3 -B deploy/security/check.py \
  "$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz" "$work/security"
```

The checker requires a new output directory. It verifies and loads the archive through the [installer](../selfhost/release_image.py), copies the gateway from a stopped container, and builds the [catalog](catalog.Dockerfile) through the same [helper](../selfhost/catalog.py) as the installer. Both image scans use local immutable image IDs. It copies only the frontend manifests to a temporary directory.

| Check | Release gate |
| --- | --- |
| Go dependencies and [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) | Module verification and source and binary scans must succeed. |
| Frontend | npm audit includes development dependencies. HIGH and CRITICAL findings block release. |
| [Trivy](https://github.com/aquasecurity/trivy/releases/tag/v0.77.0) | Scan the gateway, MongoDB catalog and frontend lockfile. Require matching images and nonempty package inventories. Block every HIGH or CRITICAL finding, including those without a fix. |

Any failed tool invocation blocks release. Review lower severities in the local reports. For an update, verify the upstream scanner release and SHA-256, review the [Go scanner version](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck@v1.11.0), and rerun the gates. Advisory databases change over time. Scans detect known issues within their package coverage and cannot certify a deployment.

The catalog uses MongoDB 7.0.50 and [checksummed Ubuntu security updates](https://snapshot.ubuntu.com/ubuntu/20261231T000000Z/dists/jammy-security/main/binary-amd64/). It keeps the MongoDB server, shell and cold backup tools. It drops privileges with `setpriv` and omits the unused YAML reader, database utilities and router. Use only the installer configuration. Test installation, upgrade and recovery whenever changing this recipe.

## Catalog findings

The December 14 RC2 comparison used the same Trivy version and vulnerability database on both catalog images. Each affected package and advisory pair counts once. One advisory can affect multiple packages.

| Catalog | Medium | Low | Distinct advisories | Findings with a listed fix |
| --- | ---: | ---: | ---: | ---: |
| RC1 | 126 | 19 | 67 | 96 |
| RC2 | 17 | 3 | 20 | 0 |

Updating retained packages resolved 84 findings. Omitting unneeded components removed 41 more. The remaining packages are `libgnutls30` (6), `libcurl4` (3), `libssl3` (3), `libc6` (2), `libgcc-s1` (2), `librtmp1` (2), `libpcre2-8-0` (1) and `libzstd1` (1). The runtime links these libraries directly or through other dependencies. A missing fixed version leaves the finding open.

The [build](catalog.Dockerfile) copies the installer commands, the MongoDB binaries and their linked libraries into an empty filesystem. It maps each executable and library to its installed package and copies version metadata and notices. Only the supported installer entrypoint and cold backup flow are in scope. Use the [standalone upgrade](../selfhost/README.md#upgrade-and-roll-back) to replace an existing image. The Cloud Run gateway uses a separate Firestore catalog.

### December 23 catalog review

The RC2 release inventory recorded 20 findings on December 14, 2026. A fresh scan of that same catalog image on December 23 found 50. The following comparison uses Trivy 0.77.0 with the database updated at 01:45 UTC on December 23 for both images. The December 23 build was an intermediate local candidate.

| Catalog | Medium | Low | Distinct advisories | Findings with a listed fix |
| --- | ---: | ---: | ---: | ---: |
| [Published RC2](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.2) rescanned | 46 | 4 | 29 | 28 |
| Patched RC3 candidate | 19 | 3 | 19 | 0 |

Verified the RC2 archive checksum and matched its gateway and catalog IDs to the published inventory. The candidate uses the [December 23 Ubuntu snapshot](https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/). Checked the signed Jammy security and updates indexes and the SHA-256 of all 17 package downloads. Both catalog inventories contain the same 52 package names. Six installed versions changed.

| Updated runtime | Jammy version | Findings removed |
| --- | --- | ---: |
| `libcurl4` | `7.81.0-1ubuntu1.32` | 3 |
| `libgcc-s1` | `12.3.0-1ubuntu1~22.04.5` | 1 |
| `libgssapi-krb5-2`, `libk5crypto3`, `libkrb5-3`, `libkrb5support0` | `1.19.2-2ubuntu0.13` | 24 |

Comparing package and advisory IDs confirmed removal of all 28 findings with listed fixes. Neither scan reported HIGH or CRITICAL findings. The gateway and frontend scans, Go source and binary checks and npm audit were clear within their coverage. The candidate recipe SHA-256 is `a1ddc1d390044fd4b9fdd5eb7e731107cb608cd4dbaf6411e5dde91e02966edd`.

**Open for release review.** Trivy still reports 22 findings across 19 advisories. No fixed Jammy versions were listed. Keep them visible and recheck before promotion.

| Area | Remaining package findings | Review before release |
| --- | --- | --- |
| Networking and TLS | GnuTLS 6, OpenSSL 3, RTMP 2 | Keep the catalog on the private Compose network. Review linked library use before changing network or TLS settings. |
| Core runtime | glibc 4, GCC 1, PCRE2 1, Zstandard 1 | Check the exact binaries and loaded components when deciding applicability. Preserve library coverage in the inventory. |
| Kerberos | One advisory across four libraries | The image contains linked libraries. The installer does not run a Kerberos password service. Retain the findings pending vendor disposition. |

Library presence alone cannot establish exploitability. No findings were suppressed or accepted as exceptions. The standalone catalog image is separate from the Google Cloud Firestore catalog.

For the next refresh, verify the Jammy security and updates `InRelease` signatures with Ubuntu's archive keyring, then compare the amd64 package indexes with the signed SHA-256 values. Update the snapshot date, package URLs and checksums from those indexes. Repeat the lifecycle suite and compare old and new scans using the same advisory database. Keep the remaining findings visible and review any new fixed versions.

### December 31 catalog review

Trivy 0.77.0 with the December 31, 2026 database (07:08 UTC) compared the published RC2 image, the earlier RC3 build and the updated recipe. These are package and advisory pairs. Repeat the checks against the final archive for each release.

| Standalone catalog | Medium | Low | Distinct advisories | Findings with a listed fix |
| --- | ---: | ---: | ---: | ---: |
| RC2 rescanned | 47 | 5 | 31 | 32 |
| December 23 candidate rescanned | 20 | 4 | 21 | 4 |
| December 31 candidate | 17 | 3 | 17 | 0 |

The signed [Jammy security](https://snapshot.ubuntu.com/ubuntu/20261231T000000Z/dists/jammy-security/) and [updates](https://snapshot.ubuntu.com/ubuntu/20261231T000000Z/dists/jammy-updates/) indexes agreed on all 17 package checksums. The new pins update `libc6` and `libc-bin` to `2.35-0ubuntu3.20` and `libcurl4` to `7.81.0-1ubuntu1.33`. The catalog recipe SHA-256 is `6c8b99844afe67cc6fbdb46fd1f9150f0f1a4b48bb8c1041e8649c621172cd78`.

The comparison by package and advisory ID found no new findings after the upgrade and confirmed removal of all 32 with listed fixes since RC2. The remaining counts match the December 23 review except that glibc now has two findings. Keep these open, check the vendor indexes before stable release and record the next scan independently.

## Evidence

The CI artifact is named `release-inventory`. Preserve the following files from the exact candidate run alongside its archive and checksums.

- `checks.json` records the release version, UTC timestamp, archive digest, local image IDs, catalog recipe and frontend lock digests, scanner versions and Trivy counts. The catalog summary includes distinct advisories, findings with fixed versions and per-package counts. It appears only after every check succeeds.
- `gateway.cdx.json`, `catalog.cdx.json` and `frontend.cdx.json` are [CycloneDX software bills of materials](https://trivy.dev/docs/latest/supply-chain/sbom/). The frontend inventory covers the locked build dependencies, including development packages.
- `go-modules.txt` records the Go module graph for the checkout.

Keep the raw `*.trivy.json` reports private. Record the deployed registry digest separately. A Docker image ID identifies a different object from a registry manifest digest. When reproducing the check later, compare the recipe and package inventory as a catalog rebuild can have a different image ID.
