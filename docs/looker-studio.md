# Connect Looker Studio to MongoDB

Use **MongoDB Reporting** to build a chart from a collection, a custom aggregation, or a dataset prepared by your administrator. The connector shows the sources available to your reporting token. Setup labels follow your Looker Studio language for English and Spanish.

## Use a gateway URL and reporting key

The [gateway registry](https://mongo.hexcss.com/register) is open. An administrator can [register the reporting origin](connector-review.md#register-a-gateway) for publisher review. Until the shared connector is deployed with that origin, use the existing private deployment or package your own copy as described below. Keep all keys out of the website.

In the [administration console](administration.md#sign-in-to-the-hosted-console), open **Pipeline workspace**, select a collection and build the aggregation. **Run preview** shows rows and inferred field types. Choose **Open in Looker Studio**, give the dataset a unique ID and select **Save and open**. The link carries the dataset ID and gateway origin. Its pipeline stays in the gateway.

An owner issues a reporting key for the saved dataset and selects the fields the key can read. In the generic connector's Google authorization form, enter the public HTTPS gateway origin in **Path** and the reporting token in **Key**. After first-time authorization, reopen the saved link from **Datasets** to restore Google's preselected configuration. A data source stays bound to its selected gateway. [Google’s direct-link guide](https://developers.google.com/data-studio/connector/direct-links)

Use the same reporting origin for the connector manifest, **Path** and the gateway handoff. In the sandbox this is the Terraform output `hosted_console_url` (`mlc-console`), preserved for existing reports. In production use `reporting_origin`. Leave the private portal URL and the launcher's temporary `.localhost` address out of the connector.

To package the generic connector for one or more installations, register their public origins when building its Apps Script manifest.

```sh
python3 connector/package.py \
  --gateway-origin https://reports.example.org \
  --gateway-origin https://reports.example.net \
  --output /tmp/mongo-reporting-connector
```

Deploy the three generated files as a versioned Community Connector. Set the resulting deployment ID and the matching origin on each gateway using the sandbox Terraform `looker_handoff` variable or the self-host installer. The [production root](../deploy/terraform/production/README.md) uses `connector_id` and derives the reporting origin. An additional origin requires publishing an updated Apps Script version. Google requires URL prefixes on versioned deployments. The generic package requests the external-request scope and sends only the selected origin's reporting key. [Google’s allowlist reference](https://developers.google.com/apps-script/manifest/allowlist-url)

## Sign in with a reporting token

1. Ask your gateway administrator for the connector link and a reporting token for the data you need. Administrators issue these under **Access tokens** in the [administration console](administration.md).
2. Open the connector link and authorize the Google account your organization uses for reporting. If you have several accounts, use a [single-account session](#google-consent-popup).
3. Paste the reporting token into **Key** (**Clave** in Spanish) and submit. On the setup screen, select a published dataset or a MongoDB connection.

## Google consent popup

[Apps Script does not support multiple signed-in accounts](https://developers.google.com/apps-script/guides/support/troubleshooting#issues-multiple). Open the original connector link in a fresh private window and sign in only with the reporting account. Use the link from your administrator or **Copy connector link** when the shared connector is listed. For a saved dataset, choose **Open in Looker Studio** once in **Datasets**, then copy the link from the same workspace control to retain your selection.

If Google says it cannot open the file after **Continue**, close just the popup. Check the account and authorization status in the original data source. **Authorized** means Google granted access. Continue with the connector's credentials there. If **Authorize** remains, retry from the original link in a single-account session. Never copy or share the popup address.

## Replace a shared key

The generic connector stores one reporting key per signed-in Google user and gateway for that connector. Make a list of the data sources using that combination. Ask the owner for a [replacement](administration.md#rotate-a-reporting-token) that covers all required grants.

Reauthorize with the same gateway origin and the replacement key. Leave saved dataset IDs and queries unchanged. For each data source, refresh the report data and change a filter. Check a known total and verify that the gateway received a successful new query. With viewer credentials, repeat for each relevant viewer identity. Looker Studio can display results it fetched earlier even after a gateway key expires. Revoke the original only after verifying fresh reads.

## Use a published dataset

Choose **Published datasets** and select the dataset your administrator shared. In Spanish, look for **Conjuntos de datos publicados**. Review the field count and names, then click **Connect**. A token for `order-amounts` might expose only `orderId`, while another token also exposes `sales`. To use a report date control, your token must include the relevant date field. [Managed dataset example](datasets.md)

## Create a report

1. With a collection-scoped token, select a connection, database and collection. Under **Query mode**, choose **Collection documents** to use its sampled fields. If the collection contains BSON dates, choose the field that should control the report's UTC date range. When there is exactly one eligible date field the connector uses it by default. With multiple date fields it asks for an explicit selection. [Field types and limits](query.md)
2. Click **Connect** and **Create report**. In the sandbox, select `demo → mlc-sandbox → orders` and `orderedAt`. Add a table using dimension `_id` and metric `amount`. Select **November 1–2, 2026** to display both orders. Narrow the range to **November 1** to display only `order-001` with amount **42**.

The gateway pushes the selected dates into MongoDB as an inclusive UTC calendar range. Each gateway query can return up to 1,000 rows. A query that exceeds the limit returns an error so a report author can narrow the date range. [Community Connector API](https://developers.google.com/looker-studio/connector/reference) · [Gateway date filtering](api.md#filter-by-a-utc-date-range)

### Sandbox sales data source

The November 2026 sales dataset groups the sandbox orders by UTC day, region and channel and joins each region to its territory in `mlc-reference`. It returns 360 rows across the month. These rows contain all 10,000 orders and their €1,524,015.36 in revenue. [Sales fixture](sales-benchmark.md)

From a checkout with the seeded sandbox and a signed-in operator, run the publisher. It reuses an identical dataset and checks every bucket and a filtered result through the hosted reporting API.

```sh
PROJECT_ID=your-sandbox OPERATOR_ACCOUNT=your-operator \
  python3 deploy/sandbox/sales_report.py
```

Open the printed Looker Studio data-source setup link. The command revokes its verification key when it finishes. If you need a dedicated reporting key, pass `--key-file` with a **new file in a private directory** to save one. That key can read only the dataset's six reporting fields. Enter the key and public reporting origin in the generic connector when prompted. The connector keeps one key per gateway for the signed-in Google user. Replacing it affects other data sources using that same identity, connector and gateway.

Select `firstOrderAt` as the report date field, use **Day** granularity, and set the report range to **November 1–30, 2026**. Each row's timestamp is the first order in that day, region and channel. Use **Sum** for `orders` and `revenueEUR` and set the latter's display currency to EUR. Calculate average order value with `SUM(revenueEUR) / SUM(orders)`. For a filtered check, select **North**, **web**, and **November 1–15**. The report should show **408 orders** and **€62,215.17**.

### Chart filter pushdown

An updated gateway applies chart **Include → Equals** and **Include → In list** filters on text, numeric, and boolean output fields. Within each group, any condition may match. Every group must match. These comparisons run after the saved aggregation and before the gateway's result limit, so a chart can filter on a joined region or a grouped total. The connector returns only the fields needed by the chart. Published datasets enforce field permissions for filter-only fields as well.

For example, grouping orders by region and then selecting `North` and `West` with an **In list** chart filter returns the two matching region totals. A MongoDB `$match` placed before `$group` in the pipeline instead filters the input orders used to compute each total.

Looker Studio applies the entire chart filter when a request includes an exclusion, date-time dimension comparison, regex, range, other unsupported operation, or an older gateway. The connector then includes filter-only fields in its response. Supported requests accept up to 32 filter groups and 128 total values. MongoDB scalar representations and non-binary collection collations can require the gateway to compare candidate rows before returning them. The 1,000-row and 2 MiB query limits apply to these candidates. [Google's connector filter contract](https://developers.google.com/data-studio/connector/filters)

## Enter a custom aggregation

1. Use a reporting token with a grant for the raw collection you want to query. In the sandbox, select **demo → mlc-sandbox → orders**.
2. Choose **Custom aggregation**. Paste the pipeline below as a JSON array in the editor. It ranks orders by amount and gives the output columns names you can use in a chart.

   ```json
   [
     {"$sort": {"amount": -1, "_id": 1}},
     {"$limit": 1},
     {"$project": {"_id": 0, "orderId": "$_id", "sales": "$amount"}}
   ]
   ```

3. Choose **No date filter** and click **Connect**. Add a table with dimension `orderId` and metric `sales`. On the sandbox fixture the result is `order-001` and `42`. To find the largest order *within* a report date range, select the source date field `orderedAt` during setup. For November 2, 2026, the result is `order-002` and `17`. MongoDB applies the date range before sorting and limiting, even though the pipeline omits the date from its output.

Looker Studio saves the pipeline with the data source. Edit the connection to change it and refresh the fields after changing its output. The gateway samples up to 100 output documents to discover columns, so the pipeline needs to return a sample row during setup. Include a deterministic sort with a unique tie-breaker for charts that fetch fields in batches. The gateway accepts up to 32 read-only stages and enforces the collection grant for schema and data requests. Dataset-only tokens use the administrator's published pipeline. [Supported aggregation stages and limits](query.md) · [Looker Studio setup controls](https://developers.google.com/apps-script/reference/data-studio/text-area)

## Install the connector

The following steps build the pinned Cloud Run connector for the sandbox. For the generic connector that accepts an origin during setup, follow [Use a gateway URL and reporting key](#use-a-gateway-url-and-reporting-key).

1. Enable administration in the gateway Terraform stack. Set `report_members` to the Google users who will authorize the connector. Apply the stack and read its `service_url` and `reporting_service_account` outputs.
2. From the repository root, generate the installation files. Use the **private gateway** service URL. The package pins where the script can send credentials.

   ```sh
   python3 connector/package.py \
     --gateway-url "$(terraform -chdir=deploy/terraform/gateway output -raw service_url)" \
     --invoker "$(terraform -chdir=deploy/terraform/gateway output -raw reporting_service_account)" \
     --output /tmp/mlc-looker-install
   ```

3. Create a standalone Apps Script project under the account that will maintain the connector. In **Project Settings**, show the manifest file. Add the generated `Code.gs` and `Installation.gs`, then replace `appsscript.json` with the generated manifest. Configure OAuth consent for your intended users. The connector sends its IAM requests against the reporting service account's project quota. Terraform enables the IAM Credentials API there and grants report authors the permission to consume that API's quota. The manifest requests HTTPS fetch and the IAM scope used to mint a short-lived identity token. [Apps Script Cloud projects](https://developers.google.com/apps-script/guides/cloud-platform-projects) · [Google IAM Credentials](https://cloud.google.com/iam/docs/reference/credentials/rest/v1/projects.serviceAccounts/generateIdToken)
4. In Apps Script choose **Deploy → New deployment**, select the Looker Studio connector deployment type, and keep the deployment ID. For an upgrade, edit the existing deployment and select a new version so saved data sources keep their connector. Grant connector users view access to the script project and reserve edit access for trusted maintainers. [Google deployment guide](https://developers.google.com/looker-studio/connector/deploy) · [Sharing connectors](https://developers.google.com/looker-studio/connector/share)

Share `https://lookerstudio.google.com/datasources/create?connectorId=DEPLOYMENT_ID` with report authors, using the deployment ID from Apps Script.

## Diagnose a report query

Copy the **Request ID** from the Looker Studio error and give it to the gateway operator. They can search the gateway and console logs by `request_id`. If a validation error identifies **Stage 2**, inspect the second stage of the submitted pipeline. Spanish messages show **ID de solicitud** and **Etapa**. Infrastructure and older gateway responses can omit both details. [Gateway diagnostics](api.md)

## Troubleshoot authorization

If Looker Studio reports an error processing credentials, open the failed `setCredentials` execution in the Apps Script project's **Executions** view. A `reporting_auth` warning identifies the service and HTTP status. For `iam` with `USER_PROJECT_DENIED`, check the reporting user's `serviceusage.services.use` grant on the project that owns the reporting identity. For `SERVICE_DISABLED`, check the IAM Credentials API there. For `IAM_PERMISSION_DENIED`, check the reporting identity's token-creator binding. For `FETCH_FAILED`, check the generated deployment manifest and OAuth fetch scope. A `gateway` 401 or 403 means the request reached the gateway endpoint. Verify the scoped reporting token and Cloud Run invoker access. [Google quota project setup](https://cloud.google.com/docs/quotas/set-quota-project) · [Apps Script URL allowlists](https://developers.google.com/apps-script/manifest/allowlist-url)

If the connector reports that the gateway returned different columns, refresh the data source schema and confirm that the gateway and deployed connector use the same [query contract](api.md). Both connector variants check the exact field order and the width of every returned row before passing values to a chart. Update the existing versioned deployment to preserve its ID and saved data sources.

## Data handling and terms

The script stores the reporting token in per-user Apps Script properties. The generic connector sends the reporting token to the selected registered HTTPS gateway. The private Cloud Run connector also uses the user's Google OAuth token with Google IAM to obtain an invocation credential for the pinned gateway.

The gateway sends the requested schema and rows through Apps Script to Looker Studio. Data source credential and report sharing settings determine who can view results. Revoking a token in the console prevents subsequent reads from the gateway. Previously fetched report data can remain in Looker Studio caches.

The source is provided under the [Apache 2.0 license](../LICENSE). The organization deploying the connector manages its access policy, retention and user support, and should provide its own service terms and privacy notice to its users.
