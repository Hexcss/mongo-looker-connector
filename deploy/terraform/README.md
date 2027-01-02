# Google Cloud sandbox

Deploy the public website and registration service from the independent [publisher root](website/README.md). An optional [review hostname](review-host/README.md) gives the sandbox reporting proxy a DNS name the publisher controls. The sandbox gateway has no dependency on this website.

This guide deploys the fixture databases and workspace. To sign in to an existing installation, use the [sandbox launcher](../sandbox/README.md). For an installation independent of the sandbox, use the [production Terraform root](production/README.md).

The sandbox runs the gateway as an IAM-authenticated Cloud Run service in `europe-west1`. Its service account reads two dedicated Firestore Enterprise databases through their MongoDB-compatible endpoints. The `demo` connection exposes orders, shipping zones and benchmark collections in `mlc-sandbox`. The `sales-lab` connection joins sales records to `mlc-reference.regions`.

Run the following commands from the repository root with Bash, gcloud, Terraform 1.6 or later, Docker, and Python 3. The seed script uses PyMongo 4 (`python3 -m pip install 'pymongo>=4.7,<5'` in a virtual environment). Use a billing-enabled project with the Service Usage and Cloud Storage APIs available. The operator needs permission to manage the listed resources, enable services, update project IAM, use the gateway service account, and publish to the sandbox registry.

```bash
export PROJECT_ID='your-project-id'
export OPERATOR_ACCOUNT='your-authorized-gcloud-account'
export TF_VAR_region='europe-west1'
tf=deploy/terraform/with-account
stacks=deploy/terraform
bucket="${PROJECT_ID}-tfstate"

gcloud projects describe "$PROJECT_ID" --project="$PROJECT_ID" --account="$OPERATOR_ACCOUNT"
```

The wrapper obtains a short-lived token with explicit gcloud account and project flags for each Terraform command. The provider and the GCS backend use that token even when application-default credentials belong to a different account. An automation with workload identity can run Terraform directly using its own ADC and an explicit `TF_VAR_project_id`.

## State bucket

For a **new project with no existing state bucket**, bootstrap locally and migrate the bucket state to its own GCS prefix. Review the bucket name, location, and plan before applying.

```bash
cp "$stacks/bootstrap/local_backend_override.tf.example" "$stacks/bootstrap/local_backend_override.tf"
"$tf" -chdir="$stacks/bootstrap" init
"$tf" -chdir="$stacks/bootstrap" plan -out=bucket.tfplan
"$tf" -chdir="$stacks/bootstrap" apply bucket.tfplan
rm "$stacks/bootstrap/local_backend_override.tf"
"$tf" -chdir="$stacks/bootstrap" init -migrate-state -backend-config="bucket=$bucket"
```

On a fresh checkout of an **existing sandbox**, initialize each existing stack against its remote state. No local override is needed.

```bash
for stack in bootstrap sandbox gateway; do
  "$tf" -chdir="$stacks/$stack" init -lockfile=readonly -backend-config="bucket=$bucket"
done
```

The versioned state bucket enforces public access prevention and uniform bucket-level access. Restrict bucket access to Terraform operators. Each stack has its own state prefix. The repository ignores local state, saved plans, Terraform cache directories, and tfvars.

## Sandbox foundation and synthetic data

Applying the `sandbox` stack creates the dedicated `mlc-sandbox` and `mlc-reference` databases, fixture indexes, Docker registry, runtime identity, and project API enablement. Each database has its own resource-conditioned reader binding. The gateway authenticates through Cloud Run's attached service account with MONGODB-OIDC. The `mongodb_uri` and `reference_mongodb_uri` outputs identify the two endpoints. [Firestore authentication](https://docs.cloud.google.com/firestore/mongodb-compatibility/docs/connect)

```bash
"$tf" -chdir="$stacks/sandbox" init -lockfile=readonly -backend-config="bucket=$bucket"
"$tf" -chdir="$stacks/sandbox" plan -out=foundation.tfplan
"$tf" -chdir="$stacks/sandbox" apply foundation.tfplan
registry=$("$tf" -chdir="$stacks/sandbox" output -raw registry)
python3 deploy/sandbox/seed.py
python3 deploy/sandbox/benchmark_seed.py --sandbox
python3 deploy/sandbox/reference_seed.py
```

