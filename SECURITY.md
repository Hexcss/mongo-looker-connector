# Security policy

[Report a vulnerability privately](https://github.com/Hexcss/mongo-looker-connector/security/advisories/new) · [Release history](https://github.com/Hexcss/mongo-looker-connector/releases) · [Operator guide](docs/operations.md)

## Reporting an issue

Use GitHub's private reporting form. Include the release, deployment profile, expected access or result, the observed impact and a minimal example using invented data. Remove credentials, account names, report links, infrastructure state, hostnames and customer data. Keep security reports out of public issues and pull requests.

The maintainers review private reports, confirm affected versions, coordinate remediation with the reporter and publish an advisory when a fix or mitigation is available. If a credential was exposed, revoke it promptly and preserve redacted audit evidence. Check each reporting and agent credential independently of the workspace login.

## Maintenance window

During 0.x, fixes target the latest generally available minor line. Install its newest patch. Older lines are upgrade sources only. A release candidate receives fixes on its way to release. This project has no guaranteed response time or long-term support branch. Maintainers prioritize unauthorized access, incorrect report totals and data loss ahead of feature work. Operators own host updates, database patching, identity policies, backup retention and alert delivery.

## Release checks

[Verification](.github/workflows/verify.yml) runs the [security checks](deploy/security/check.py) against the Go source, archived binary, frontend lockfile, gateway image and standalone catalog. Missing coverage, failed scanners and high or critical image findings block promotion. Review lower-severity results and repeat the checks on the exact staging archive. Publish the release checksums, dependency inventories and summary. Keep raw scan output private.

Verify a downloaded archive against a trusted checksum before use. The standalone catalog is built locally from pinned inputs. Record its local image ID and repeat the scan in the installation environment. The reporting database, reverse proxy, operating system and cloud permissions require separate operator review. See the [release checklist](docs/roadmap/production.md#v10-release-decision).
