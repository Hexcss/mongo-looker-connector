# Administration console

Choose the sign-in path for your installation. The gateway checks your current workspace role on each administrative request.

| Installation | How to reach the sign-in page |
| --- | --- |
| [Sandbox on Google Cloud](../deploy/sandbox/README.md) | Run the private IAM launcher on the same machine as your browser. |
| [Production on Google Cloud](../deploy/terraform/production/README.md) | Open `admin_origin`, pass the Google Identity-Aware Proxy check, then use your workspace account. |
| [Standalone](../deploy/selfhost/README.md) | Use the private console on localhost (default port 8093) or an SSH tunnel. The reporting address cannot sign you in. |

## Sign in to the hosted console

For a sandbox team login, ask the deployment operator to add your Google account to `portal_members` in Terraform and a workspace owner to create a named account. Sign in to gcloud locally. From the repository root, run the following command using your Google account, even if your workspace role is Viewer.

```sh
PROJECT_ID=your-project-id OPERATOR_ACCOUNT=your-google-account \
  python3 deploy/sandbox/hosted_console.py --team
```

Keep the launcher running. To open the browser yourself, append `--print-url` and use the single-use address on the same computer. The public `hosted_console_url` now serves reporting and MCP. The launcher discovers `private_admin_url` and authenticates to Cloud Run on your behalf. [Launcher guide and troubleshooting](../deploy/sandbox/README.md)

Enter the workspace email and password supplied by your owner. New accounts must replace their temporary password in **My account**, then sign in again. Console passwords are 12–72 bytes. Sessions last up to an hour. Changing a password or role, resetting a password or disabling the account invalidates its active sessions on the next request.

The console limits rejected sign-in submissions per client address. The gateway also limits credential failures per normalized email and runs up to four password checks concurrently per instance. Successful sign-ins and temporary service errors release their reservations. A busy client receives HTTP 429 with a `Retry-After` delay.

### Navigate the workspace

On a phone, use **Open menu** in the top left. On desktop, select **Collapse sidebar** to give the editor more room. Choose your account at the bottom of the navigation to manage your password or sign out. The language selector in the header changes the interface between English and Spanish while keeping the current pipeline intact.

Choose a connection, database and collection in **Pipeline workspace**. The first preview shows a sample of the collection. Open **Stage builder** to add a stage, or type the pipeline directly. You can collapse the builder without losing the values you entered. The read-only indicator refers to database access. You can edit the pipeline.

Use **Run preview**, Ctrl+Enter or ⌘+Enter, then switch between **Rows** and **Fields**. Editing the pipeline clears the previous output until you run a new preview. **Recent agent drafts** opens the review list beside the workspace title.

### Initialize the sandbox owner

A sandbox operator listed in `admin_members` can create the primary owner once. Use the operator's email as the initial sign-in, or add `--email` to assign another address.

```sh
PROJECT_ID=your-project-id OPERATOR_ACCOUNT=your-account python3 deploy/sandbox/bootstrap_owner.py
```

The command saves the temporary password in a new, owner-readable file at `~/.local/state/mongo-looker-connector/PROJECT_ID/owner-password`. Choose another destination with `--password-file`. A second run preserves the existing account and password. After choosing a personal password, remove the temporary password file.