The seed commands use the operator's short-lived credentials for fixture writes and readback. The first loads two synthetic orders and their shipping zones, the second loads the sales dashboard workload, and the third verifies four reference regions against their expected documents. Each fixture database grants the runtime account `roles/datastore.viewer`.

## Release the gateway

The sandbox registry expires untagged and `verify-` builds after 30 days. It keeps at least five versions per package and protects `live`, `rollback`, `latest`, `release-`, `v0.`, `v1.` and `keep-` tags. Tag any verification image needed for deployment or recovery with a `keep-` prefix before the retention period expires.

On an existing deployment, restore the intended Terraform inputs **before planning**. Retain the invokers, `admin_members`, `portal_members`, `report_members`, `hosted_console`, registered Looker origin and deployment ID, source references and region. Environment variables last only for the current shell. Use a protected, ignored `gateway/*.auto.tfvars` file or private deployment settings for subsequent plans. Keep credential values in Secret Manager.

Build the release image from the repository Dockerfile for `linux/amd64`. Authenticate Docker to the regional registry using the operator's short-lived token. Publish the image and resolve its digest.

```bash
tag=$(git rev-parse --short=12 HEAD)
registry=$("$tf" -chdir="$stacks/sandbox" output -raw registry)
registry_host="${registry%%/*}"
gcloud auth print-access-token --account="$OPERATOR_ACCOUNT" --project="$PROJECT_ID" |
  docker login -u oauth2accesstoken --password-stdin "$registry_host"
docker buildx build --platform linux/amd64 --build-arg "REVISION=$(git rev-parse HEAD)" \
  -t "$registry/gateway:$tag" --push .
digest=$(gcloud artifacts docker images describe "$registry/gateway:$tag" \
  --project="$PROJECT_ID" --account="$OPERATOR_ACCOUNT" --format='value(image_summary.digest)')
export TF_VAR_image_uri="$registry/gateway@$digest"
```

Set `TF_VAR_invokers` to the identities that should be able to call the service. The default is empty. Project-level permissions can also grant invoke access. Cloud Run checks invoker IAM on inbound requests and sets the container's `PORT`. Each revision scales between zero and one instance. An instance handles at most four concurrent requests within its 512 MiB memory limit. Store the expected image digest and invoker list for future plans.

```bash
export TF_VAR_invokers="[\"user:$OPERATOR_ACCOUNT\"]"
"$tf" -chdir="$stacks/gateway" init -lockfile=readonly -backend-config="bucket=$bucket"
"$tf" -chdir="$stacks/gateway" plan -out=gateway.tfplan
"$tf" -chdir="$stacks/gateway" apply gateway.tfplan
"$tf" -chdir="$stacks/gateway" output -raw service_url
EXPECTED_VERSION="$(cat VERSION)" EXPECTED_REVISION="$(git rev-parse HEAD)" python3 deploy/sandbox/smoke.py
deploy/sandbox/drift
```

For the default IAM-only gateway, the smoke script checks that anonymous access fails, then uses a gcloud user identity token to verify health, build metadata, discovery, schema types, and the two ordered values. Follow the console instructions below when you enable administration. The drift check plans all three stacks using the expected region, digest, and invokers. Exit code 0 means no changes, 2 means a plan contains changes, and 1 means the check failed. For rollback, plan and apply a previously verified **compatible** digest, preserving the catalog, revocations and route boundaries. Repeat the smoke and drift checks. The public service uses `serve-reporting` so combined-only images such as v0.14 cannot start on that service. Keep the startup argument in place. Use the [isolated rehearsal](rehearsal/README.md) to practice recovery and rollback.

## Enable the administration console

