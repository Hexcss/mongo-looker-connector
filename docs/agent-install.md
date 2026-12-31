# Installing with an AI agent

An agent can install and operate this project. For an independent [v1.0 acceptance run](roadmap/acceptance.md), start a new session on a clean host with the release checkout, access to the intended environment and only the published instructions. A separate human installer is optional. Record any missing step that required coaching.

## Give the agent a bounded assignment

> Install the specified version in the designated isolated environment. Verify the release artifacts, private admin boundary, read-only reporting, backup and recovery. Preserve existing data, permissions and public reporting URLs. Stop before replacing an unknown installation or exposing a service outside the agreed scope. Give me the verified results, remaining owner actions and rollback instructions. Never put secrets in messages, logs or Git.

Supply the release tag, profile, target host or project, workspace owner, intended reporting origin, permitted source and collections, backup destination and maintenance window. Use a private file or secret reference for credentials. Delegate the minimum access for this installation. Keep shell tracing off. Use synthetic data for acceptance.

## Install and verify

1. **Identify the target.** Compare the release tag with `VERSION`. Record the checkout revision and the tested staging revision from the release notes. The gateway reports the staging revision. Check the existing services, ports, state path and backups. For an existing installation, take a paired backup and follow the upgrade procedure.
2. **Standalone.** Follow the [Linux/amd64 guide](../deploy/selfhost/README.md#install-a-release) with the matching checkout, verified archive and trusted checksum. Use the same absolute state directory for every command. Expose only the reporting proxy through HTTPS. For the default loopback ports, run `python3 -B deploy/selfhost/health.py` from the matching checkout. The demo and disposable fixture are separate from a real installation.
3. **Google Cloud.** For the cloud profile use the [production Terraform root](../deploy/terraform/production/README.md), a dedicated state bucket and an image pinned by digest. Inspect the plan before applying. Preserve the IAP boundary and close temporary bootstrap access immediately, including after interrupted setup. Verify the allowed identity, excluded identity and empty follow-up plan. The personal sandbox uses a different IAM configuration.
4. **Account holder.** Hand over the location of the private first-use password file through a private channel. Have the owner set a new password within 24 hours. Route interactive Google consent and MFA to the account holder. Never ask for a password, token or one-time code in the transcript.
5. **First report.** Follow the [chart guide](setup-check.md) with an independent TLS fixture. Check the scope, denied fields and the expected totals of 59 and 42. Verify a fresh request and a visible chart over real HTTPS. A successful CLI probe covers only the API. Revoke test credentials and confirm denial.
6. **Recovery.** In isolation, test upgrade, rollback and re-upgrade on populated state before simulating loss. Restore from the protected recovery materials into a fresh environment. Confirm prior access stays denied. Record the [timings and outstanding approvals](roadmap/acceptance.md#recovery-and-paging). An incident notification requires acknowledgement by the assigned responder.

Return a redacted record for each profile with artifact hashes, observed service versions, passing and failed checks, operator interventions, backup age, actual data loss, time to the first correct chart, cleanup and unresolved steps. Mark unobserved checks pending. Keep private plans, tokens, URIs, identifiers and raw output outside the record.
