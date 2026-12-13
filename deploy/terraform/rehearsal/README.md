# Disposable operations rehearsal

Use this root only in an existing [admin-enabled sandbox](../README.md). It reads the fixture URI and registry from the foundation state, uses the existing version-management role on a new secret and grants a dedicated identity read-only access to the fixture database. It leaves the running sandbox services and their catalog untouched.

The rehearsal has a separate GCS state prefix, two IAM-private Cloud Run services, three service identities, a disposable Firestore database and a dedicated Secret Manager container. Its combined console supports rolling both services back to v0.14. A production deployment uses [separate protected and public services](../production/README.md).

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

Check anonymous denial on both origins, then use an operator ID token for Cloud Run and mint a separate assertion for the returned `admin_email` and `admin_audience`. Use only synthetic connections and credentials here. Both the catalog and its Secret Manager versions are disposable.

To simulate a catalog outage, repeat plan and apply with `TF_VAR_catalog_unavailable=true`. This redirects only the rehearsal gateway to an unavailable database. Verify the candidate's authenticated readiness endpoint returns HTTP 503. Set the flag back to `false`, apply and verify recovery. Change `TF_VAR_image_uri` for both services together, reapply, check the exact report results and revoked grants on the previous and candidate versions, then run `plan -detailed-exitcode`. Expect zero.

After collecting evidence, verify the state prefix and inspect every deletion before applying the teardown plan. Only the rehearsal's services, identities, bindings, catalog and secret should be removed. The drill cannot restore credentials after teardown.

```bash
"$tf" -chdir="$drill" plan -destroy -out=teardown.tfplan
"$tf" -chdir="$drill" show teardown.tfplan
"$tf" -chdir="$drill" apply teardown.tfplan
```