Apply the managed secret's 24-hour destruction delay before rolling out the cleanup fix. The gateway checks for old versions at startup and hourly while running. After its 15-minute grace period it can retire superseded versions and reclaim verified, abandoned writes. Secret Manager disables each version before final removal. During the next day an operator can cancel scheduled destruction in Secret Manager. Restoring a version does not reactivate its retired catalog entry. Stop the affected cleanup worker before recovery and rotate through the console.

Set `admin_members` on the **gateway** stack to the Google users who need direct operator access. Use `portal_members` for named sign-in through the private portal. The operator applying this change also needs permission to create a project custom role, create a secret, and manage the secret and login service account IAM policies. Retain the intended image digest and reporting invokers. Terraform adds administrators to the service's invoker policy and provisions the following resources.

| Resource | Access |
| --- | --- |
| `mlc-admin-metadata`, a Firestore Native Standard database in the configured region | The runtime identity receives `roles/datastore.user` with a condition matching this database. Its existing read-only role on the fixture is unchanged. |
| `mlc-managed-connections`, one Secret Manager secret | A custom role bound on this secret lets the runtime add, access, list and destroy credential versions. The gateway writes the credential payload at runtime. |
| `mlc-console-login`, a separate service account | Allowlisted users receive `roles/iam.serviceAccountOpenIdTokenCreator` on this identity. The identity receives no project roles. The launcher calls the IAM Credentials API to mint the console assertion. |
| `mlc-sandbox`, the Cloud Run service | Allowlisted administrators receive `run.services.get` on this service so the launcher can discover its HTTPS URL. |

