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

The catalog uses MongoDB 7.0.50 and [checksummed Ubuntu security updates](https://snapshot.ubuntu.com/ubuntu/20261213T000000Z/dists/jammy-security/main/binary-amd64/). It keeps the MongoDB server, shell and cold backup tools. It drops privileges with `setpriv` and omits the unused YAML reader, database utilities and router. Use only the installer configuration. Test installation, upgrade and recovery whenever changing this recipe.

## Evidence

The CI artifact is named `release-inventory`. Preserve the following files from the exact candidate run alongside its archive and checksums.

- `checks.json` records the release version, UTC timestamp, archive digest, local image IDs, catalog recipe and frontend lock digests, scanner versions and Trivy counts. It appears only after every check succeeds.
- `gateway.cdx.json`, `catalog.cdx.json` and `frontend.cdx.json` are [CycloneDX software bills of materials](https://trivy.dev/docs/latest/supply-chain/sbom/). The frontend inventory covers the locked build dependencies, including development packages.
- `go-modules.txt` records the Go module graph for the checkout.

Keep the raw `*.trivy.json` reports private. Record the deployed registry digest separately. A Docker image ID identifies a different object from a registry manifest digest. When reproducing the check later, compare the recipe and package inventory as a catalog rebuild can have a different image ID.
