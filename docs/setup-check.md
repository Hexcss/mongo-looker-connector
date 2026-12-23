# First chart from a published dataset

Use a private test report and a dedicated Google test account. The generic connector keeps one key per Google user and gateway. Replacing it can affect existing data sources. See [key rotation](looker-studio.md#replace-a-shared-key) before using a shared account.

The chart uses two [synthetic orders](../tests/providers/seed.js). A regular standalone install starts empty. The optional installer demo uses different data. If the sandbox already has the larger November sales dataset, you can [check that installation directly](#check-the-seeded-sandbox).

## Choose a test installation

### Standalone with a disposable TLS source

Use the checkout matching the verified Linux/amd64 release archive and its adjacent `SHA256SUMS`. Install the [standalone prerequisites](../deploy/selfhost/README.md#install-a-release) plus OpenSSL and Python 3.11+. From the repository root, run this in a private terminal on the Docker host.

```sh
archive="$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz"
python3 -B tests/providers/check.py first-chart "$archive" --interactive
```

The helper starts a fresh, disposable workspace and an independent TLS MongoDB source on a private Docker network. It creates a read-only source user and prints paths to the private files. It leaves existing installations alone. Keep this terminal open while you work.

1. Open the printed private console URL locally. Sign in as `owner@example.invalid` with the initial password from the indicated file. Choose a new password. Under **Connections**, add `demo`. Paste the contents of the reader URI file and allow only database `sales`, collection `orders`. Test the connection.
2. Configure a test hostname with a valid HTTPS certificate. Follow the [reporting-only proxy guide](../deploy/selfhost/README.md#publish-to-looker-studio), replacing its default port with the **printed reporting port**. Keep the console and the gateway private. Verify the public endpoint checks in that guide.
3. Use a second terminal in the checkout for the remaining commands. Keep the printed state directory for connector registration. When finished, revoke the temporary reporting key and remove the HTTPS forwarding rule **before** pressing Enter in the first terminal. The helper stops the stack and removes the private files and disposable data. Verify forwarding and cleanup separately after an interruption.

For an automated check, omit `--interactive`. The same fixture runs on loopback with a test deployment ID. The helper publishes the dataset, checks the handoff, reads totals of 59 and 42 through the reporting proxy, checks admin denial, revokes the key and removes the installation. Verify public TLS, Google consent and chart rendering separately.

### Independent Google Cloud installation

Ask the database operator to provision an isolated, empty TLS MongoDB test source reachable from the test gateway. Run the [provider fixture](../tests/providers/seed.js) once on that disposable source. In the same authenticated mongosh script, prepend `const sales = db.getSiblingDB("sales");` to the fixture. The operator owns the setup credentials. Never seed a live source.

Give the gateway a separate read-only identity for the orders and store its URI in Secret Manager. In the [independent Terraform root](../deploy/terraform/production/README.md), configure connection `demo` with the pinned secret version and `databases = { sales = ["orders"] }`. Test the connection after signing in through IAP.

### Existing sandbox

Use the [private launcher](../deploy/sandbox/README.md). Select the existing `demo` connection and the `mlc-sandbox` database. It already contains the two orders. Keep the existing connector deployment ID for a shared sandbox.

## Package and deploy

1. Get the public HTTPS origin from the operator's installation settings. Use Terraform's `hosted_console_url` in the sandbox or `reporting_origin` in [production](../deploy/terraform/production/README.md). The private admin service and the local launcher's browser address serve a different purpose.
2. From the repository root, replace the example origin. The unauthenticated request should return **401**. Stop on a redirect, certificate error or unexpected status and confirm the reporting origin.

   ```sh
   umask 077
   work=$(mktemp -d)
   origin=https://reports.example.org
   curl -sS -o /dev/null -w '%{http_code}\n' "$origin/api/v1/connections"
   python3 connector/package.py --gateway-origin "$origin" --output "$work/generic"
   ```

3. Create a standalone Apps Script project. In **Project Settings**, show the manifest file. Copy `Code.gs`, `Installation.gs` and `appsscript.json` from the generated directory. Configure OAuth consent for the intended audience. Give the test user view access to the script and include that user in the OAuth test audience if applicable.
4. Choose **Deploy → New deployment** and select the Data Studio community connector. Copy the **Deployment ID** from the versioned deployment. The editor URL contains a different identifier. Save the expected ID independently of any link you want to test.

   ```sh
   export EXPECTED_CONNECTOR_ID='replace-with-generic-deployment-id'
   ```

5. Apply the same origin and ID through [sandbox Terraform](../deploy/terraform/README.md#configure-the-workspace-handoff) or the production root's `connector_id`. For the disposable standalone installation, replace the path below with the printed state directory. Use a separate deployment for the [private IAM connector](looker-studio.md#install-the-connector), which asks only for a key.

   ```sh
   state='/replace/with/printed/state/directory'
   MLC_LOOKER_CONNECTOR_ID="$EXPECTED_CONNECTOR_ID" MLC_LOOKER_GATEWAY_ORIGIN="$origin" \
     python3 -B deploy/selfhost/init.py up --state-dir "$state"
   ```

## Publish and check the handoff

In the [admin console](administration.md), open **Pipeline workspace**. Select **demo → sales → orders** for a fresh test installation or **demo → mlc-sandbox → orders** for the existing sandbox. Run this preview.

```json
[
  {"$project": {"_id": 1, "amount": 1, "orderedAt": 1}},
  {"$sort": {"_id": 1}}
]
```

Expect `order-001` with 42 and `order-002` with 17. Choose **Open in Looker Studio**, use `setup-orders` as the dataset ID and select **Save and open**. An owner can issue a short-lived reporting key under **Access tokens** with a dataset grant for `setup-orders` and the three projected fields. Include the date field even if the chart only shows amounts.

Save the original [Google direct link](https://developers.google.com/data-studio/connector/direct-links) before redirects. In the console tab, open the browser's Network panel and reopen the saved dataset from **Datasets**. Copy just the decoded `url` string from the response to `GET /api/v1/admin/workspace/looker/setup-orders` into `$work/handoff.url` as a single line. Avoid exporting the network log or copying session headers.

Run this in the same terminal on Linux or macOS with Python 3.10 or later. Paste the reporting key only at the hidden prompt. Keep the temporary directory private and outside the checkout.

```sh
python3 -c 'from getpass import getpass
import sys
with open(sys.argv[1], "x") as f:
    f.write(getpass("Reporting key: "))' "$work/key"

python3 -B deploy/sandbox/setup_check.py \
  --origin "$origin" --package "$work/generic" --link-file "$work/handoff.url" \
  --key-file "$work/key" --fixture-orders
```

The check compares the link with the expected deployment, origin and dataset. It checks the local single-origin package's source, authentication mode, scopes and URL allowlist before reading the private key file. It contacts only the operator-supplied origin. The `--fixture-orders` option verifies discovery, schema and the exact ordered IDs, amounts and UTC timestamps for both chart date ranges. For your own data, replace it with `--dataset DATASET_ID` and one `--field name:TYPE` per required field to check discovery and schema only. A missing dataset grant requires access to the published dataset itself. A missing field grant requires checking the published schema and the token's field list.

## Authorize and render

1. Open the checked link. Confirm the expected Google account and connector, then authorize the external request permission. If the generic connector unexpectedly requests IAM access, stop and check the deployment ID.
2. Enter the public origin in **Path** and the reporting key in **Key**. If Google clears the selection after first authorization, reopen the link from **Datasets**. Confirm **Published datasets → setup-orders** and select `orderedAt` as the date field.
3. Click **Connect**. Confirm the three field names and types, then choose **Create report**. Add a table with dimension `_id` and metric `SUM(amount)`, plus a scorecard with the same metric. Set the date range dimension to `orderedAt`.
4. Set November 1–2, 2026. Expect two rows and **59**. Narrow the date range to November 1 and expect just `order-001` and **42**. With viewer credentials, repeat under each authorized test identity.

## Check the seeded sandbox

With the [November sales dataset](looker-studio.md#sandbox-sales-data-source) already published, use a signed-in operator with sandbox admin and reporting permissions. Set `EXPECTED_CONNECTOR_ID` from **Manage deployments** as above.

```sh
PROJECT_ID=your-sandbox OPERATOR_ACCOUNT=your-operator TF_VAR_region=europe-west1 \
  python3 -B deploy/sandbox/setup_check.py --sandbox
```

This mode fetches the workspace link and builds both packages locally. To inspect the exact files prepared for deployment, pass `--package "$work/generic" --pinned-package "$work/pinned"` instead. To check a separately supplied private connector link, set `EXPECTED_PINNED_CONNECTOR_ID` independently and pass `--pinned-link-file "$work/pinned.url"`. The file must contain the plain Google data-source creation URL with only `connectorId`.

The probe issues a ten-minute key limited to the six sales fields. It compares public and private schemas, checks all sales buckets and field batches through public reporting, verifies a denied field, revokes the key and checks for **401**. A failed query also triggers revocation. After an interrupted run, check for remaining `setup-check-` tokens in **Access tokens**.

| Selection | Rows | Orders | Revenue |
| --- | ---: | ---: | ---: |
| November 2026 | 360 | 10,000 | €1,524,015.36 |
| North, web, November 1–15 | 15 | 408 | €62,215.17 |

## Verify upgrades

In Apps Script, use **Deploy → Manage deployments → Edit → New version → Deploy** to preserve the [versioned deployment ID](https://developers.google.com/apps-script/concepts/deployments). Repeat the setup check and open an existing report. Refresh report data, change a filter, confirm the totals and check for a successful fresh gateway request. Refresh data source fields for added or removed columns. Reconnect for type or aggregation changes after reviewing the impact on charts. [Google's field refresh guidance](https://docs.cloud.google.com/data-studio/refresh-data-source-fields)

The CLI checks local artifacts and gateway responses. Confirm the deployed Apps Script version, Google consent and chart rendering separately. When finished, revoke the temporary test key and remove the private files.
