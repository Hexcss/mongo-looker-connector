# Disposable operations rehearsal

Use this root only in an existing [admin-enabled sandbox](../README.md). It reads the fixture URI and registry from the foundation state, uses the existing version-management role on a new secret and grants a dedicated identity read-only access to the fixture database. It leaves the running sandbox services and their catalog untouched.

The rehearsal has a separate GCS state prefix, two IAM-private Cloud Run services, three service identities, a disposable Firestore database and a dedicated Secret Manager container. Its combined console supports rolling both services back to v0.16.1. A production deployment uses [separate protected and public services](../production/README.md).

Allow 210 seconds for the first catalog grant before gateway creation. The hosted service also verifies its invoker access. Check the first sign-in and scoped read immediately after provisioning, then repeat them after two minutes to catch intermittent failures.

The intentional catalog outage requires a running listener so the monitor can observe a failing `/ready`. Only the outage variant sets `MLC_REHEARSAL_CATALOG_OUTAGE=true`. The gateway accepts this exception only on `mlc-rehearsal-gateway` in the `mongo-looker-connector` sandbox with the unavailable test database and rehearsal secret. Every normal revision performs the [startup check](../../../docs/operations.md#firestore-startup). Other projects should test recovery with an isolated, accessible catalog and omit the simulated outage.

From the repository root, set `PROJECT_ID`, `OPERATOR_ACCOUNT` and `TF_VAR_image_uri` to the sandbox project, operator and approved digest URI. Use the existing sandbox region.

```bash
export TF_VAR_admin_members="[\"user:$OPERATOR_ACCOUNT\"]"
tf=deploy/terraform/with-account
drill=deploy/terraform/rehearsal
"$tf" -chdir="$drill" init -lockfile=readonly -backend-config="bucket=$PROJECT_ID-tfstate"
"$tf" -chdir="$drill" plan -out=drill.tfplan
"$tf" -chdir="$drill" apply drill.tfplan
"$tf" -chdir="$drill" output
```

## Run the drill

The [verification script](../../sandbox/rehearsal.py) checks both service identities, images and traffic, requires anonymous denial, then uses a Google ID token for transport and a separate deployment-specific operator assertion. `check` signs in, ends the session, queries the two fixture orders with a five-minute collection grant, checks the exact rows and verifies revocation. Set `EXPECTED_REVISION` to check the release source commit too. Use only synthetic connections and credentials here.

```bash
set -o pipefail
evidence=$(mktemp)
export EXPECTED_VERSION="$(cat VERSION)"
python3 -B deploy/sandbox/rehearsal.py check | tee -a "$evidence"
```

Simulate a catalog outage by repeating the plan and apply with `export TF_VAR_catalog_unavailable=true`. This redirects only the rehearsal gateway to an unavailable database. Require HTTP 503 with the catalog-specific reason while the process remains healthy.

```bash
python3 -B deploy/sandbox/rehearsal.py outage | tee -a "$evidence"
```

Set `export TF_VAR_catalog_unavailable=false` and repeat the plan and apply. The following test requires permission to read and create Firestore documents in the rehearsal catalog and disable versions of the rehearsal secret.

```bash
python3 -B deploy/sandbox/rehearsal.py recover | tee -a "$evidence"
```

`recover` performs a **single-document restore**. It snapshots a new random managed connection in memory and removes it via the gateway to retire its pin. It [disables that version](https://docs.cloud.google.com/secret-manager/docs/reference/rest/v1/projects.secrets.versions/disable) in `mlc-rehearsal-secrets`, then [restores the document](https://firebase.google.com/docs/firestore/reference/rest/v1/projects.databases.documents/patch) only if it remains absent. It verifies source failure, catalog readiness and the unrelated demo report. A revision-checked edit with a fresh URI creates a new pin. The script confirms access under a fresh grant and removes the scratch connection. It prints request IDs for correlation. Full database disaster recovery and cross-project data migration require separate tests.

Change `TF_VAR_image_uri` for both services together to the v0.17.0 digest and set `EXPECTED_VERSION=0.17.0`. Update `EXPECTED_REVISION` if used, reapply, then rerun `check`. Repeat for the candidate, then run `plan -detailed-exitcode`. Expect zero. Only the candidate can run `outage` and `recover`.

## Teardown

After collecting evidence, verify the state prefix and inspect every deletion before applying the teardown plan. Only the rehearsal's services, identities, bindings, catalog and secret should be removed. The drill cannot restore credentials after teardown.

```bash
"$tf" -chdir="$drill" plan -destroy -out=teardown.tfplan
"$tf" -chdir="$drill" show teardown.tfplan
"$tf" -chdir="$drill" apply teardown.tfplan
```
