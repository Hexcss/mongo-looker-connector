# Open the sandbox workspace

The sandbox keeps reporting and administration on different Cloud Run services. Use this launcher on the **computer running your browser**. You need Python 3, the repository checkout and a signed-in gcloud account with access to the private portal.

## Sign in

From the repository root, set these values in Bash or zsh. Use your own Google Cloud account for `OPERATOR_ACCOUNT`, including for a named team login.

```sh
export PROJECT_ID='mongo-looker-connector'
export OPERATOR_ACCOUNT='your-google-account@example.org'
export TF_VAR_region='europe-west1'
```

Choose one command and leave it running.

| Your access | Command |
| --- | --- |
| Named workspace member | `python3 deploy/sandbox/hosted_console.py --team` |
| Deployment operator | `python3 deploy/sandbox/hosted_console.py` |

The team command opens the workspace sign-in page. Use the email and temporary password from **Team members**. Choose a new password in **My account**, then sign in again. Google Cloud IAM checks who may reach the portal. The named workspace account determines your role and identifies your changes in the audit history.

The operator command opens an owner session using a one-use ticket valid for up to five minutes. Use this for [initial setup and owner recovery](../../docs/administration.md#initialize-the-sandbox-owner). Routine changes are easier to trace from a named account.

If the browser does not open automatically, add `--print-url` to either command. Open the complete printed URL once on the same machine. The random `.localhost` address only works while the launcher is running. Running this command in Cloud Shell creates a listener on the remote machine. Keep the link private and out of logs, chat and bookmarks. Sign out from **My account** and stop the launcher with Ctrl+C. Start a fresh launcher after an hour or if the link has already been used.

## Grant and remove access

1. A deployment operator applies the [gateway Terraform stack](../terraform/README.md#deploy-the-hosted-console-and-looker-studio-transport) with `hosted_console = true`. Put each teammate's Google principal in `portal_members`, for example `["user:analyst@example.org"]`. Keep `admin_members` for operators who can obtain owner access directly. Operators already have portal access.
2. On a new deployment, the operator chooses **Team members → Create primary owner**. A workspace owner adds each named account with **Add member**, selects [Owner, Editor or Viewer](../../docs/administration.md#manage-team-roles), and sends the temporary password privately. Giving someone portal access alone creates no account.
3. For offboarding, disable the workspace account and remove its Google principal from the applicable Terraform grants. Review inherited access and revoke any reporting or MCP keys the person held separately. Check that the old session and keys fail.

## Choose the right endpoint

| Sandbox Terraform output | Cloud Run service | Use |
| --- | --- | --- |
| `hosted_console_url` | `mlc-console` | Public reporting origin for the generic Looker Studio connector and scoped `/mcp` clients. The historical output name preserves existing installs. |
| `private_admin_url` | `mlc-admin` | IAM-protected sign-in and administration. The hosted launcher discovers this service and supplies a Google ID token. |
| `service_url` | `mlc-sandbox` | Private gateway for authenticated checks, the pinned connector and the direct operator launcher. |

A 404 at the public origin's root or `/admin/` is expected. A 403 when browsing the private service URL directly can mean the request lacks Cloud Run credentials. Use the launcher. If access still fails, verify the project, region, account, Terraform grants and local browser hostname. Preserve the request ID for [diagnostics](../../docs/diagnostics.md).

## Check a deployment

As an owner, open **Operations** and choose **Check again** to read the catalog. In **Connections**, select **demo** and choose **Test connection**. These checks are independent. Next, preview `demo / mlc-sandbox / orders` with `[{"$sort":{"amount":-1}},{"$limit":1}]`. Expect `order-001` with amount `42`.

The [hosted browser test](../../frontend/README.md#verify-the-hosted-join-editor) checks sign-in, the private portal, the public route boundary and the seeded data. The [operations guide](../../docs/operations.md) covers monitoring and recovery. Use the [isolated rehearsal](../terraform/rehearsal/README.md) for fault injection and rollback.

For a separate production deployment, follow [Production on Google Cloud](../terraform/production/README.md). Its browser entry point is `admin_origin` behind Identity-Aware Proxy.
