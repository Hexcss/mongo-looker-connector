# First chart from a published dataset

Use a private test report and a dedicated Google test account. The generic connector keeps one key per Google user and gateway. Replacing it can affect existing data sources. See [key rotation](looker-studio.md#replace-a-shared-key) before using a shared account.

The steps below use one public reporting origin and the sandbox's two synthetic orders. If the sandbox already has the November sales dataset, you can [check the installation directly](#check-the-seeded-sandbox).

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

5. Apply the same origin and ID through [sandbox Terraform](../deploy/terraform/README.md#configure-the-workspace-handoff), the production root's `connector_id`, or the [standalone installer](../deploy/selfhost/README.md#publish-to-looker-studio). Use a separate deployment for the [private IAM connector](looker-studio.md#install-the-connector), which asks only for a key.

## Publish and check the handoff

In the [admin console](administration.md), open **Pipeline workspace** and select **demo → mlc-sandbox → orders**. Run this preview.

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
  --key-file "$work/key" --dataset setup-orders \
  --field _id:TEXT --field amount:NUMBER --field orderedAt:YEAR_MONTH_DAY_SECOND
```

The check compares the link with the expected deployment, origin and dataset. It checks the local single-origin package's source, authentication mode, scopes and URL allowlist before reading the private key file. It contacts only the operator-supplied origin for discovery and schema. A missing dataset grant requires access to the published dataset itself. A missing field grant requires checking the published schema and the token's field list.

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