On a standalone installation, use the [host-only owner recovery command](../deploy/selfhost/README.md#recover-the-primary-owner). For a [production Cloud owner reset](../deploy/terraform/production/README.md), use the temporary operator and close both grants immediately afterward. For sandbox recovery or setup from a browser, launch an operator session from the checkout.

```sh
PROJECT_ID=your-project-id OPERATOR_ACCOUNT=your-account python3 deploy/sandbox/hosted_console.py
```

The operator launcher requests a ticket valid for up to five minutes. Start a fresh launcher if it expires. The gateway stores hashes of tickets and session identifiers. A fresh launcher preserves named accounts, published datasets, access grants and audit history. Save your work before ending a session. Unsaved editor text lives in the page. Open **Team members** to create the primary owner or reset a named account. Only an authenticated operator can reset the primary owner through this screen. Use `--team` for subsequent named sign-ins, including when the same person is also the deployment operator.

### Manage team roles

| Role | Console access |
| --- | --- |
| Owner | Manage connections, team membership, reporting and MCP keys, datasets, readiness checks and audit retention. |
| Editor | Browse configured source namespaces, build and preview pipelines, publish and update datasets, and open them in Looker Studio. |
| Viewer | Browse published dataset IDs and open their Looker Studio setup links. |

Temporary passwords expire 24 hours after issuance, including bootstrap and recovery. Signing in does not extend the deadline. After upgrading, replace unused temporary passwords issued by an older version. Owners can issue a fresh password for an enabled member. For a primary owner, use the operator session or [standalone recovery](../deploy/selfhost/README.md#recover-the-primary-owner).

A teammate may have changed a member while you had their details open. If an edit or password reset conflicts, reload Team members and review the current role and status before trying again.

In **Team members**, choose **Add member**, enter an email and select a role. Share the generated temporary password privately. To revoke console access, disable the member and remove their portal IAM grants. Review operator permissions separately. An operator can still enter as owner while authorized to mint a new ticket. The primary owner always retains the owner role. For reports in Looker Studio, each reporting token separately determines which sources and fields the connector can read.

## Check the catalog and audit history

**Operations** is available to owners. **Check again** tests access to the configuration catalog. Source outages are isolated from this check. Under **Connections**, select a saved connection and choose **Test connection**. The gateway attempts a read from one allowed collection in each configured database with a five-second total budget. An empty result can pass. Verify the actual collection and pipeline with a preview before relying on the report. If a probe fails, keep the [request ID](diagnostics.md).

**Audit history** shows up to 100 recent events, newest first. Search by action, outcome or ID. Use **Details** to inspect the actor, resource, revision and request ID. Operator sessions share the actor `operator`. Named logins and MCP keys have individual IDs. **Edit retention** sets 1–365 days for future events. The default is 90 days. Existing events keep their original expiration. [Audit storage and recovery](audit.md)

## Open the console through loopback

For direct operator access to the sandbox gateway, including deployments without a hosted portal, sign in to gcloud with an account listed in `admin_members`. From a checkout of the release, run the launcher and open the single-use address it prints.

```sh
export PROJECT_ID='your-project-id'
export OPERATOR_ACCOUNT='your-allowlisted-account'
python3 deploy/sandbox/console.py
```

Keep the launcher running while you work. It binds to loopback, exchanges the initial link for an HTTP-only cookie scoped to a random `.localhost` hostname, and attaches Google credentials server-side. The session lasts one hour. Restart the launcher for a new session. See the [Terraform guide](../deploy/terraform/README.md) to configure the allowlist.

## Manage a connection

Open **Connections** and add a stable connection ID, a read-only MongoDB URI, and the databases and collections to expose. Use TLS for managed connections. The gateway accepts MongoDB SRV connections, SCRAM over TLS, and the Firestore Enterprise workload OIDC connection form. Network routes and database permissions must already allow the gateway to reach the source.

The saved URI never returns to the browser. During an edit, leave the URI blank to keep it. Supplying a replacement invalidates existing token grants for that connection. Review and [republish affected datasets](datasets.md#edit-republish-and-revoke) before issuing replacement grants. A concurrent edit returns a conflict so you can refresh before applying changes. Connections provisioned through environment variables or Terraform are visible in the console and edited at their provisioning source.

Choose **Review changes** before saving a connection. The preview lists affected datasets and joined collections, including cross-database references. Removing a collection can interrupt access to an entire dataset. Restoring it to the same connection can restore access. A replacement URI changes the source identity even when the allowlist stays the same. The preview uses a flag for this change and never needs the new URI. Cancel to leave the catalog unchanged.

The [standalone installer](../deploy/selfhost/README.md#storage-and-recovery) encrypts managed connection URIs in the MongoDB catalog with a key kept on the host. The Google Cloud stack stores configuration in Firestore Native and credentials in pinned Secret Manager versions. On Google Cloud, the old secret version has a 15-minute grace period for in-flight reads. A background task retires superseded versions while the gateway runs. Scaling to zero can delay cleanup.

## Preview a query

Choose a connection, database and collection in **Pipeline workspace**. Enter an aggregation pipeline as a JSON array and choose **Run preview**. The gateway checks each stage before execution and returns up to 50 rows with inferred field types. Choose **Explain** to inspect the execution statistics available from this source. [Supported operators and BSON conversions](query.md)

## Publish a managed dataset

In **Datasets**, choose **Publish dataset**. Give the dataset a stable ID and select its source connection, database, and collection. Enter the saved pipeline as a JSON array. Use `[]` to report directly on the source documents. Under **Published schema**, add each output field in display order and choose its type. Reports use this schema even when the query returns zero rows.

Choose **Validate report** to run the [publication check](datasets.md#validate-a-publication). Review added, removed and retyped fields, affected dependencies and the grants that will stop working. Owners can distinguish keys with the same label by ID. Editors can review the schema and sources. Only owners see grant details. **Partial access** means some grants will still work after the change. Review direct collection access separately because it can expose unpublished fields.

The preview reflects the gateway catalog at the time of review. It includes unexpired, unrevoked MCP grants even if the workspace has paused MCP. It cannot enumerate Looker Studio reports, users of a copied key or exported data. Check those dependencies with report owners before proceeding.

For the sandbox orders fixture, select `demo / mlc-sandbox / orders`, use `[{"$sort":{"amount":-1}}]`, and publish `_id` as `TEXT` and `amount` as `NUMBER`. Open **Preview rows**, enter `{"amount":42}` under **Equality filters**, and run the dataset preview to see `order-001`. Leave the filter empty for an unfiltered preview.

A reporting token with a dataset grant sees the dataset ID under the `@datasets` connection and `published` database. Editing and republishing the definition invalidates earlier grants for that dataset. Issue replacement grants and update the reporting client. Deleting the dataset immediately removes access to it.

## Issue and revoke reporting tokens

In **Access tokens**, give the token a label and check the published fields its reports need under **Dataset field access**. To grant direct collection access, select a collection under **Source collection access**. That grant exposes every field the collection can return, even if a dataset grant on the same token restricts its published fields. Copy the secret when it is issued. The gateway persists its hash and verifies the token and current grants on each reporting request. Revocation takes effect on the next request, including on another gateway instance. Recreating a managed connection with a previously used ID does not revive old grants.

Both reporting and MCP keys use the source or dataset version shown when you reviewed access. If the definition changes, refresh the page, review the new pipeline, collections and fields, and select the intended grants again. An MCP key can be active with **Partial access** or entirely **Stale** grants. Check both the credential and its grants before sharing.

Choose **Set expiration** to issue a dated key. The console displays dates in local time and flags active reporting tokens within seven days of expiration. Existing undated keys keep working. Choose **Edit expiration** to schedule their retirement without changing a key. An active deadline can move to another future time. It cannot be cleared. Expired and revoked keys require fresh issuance.

In an admin-enabled private deployment, a reporting client needs **both** a Cloud Run invoker identity and a scoped reporting token. Send the Google ID token in `X-Serverless-Authorization` and the reporting credential in `Authorization`. Supply both through your client’s secret store. This example expects the two credentials to be available in the calling shell.

```sh
curl --fail-with-body \
  --header "X-Serverless-Authorization: Bearer ${CLOUD_RUN_ID_TOKEN}" \
  --header "Authorization: Bearer ${REPORTING_TOKEN}" \
  "${GATEWAY_URL}/api/v1/connections"
```

On the private gateway, an IAM invoker can check health, readiness and version without a workspace credential. Reporting endpoints require an administrator assertion or a valid reporting token. A token cannot access administration endpoints. Deployments that omit the administration configuration keep the v0.1 reporting interface.

## Rotate a reporting token

1. Under **Access tokens**, locate the current key by label and ID. Identify all data sources and clients that share it. Include date controls, filter-only fields and joins when checking the required access.
2. Select **Rotate**. Use a distinct replacement label. The original expiration carries over unless you choose a new one. Set a future deadline that leaves time to verify the replacement.
3. Review any stale grants against the current saved pipeline and field types. These grants start unchecked. Select the previously granted fields you still need and approve the selection. New fields require separate issuance. If a source credential changed, review and republish dependent datasets first.
4. Choose **Create replacement**. Save the secret immediately in your client’s credential store. The original key retains its remaining access. Rotation cannot revive a stale grant on the original.
5. [Verify the replacement in Looker Studio](looker-studio.md#replace-a-shared-key) and every other client. If a check fails, keep the original while diagnosing the failure. It can still serve unchanged grants until its deadline or revocation.
6. Revoke the original after verification. The console asks for confirmation when an active replacement exists. For an exposed key, revoke immediately. The revocation API remains available independently of rotation.

## HTTP operations

All admin API routes use `/api/v1/admin`. For writes and preview, send JSON and the header `X-MLC-Request: console`.

| Method | Path | Request or result |
| --- | --- | --- |
| GET | `/readiness` | Owner only. Check the configuration catalog without testing sources. |
| POST | `/connections/{id}/test` | Owner only. Supply `{}` to test the saved source. Returns the number of databases checked on success. |
| GET | `/audit` | Owner only. Read up to 100 recent events and `retentionDays`. |
| PUT | `/audit` | Owner only. Supply `{"retentionDays":90}` to set retention for future events. |
| GET | `/me` | Current role, account email, operator flag and password-change requirement |
| POST | `/bootstrap-owner` | Operator only. Supply `email` to initialize the primary owner and receive its temporary password. |
| GET | `/users` | List team members and their roles and status |
| POST | `/users` | Create a member with `email` and `role`; returns `user` and `temporaryPassword` |
| PUT | `/users/{id}` | Supply `role`, `disabled` and the reviewed member `revision`. Requires an owner. |
| POST | `/users/{id}/reset-password` | Supply the reviewed member `revision` to issue a temporary replacement |
| POST | `/password` | Supply `currentPassword` and `newPassword` for your own account |
| GET | `/connections` | List IDs, namespaces, management source, and revision |
| POST | `/connections` | Create with `id`, `databases`, and `uri` |
| PUT | `/connections/{id}` | Supply the current `revision`, updated `databases`, and optionally a replacement `uri` |
| DELETE | `/connections/{id}` | Supply the current `revision` |
| POST | `/impact` | [Preview a connection or dataset change](api.md#preview-a-change) without writing |
| POST | `/datasets/validate` | [Test a publication](api.md#test-a-publication) and return validation information without rows |
| GET | `/datasets` | List datasets with source, saved pipeline, ordered fields and revision |
| POST | `/datasets` | Publish with `id`, `connectionId`, `database`, `collection`, `pipeline`, and an ordered array of `fields` with `name` and `type` |
| PUT | `/datasets/{id}` | Replace the source, pipeline and schema with the current `revision` |
| DELETE | `/datasets/{id}` | Supply the current `revision` |
| POST | `/preview` | Use the [query request](api.md) with optional output fields |
| GET | `/tokens` | List grants, optional `expiresAt`, `replaces`, `staleGrants`, `approval` and revocation status |
| POST | `/tokens` | Supply a `label`, `grants` and optional future `expiresAt`. Include the reviewed `grantRevision` from the owner’s connection or dataset inventory in each grant. Dataset grants take `datasetId` and explicit `fields`. Collection grants take `connectionId`, `database` and `collection`. The response includes the one-time secret. |
| PUT | `/tokens/{id}` | Supply a future RFC 3339 `expiresAt` for an active reporting token |
| POST | `/tokens/{id}/rotate` | [Create a replacement](api.md#rotate-reporting-credentials) and return its secret once |
| DELETE | `/tokens/{id}` | Revoke the token |

The synthetic [sandbox verification](../deploy/sandbox/smoke.py) covers creation, two kinds of edits, preview, issuance, use, rejection outside scope, revocation, and deletion. Run it with `VERIFY_ADMIN=1` on the default sandbox fixture.

To exercise dataset publishing in the hosted console, set `PROJECT_ID`, `OPERATOR_ACCOUNT`, and `HOSTED_CONSOLE_URL` (the public reporting origin), then run `MLC_SMOKE_DATASETS=1 node --dns-result-order=ipv4first frontend/tests/hosted-smoke.js`. It publishes a temporary dataset, checks filtered rows and a field-scoped grant, revokes its token, and deletes the dataset.

## Interface language

Use the language selector on the sign-in page or in the console header to switch between English and Spanish. The initial setting follows the browser. The console saves the language selection for the current browser origin. A fresh sandbox launcher uses a new hostname, so the browser language applies again. Switching in the editor preserves the current pipeline and its MongoDB field names.

The **Filter documents** stage accepts equality and inequality predicates. Numeric fields also offer greater-than and less-than comparisons, including inclusive bounds. Edit the JSON to combine predicates with `$and`, `$or`, `$in` and other supported MongoDB operators. [Query reference](query.md)

## Manage MCP clients

Owners manage the gateway switch, key expirations, revocation and individual publishing permissions under **Administration → MCP access**. Editors can review saved agent drafts in the pipeline workspace. [Issue a key and connect a client](mcp.md)