A new deployment with `admin_members` omitted uses legacy IAM-only gateway access. Once administration is enabled, `admin_members = []` keeps scoped reporting enabled and removes explicit operator grants. Users in `portal_members` retain their separate IAM path. To suspend all portal access, clear both lists, check inherited grants and disable affected workspace accounts. Removing a user from the list stops fresh assertion minting once IAM changes propagate. Previously minted assertions can last up to one hour. Review inherited IAM grants, especially project-wide service account token creator permissions, when choosing the project. [Google service account authentication roles](https://cloud.google.com/iam/docs/service-account-permissions)

```bash
export TF_VAR_admin_members="[\"user:$OPERATOR_ACCOUNT\"]"
"$tf" -chdir="$stacks/gateway" plan -out=gateway.tfplan
"$tf" -chdir="$stacks/gateway" apply gateway.tfplan
VERIFY_ADMIN=1 EXPECTED_VERSION="$(cat VERSION)" EXPECTED_REVISION="$(git rev-parse HEAD)" python3 deploy/sandbox/smoke.py
deploy/sandbox/drift
python3 deploy/sandbox/console.py
```

The direct operator launcher above works without a hosted portal. Open the single-use loopback sign-in URL printed in your terminal. It opens `/admin/` and sets an HttpOnly, SameSite=Strict cookie scoped to the session’s random `.localhost` hostname. The launcher listens on a free port on `127.0.0.1`, obtains both ID tokens from your selected account, and refreshes them in memory for the one-hour session. Keep the sign-in URL private. For browser automation, read the first stdout line (`Open <URL>`) from a subprocess pipe and navigate there directly, with URL and trace logging disabled. Stop the launcher with Ctrl+C when finished.

With administration enabled, Cloud Run invoker IAM is the first authorization check. Reporting clients also need the scoped token issued by a console administrator. Send the Cloud Run ID token in `X-Serverless-Authorization: Bearer <cloud-run-id-token>` and the reporting token in `Authorization: Bearer <reporting-token>` or `X-MLC-Token: <reporting-token>`. For administrator requests the launcher supplies `X-MLC-Admin-Assertion` with a Google-signed ID token for the login identity and this deployment's audience. [Cloud Run authentication headers](https://cloud.google.com/run/docs/authenticating/service-to-service) · [Generate an ID token](https://cloud.google.com/iam/docs/reference/credentials/rest/v1/projects.serviceAccounts/generateIdToken)

## Deploy the hosted console and Looker Studio transport

Use an image supporting the separate reporting and administration services (v0.15 or later). Setting `hosted_console = true` requires administration to be enabled. Existing connectors keep their reporting origin when you upgrade. Reopen browser sessions with the updated [launcher](../sandbox/README.md).

| Output | Service | Access |
| --- | --- | --- |
| `service_url` | `mlc-sandbox` | Private gateway. The pinned Looker connector and operator use authenticated Cloud Run requests. |
| `hosted_console_url` | `mlc-console` | Public reporting origin. The historical output name is kept for compatibility. Scoped reporting and MCP requests only. |
| `private_admin_url` | `mlc-admin` | IAM-protected login and workspace. The launcher discovers this URL for the selected project and region. |

The two proxies use separate runtime identities, `mlc-console-web` and `mlc-admin-web`. Each can invoke the private gateway. The gateway still checks the workspace session, reporting grant or MCP key.

- **Operators** in `admin_members` can invoke the gateway, request an owner ticket and reach the portal.
- **Team users** in `portal_members` can discover and invoke `mlc-admin`. An owner separately creates their workspace account. A named login records a distinct actor ID. Assign each person the minimum [workspace role](../../docs/administration.md#manage-team-roles) needed.
- **Pinned connector authors** in `report_members` may obtain the reporting service identity. This option is independent of the hosted portal.

For an initial installation, set the operator and portal grants before applying. Replace the example team principal with your own teammate's Google identity, or use `[]` for an operator-only portal. Keep existing grants on upgrades.

```bash
export TF_VAR_admin_members="[\"user:$OPERATOR_ACCOUNT\"]"
export TF_VAR_hosted_console=true
export TF_VAR_portal_members='["user:analyst@example.org"]'
export TF_VAR_report_members="[\"user:$OPERATOR_ACCOUNT\"]"
"$tf" -chdir="$stacks/gateway" plan -out=gateway.tfplan
"$tf" -chdir="$stacks/gateway" apply gateway.tfplan
"$tf" -chdir="$stacks/gateway" output -raw private_admin_url
"$tf" -chdir="$stacks/gateway" output -raw hosted_console_url
"$tf" -chdir="$stacks/gateway" output -raw reporting_service_account
"$tf" -chdir="$stacks/gateway" output -raw alert_subscription
deploy/sandbox/drift
```

Run `python3 deploy/sandbox/hosted_console.py` on the operator's computer and choose **Team members**. Issue a temporary password to each named member. Each teammate signs in to gcloud on their own computer and runs `python3 deploy/sandbox/hosted_console.py --team` with their own `OPERATOR_ACCOUNT`. Either command accepts `--print-url` to print a private, local link. Keep the process running while the browser is open.

The gateway stores workspace accounts, role changes, sessions, dataset definitions and audit history in `mlc-admin-metadata`. Managed connection credentials live in pinned Secret Manager versions. A new launcher changes the local browser address and leaves this catalog intact. The gateway enforces login and audit record expiration as it reads them. [Firestore TTL](https://cloud.google.com/firestore/docs/ttl) removes expired records later.

The administration stack provisions a scheduled, authenticated `GET /ready` every five minutes and alert delivery to the Pub/Sub subscription named by `alert_subscription`. Confirm that your incident handler receives a notification. In the portal, use **Operations** to check the catalog and **Connections → Test connection** to check a source. [Monitoring and recovery](../../docs/operations.md)

The Apps Script connector mints a Google ID token for the dedicated `mlc-reporting` identity using the report creator's Google account. Terraform grants each listed user `roles/iam.serviceAccountOpenIdTokenCreator` on that identity and grants the identity `roles/run.invoker` on the private gateway. The connector sends the sandbox project as the quota project on its IAM Credentials request. The custom project role `mlcReportingQuota` grants each reporting user the single permission `serviceusage.services.use` needed for that attribution. Reports require a separate reporting token with an explicit collection grant. Removing a creator from `report_members` prevents new identity tokens once IAM propagates. Revoke the reporting token in the admin console to stop its use on the next request. [Google IAM Credentials API](https://cloud.google.com/iam/docs/reference/credentials/rest/v1/projects.serviceAccounts/generateIdToken)

## Use existing MongoDB connections

To expose your own databases, put each complete, read-only MongoDB URI in an existing Secret Manager secret in the gateway's project. Choose a version that is enabled. Ensure the deployment operator can enable the Secret Manager API and update each secret's IAM policy. The MongoDB endpoint must accept connections from Cloud Run and the database credential must be able to discover and read the selected collections.

Save the following as `deploy/terraform/gateway/connections.auto.tfvars`, substituting your secret IDs, version numbers, and allowed namespaces. An empty `connections` map selects the default demo. A nonempty map configures exactly the named connections and grants the gateway identity accessor access to each referenced secret. Terraform and the Cloud Run service definition contain secret references. Cloud Run retrieves their values at startup. A numerical version pins the secret used by each instance. [Cloud Run secret configuration](https://cloud.google.com/run/docs/configuring/services/secrets)

```hcl
connections = {
  sales = {
    secret_id = "sales-reporting-uri"
    version   = "3"
    databases = { analytics = ["orders", "customers"] }
  }
  billing = {
    secret_id = "billing-reporting-uri"
    version   = "1"
    databases = { ledger = ["invoices"] }
  }
}
```

Apply the gateway stack with the expected image and invokers as in the release steps. For secret rotation, update the version and apply a new revision. The fixture smoke script checks the default demo only. For the example above, verify discovery and run a one-row report as an authorized invoker.

```bash
gcloud run services proxy mlc-sandbox --project="$PROJECT_ID" --account="$OPERATOR_ACCOUNT" \
  --region="$TF_VAR_region" --port=8085
```

For an IAM-only deployment, use a second terminal to check that the connection IDs are `billing` and `sales`, the sales database is `analytics`, and the collection list matches its allowlist.

```bash
base=http://127.0.0.1:8085/api/v1
curl -fsS "$base/connections"
curl -fsS "$base/connections/sales/databases"
curl -fsS "$base/collections?connectionId=sales&database=analytics"
curl -fsS "$base/query" -H 'Content-Type: application/json' \
  -d '{"connectionId":"sales","database":"analytics","collection":"orders","pipeline":[{"$limit":1}],"fields":["_id"]}'
```

Run `deploy/sandbox/drift` with the same image, invokers and connection tfvars to verify the deployment. To test the Terraform configuration locally with the Terraform version pinned in CI (1.17.2), initialize the gateway with `-backend=false` and run `terraform -chdir=deploy/terraform/gateway test -test-directory=plan-tests`. These tests use a mocked provider and remote state. Run `python3 -B deploy/sandbox/console_test.py` for the loopback session and request checks.

Both databases, the managed credential secret and the Cloud Run service have deletion protection. The bucket also has Terraform destruction protection. The database, image storage, state object versions, and requests can incur charges while the sandbox exists.

## Configure the workspace handoff

Deploy the generic Apps Script package with the exact `hosted_console_url` public reporting origin registered. Use an HTTPS origin without a trailing slash. Supply both values alongside the existing gateway stack variables when applying Terraform and checking drift.

```hcl
looker_handoff = {
  connector_id   = "your-apps-script-deployment-id"
  gateway_origin = "https://reports.example.org"
}
```

The public reporting service forwards requests to the private gateway with its service identity. Report authors need a scoped reporting key and a registered gateway URL. Owners initialize their first named account with the [administration guide](../../docs/administration.md). [Generic connector packaging](../../docs/looker-studio.md#use-a-gateway-url-and-reporting-key)

The foundation stack creates an ascending MongoDB-compatible index on `orders.amount` for the [Explain example](../../docs/query.md#join-two-collections-and-inspect-an-execution-plan).

For MongoDB deployments that share a cluster, list both databases on the same connection. For providers that assign a separate hostname per database, a deployment-managed connection in `GATEWAY_CONNECTIONS` can set `databaseURIEnvs` to a map from authorized database names to URI environment variable names. Unmapped databases use the connection’s original `uriEnv`. URI values come from the deployment configuration. Rotating a bound endpoint invalidates that connection’s existing grants. The two endpoints must be in the same data trust boundary because bounded reference documents flow into the base aggregation. The sandbox `sales-lab` connection demonstrates this setup.
