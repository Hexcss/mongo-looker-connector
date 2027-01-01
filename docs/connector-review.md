# Publishing MongoDB Reporting

The [website](https://mongo.hexcss.com/) explains the product, [setup](https://mongo.hexcss.com/setup), [support](https://mongo.hexcss.com/support) and [gateway registration](https://mongo.hexcss.com/register). Registration is open under the [privacy policy](https://mongo.hexcss.com/privacy) and [terms](https://mongo.hexcss.com/terms) effective December 31, 2026. The shared deployment is still in preparation. [Direct installations](looker-studio.md) can continue using their existing deployments. [Google calls a public gallery listing a Partner Connector](https://developers.google.com/data-studio/connector/publish-connector). OAuth verification, gallery review and [v1.0 acceptance](roadmap/acceptance.md) are separate decisions.

## Register a gateway

1. Deploy an HTTPS reporting service on a hostname whose DNS you manage. Use port 443, a fully qualified ASCII domain and no path, query, credentials or trailing dot. Reserve a dedicated reporting hostname. Keep administration, the database and the website separate. Provider-owned hostnames without TXT control can use a [private package](looker-studio.md#use-a-gateway-url-and-reporting-key).
2. Enter the reporting origin on the [registration page](https://mongo.hexcss.com/register). Save the private request reference. Add exactly the generated TXT record at `_mlc.<reporting-host>`. The proof is bound to the origin and random request ID. It contains no reporting token. Leave the record in place.
3. Choose **Verify and request registration**. The server checks TXT and address records through DNS. It never fetches a user-supplied URL. Only a verified request is written. Check status with the URL and reference, or resume the same proof after a refresh. DNS control alone does not establish that a service is suitable for reporting.
4. The publisher reviews the operator, TLS, domain ownership, intended reporting service and registration scope using a trusted channel. Confirm the hostname cannot be claimed by an unrelated tenant and that the deployment isolates administrative access. Use only a consented, synthetic fixture for functional checks. Never request customer secrets or place private records in GitHub issues.
5. The publisher approves the exact request and origin, rebuilds the connector and updates the versioned deployment. **Approved** means approved for packaging. Tell the operator when the deployed version is ready. Registering a gateway never issues access to a dataset.

### Publisher commands

Run these commands in a trusted checkout using the publisher's scoped Google application default credentials. Use the private bucket output from the [website root](../deploy/terraform/website/README.md). For an isolated installation, use `-dir "$PRIVATE_DIR"` on the registry command and `--gallery-dir "$PRIVATE_DIR"` on the packager. Set `REGISTRY_DIR` on the local site to the same mode-0700 directory. Protect request references and inventory output.

If the active application default credentials belong to a different account, set `MLC_REGISTRY_AUTH=gcloud` explicitly. The private CLI and the packager's export then use the selected operator. They stop if the CLI cannot obtain a short-lived access token. This option has no effect on the website service account.

```sh
export MLC_REGISTRY_AUTH=gcloud
export OPERATOR_ACCOUNT=operator@example.org PROJECT_ID=example-publisher
```

In a private terminal, choose the exact request and origin reviewed above. Set `PUBLISHER` to the display name on the public site.

```sh
go run ./cmd/registry -bucket "$BUCKET" list
go run ./cmd/registry -bucket "$BUCKET" approve "$REQUEST_ID" "$REPORTING_ORIGIN"
python3 -B connector/package.py --gallery-bucket "$BUCKET" \
  --site-origin https://mongo.hexcss.com --publisher "$PUBLISHER" \
  --output "$NEW_PRIVATE_OUTPUT"
python3 -B connector/review.py --site-origin https://mongo.hexcss.com --package "$NEW_PRIVATE_OUTPUT"
```

The packaging command rechecks DNS, rejects duplicate or lost approvals and writes exactly three files to a **new** directory. Review the diff against the last deployment including every allowed origin. The public variant has a single external-request scope, per-origin `/api/v1/` prefixes, no Google IAM token code and no live registry dependency. It uses `PATH_KEY` and stores reporting credentials by user, origin and approval. The existing pinned and directly packaged variants remain separate. The website and its bucket never receive reporting keys or query results.

### Withdraw a gateway

Revoke the reporting keys on the gateway immediately. Do this before moving or giving up the hostname. Then record the publisher decision.

```sh
go run ./cmd/registry -bucket "$BUCKET" revoke "$REQUEST_ID" "$REPORTING_ORIGIN"
```

Rebuild and publish the reduced allowlist, or archive the deployment if no gateways remain. Retire any other exposed deployments containing the origin. **Changing a registry record or removing a DNS proof does not update a running Apps Script version.** Check existing data sources fail closed and unaffected origins still work. Remove the TXT record. Revocation takes precedence over any approval and cannot be reversed. Rejoining requires a fresh proof and new authorization. Keep decisions for audit and apply the approved retention policy to private records and backup copies.

## Google OAuth verification

Consult [Apps Script OAuth client verification](https://developers.google.com/apps-script/guides/client-verification), [brand verification](https://developers.google.com/identity/protocols/oauth2/production-readiness/brand-verification) and the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy). Use the same public identity everywhere.

| Google Auth Platform field | Configured value |
| --- | --- |
| App name | MongoDB Reporting |
| Audience | External, In production |
| Authorized domain | `hexcss.com` |
| Home page | [mongo.hexcss.com](https://mongo.hexcss.com/) |
| Privacy | [Privacy policy](https://mongo.hexcss.com/privacy) |
| Terms | [Terms of use](https://mongo.hexcss.com/terms) |
| Support | [Support](https://mongo.hexcss.com/support) and the publisher's monitored support email |
| Logo | [128 × 128 static PNG](https://mongo.hexcss.com/assets/mark.png) |
| Data access | `https://www.googleapis.com/auth/script.external_request` |

### Data access submission draft

Use the [Verification Center](https://console.cloud.google.com/auth/verification) for the dedicated connector project. The installed gallery manifest requests only the scope above. The private IAM package is a different deployment. The [verified branding](https://support.google.com/cloud/answer/15549049?hl=en) is live. Data access review has not been submitted.

Choose **Prepare for verification** and edit the data access section. The current form requires a YouTube URL before it will save the justification. Keep the text below available outside the browser. The justification and additional information fields each allow 1,000 characters.

**Scope justification**

> MongoDB Reporting is a Data Studio community connector. Users supply an approved HTTPS gateway URL and a reporting key. Apps Script needs script.external_request to call that gateway with UrlFetchApp. It validates the key, lists permitted sources, retrieves field definitions and fetches chart rows using the selected fields, date range, filters and optional read-only pipeline. Requests are limited to registered /api/v1/ endpoints and redirects are disabled. The key is stored in the user's Apps Script properties and sent only to its matching gateway. The connector never sends Google OAuth tokens to the gateway. No narrower Apps Script permission allows HTTPS calls to these external services. Without it, users cannot connect a data source or refresh a chart.

**Reviewer instructions**

> The connector runs inside Data Studio. Google consent allows outbound requests. Access to the data is controlled separately by the gateway. For a test with synthetic data, open the review deployment, authorize the connector, and enter the registered HTTPS origin in Path and the temporary reporting key in Key. Choose the published november-sales-overview dataset and firstOrderAt for dates. Group by channel and sum orders and revenueEUR for November 2026. Expect 10,000 orders and EUR 1,524,015.36. Limit the dates to November 1–15 and select North for region and web for channel. Expect 408 orders and EUR 62,215.17. No MongoDB password or Cloud project role is needed.

Provide the [setup guide](https://mongo.hexcss.com/setup), [privacy policy](https://mongo.hexcss.com/privacy) and [support and disconnection steps](https://mongo.hexcss.com/support). Keep private deployment links and credentials out of public documentation and videos. Arrange access separately if Google requests it. Confirm the instructions still match the deployment under review before submitting.

### Publisher actions

- [x] Publisher approved the policy and terms. Verified the effective date, public contact, unauthenticated pages, DNS verification and pending status on the live site.
- [x] Deploy a [dedicated standard project](../deploy/terraform/connector/README.md), verify the publisher's project and Search Console access, and save the separate Apps Script project with its manifest visible. Compare the saved files with the reviewed package.
- [x] Run the [gallery sandbox check](#gallery-sandbox-check) against the approved reporting hostname. Use a short-lived synthetic dataset key.
- [x] Acknowledge Google's user data policy, configure the brand, support and developer contacts, test audience and single scope above. Link only the new script to the standard project. Google Auth Platform lists the Apps Script client and classifies `script.external_request` as sensitive.
- [x] Give the designated tester Viewer access to the restricted script. Test first-use consent, a versioned `Test` deployment, credential replacement and [filtered charts in Data Studio](#data-studio-test).
- [x] On January 1, 2027, the publisher approved [changing the external OAuth audience](https://support.google.com/cloud/answer/13461325?hl=en) from **Testing** to **In production**. Google Auth Platform confirmed the change. Script sharing remains restricted. The gallery application has not been submitted.
- [x] Check the saved brand and contact details, public pages, logo and the registered gateway. A fresh gallery build matched all three version 2 file checksums and retained the single external-request scope.
- [x] On January 1, 2027, Google completed [brand verification](https://developers.google.com/identity/protocols/oauth2/production-readiness/brand-verification). The publisher authorized publication. Google Auth Platform confirmed that users see the verified brand and enabled **Prepare for verification**.
- [x] Record an English walkthrough of the registered gateway, scoped dataset, schema refresh, report results, applied filters and revocation. Verify that the refreshed report matches the expected totals and that revocation returns HTTP 401 and prompts for new credentials.
- [x] Record [Google consent in English](#reviewer-walkthrough) after removing only the test account's connector grant. Check the warning, permission details and restored **Authorized** status in Data Studio.
- [x] Repeat [fresh consent with one Google account](#single-account-consent-check). Confirm the popup closes automatically and the original source shows the gateway credential form without a reload.
- [x] Record the [single-account walkthrough](#reviewer-walkthrough) in English. Verify the tester's identity is masked and the reporting key stays off camera.
- [x] The publisher approved the full 2:24 walkthrough on January 1, 2027. Submission is conditional on Google accepting Drive for the initial review.
- [ ] Confirm production HTTPS hosting. The [sandbox review hostname](../deploy/terraform/review-host/README.md) serves synthetic tests. Keep the [Production deployment](https://developers.google.com/data-studio/connector/deploy) separate from `Test`.
- [x] Ask Google whether an initial submission can use a Drive link. Verification Center acknowledged the question through its feedback form on January 1, 2027. This did not open a support case or submit the application.
- [ ] Confirm an accepted video delivery method. [Google's demo instructions](https://support.google.com/cloud/answer/13804565?hl=en) mention Drive for replies to reviewers. The initial form still requires a YouTube URL. Check reviewer access before saving the [draft](#data-access-submission-draft) with the video link.
- [ ] Confirm the scope justification and access instructions match the deployment before submission. Track Google's decision and retest on a fresh account after approval.

### Gallery sandbox check

Use the [review hostname](../deploy/terraform/review-host/README.md) and existing [November sales fixture](setup-check.md). Set the sandbox `PROJECT_ID`, `OPERATOR_ACCOUNT` and `TF_VAR_region`. Run from the repository root with Python, Node and the Google Cloud CLI. Use the trusted build directory or a private copy of the three exported files.

```sh
export TF_VAR_reporting_hostname=reports.example.org
python3 -B deploy/sandbox/gallery_smoke.py \
  --site-origin https://mongo.hexcss.com --package "$NEW_PRIVATE_OUTPUT"
```

The check validates the files and live site, then checks the exact API allowlist and Cloud Run domain mapping before issuing a ten-minute key. Node runs the packaged Apps Script entry points with local substitutes for Google services and live HTTPS requests to the reporting proxy. It checks an invalid gateway path, Spanish configuration, field grants, every sales row, filter pushdown and credential reset. The gateway key is revoked on exit and the successful run checks for HTTP 401. Test Google consent, data source creation and chart rendering separately in a browser.

**January 1, 2027 verification.** The publisher owns the standard project, billing is disabled, the Apps Script API is enabled and the Terraform plan showed no drift. Search Console reported delegated ownership of `hexcss.com`. It did not find a separate direct-verification TXT token for the account. The [two types of owner](https://support.google.com/webmasters/answer/7687615) have the same Search Console permissions. Check [brand verification](https://developers.google.com/identity/protocols/oauth2/production-readiness/brand-verification) in the OAuth project before submission.

The packaged connector and gateway agreed on all rows. The scoped key exposed six fields, denied `_id` and returned HTTP 401 after revocation.

### Data Studio test

On January 1, 2027, a new external tester completed first-use onboarding and Google consent for the restricted `Test` deployment. The consent popup ended on an Apps Script file-open error. Reloading the original data source showed authorization had succeeded. The tester entered a dataset-scoped key and created a private report.

After brand publication, the tester's previous MongoDB Reporting grant was removed with permission. The English consent screen requested only **Connect to an external service**. The popup showed the same file-open error after **Continue**. Closing it revealed **Authorized** and the separate gateway credential form. Both remained visible after reloading the source. That browser had two signed-in Google accounts and the launch selected the second. [Google documents a multi-account limitation](https://developers.google.com/apps-script/guides/support/troubleshooting#issues-multiple). The [single-account retest](#single-account-consent-check) below passed.

Version 1 rendered both charts. Its execution list showed a failed call to the optional [debug hook](https://developers.google.com/data-studio/connector/debug). [Version 2 source](https://github.com/Hexcss/mongo-looker-connector/commit/ca14bfe) returns `false` explicitly. The immutable script files matched the reviewed build after normalizing the manifest's final newline. The existing report requested credentials again after revocation. With a replacement key, a manual refresh retrieved the same totals. Both `isAdminUser` and `getSchema` completed and Data Studio reported no field changes.

To reproduce the two tables, select the published `november-sales-overview` dataset. Use `firstOrderAt` as the UTC date field and group by `channel`. Set `orders` and `revenueEUR` to **Sum** (**Total** in Spanish). The new source initially had no aggregation for either. Set fixed November 2026 dates since the default rolling 28 days can miss the fixture entirely. For the second table, include `region = North` **and** `channel = web`. Enter literal values if the suggestions are empty.

| Synthetic sales selection | Result rows | Orders | Revenue |
| --- | ---: | ---: | ---: |
| November 2026 | 360 | 10,000 | €1,524,015.36 |
| North, web, November 1–15 | 15 | 408 | €62,215.17 |

The result row counts refer to the gateway response before grouping. The viewer and downloaded PDF matched all three channel totals and the filtered total. The last temporary key was revoked and the gateway returned HTTP 401. Live refresh requires a new key. The test covered one Google viewer while the app was in **Testing**.

### Single-account consent check

**Passed January 1, 2027 at 12:38 UTC.** After signing out both accounts, only the tester signed back in. Google showed the publisher as signed out and confirmed removal of the tester's MongoDB Reporting grant. The restricted `Test` link contained only `connectorId`. Data Studio first showed **Autorizar**. Google displayed the unverified-app warning and requested only **Connect to an external service**. After **Continue**, the popup closed automatically without the file-open error. The original source showed **Autorizado**, **Ruta** and **Clave** without a reload.

The test ended at the credential form. No reporting key was submitted. The same deployment worked with one signed-in account and no account selector. This run changed both conditions, so it cannot isolate the cause of the earlier failure. A second fresh grant in English reproduced the automatic return on camera.

1. Use a fresh private session or sign out of all Google accounts and sign back in only as the designated tester. Verify the account list. With permission, remove only that account's existing **MongoDB Reporting** grant in [Google Connections](https://myaccount.google.com/connections).
2. Open the restricted versioned deployment's original data source creation URL with only `connectorId`. Avoid account selectors and links from the consent popup. A source already showing **Authorized** does not exercise fresh consent.
3. Confirm the application and publisher. Choose **Authorize** and check for **Connect to an external service** as the only requested permission. Stop for unexpected scopes.
4. After **Continue**, record separately whether the popup closed without an error and whether Studio showed **Authorized**, **Path** and **Key** without intervention. Only both together pass this check. A successful grant after manual recovery still leaves the popup issue open. No reporting key or chart refresh is needed. Keep account identifiers and callback URLs out of the evidence.

### Reviewer walkthrough

The January 1 review cut runs **2 minutes 24 seconds**. The new recording starts Google consent at 00:18, shows the full English form at 00:48 and returns to **Authorized** at 01:00 without a reload. The public gateway URL is visible. The tester's identity is masked and key entry is omitted. The dataset, schema, charts and key revocation use the same tester's earlier sandbox footage.

The local export check decoded all 3,450 frames, verified the masks and checked the six chapters and 41 English subtitle cues. The full walkthrough is the approved submission video. A separate 49-second excerpt covers consent. Both files remain private and local.

Follow [Google's demo video requirements](https://support.google.com/cloud/answer/13804565?hl=en). Record only synthetic data. Keep credentials, account identifiers and private links out of the recording.

1. Show the public website, privacy and support pages, app name, logo and matching OAuth client. Use a fresh tester session with consent in English.
2. Open the restricted deployment under review. Show the complete Google consent flow, including the unverified-app warning when displayed and the permission to connect to an external service. Explain that Apps Script needs HTTPS access to validate the key, discover authorized fields and retrieve chart data. No Google account token is sent to MongoDB.
3. Show the gateway and key form. Mask the entire credential entry. Select the permitted dataset, show the six fields and demonstrate both chart selections above. Explain why the reporting key cannot access other fields.
4. Demonstrate an invalid origin, a denied field, revocation, credential reset and removal instructions. Check the finished recording for secrets and verify reviewer access to the video. Provide any temporary review credentials separately through an approved private channel and revoke them after review.

## Google gallery review

- [ ] Recheck [Google's requirements and submission form](https://developers.google.com/data-studio/connector/pscc-requirements). Confirm OAuth verification has completed, the product is supported and the production deployment is ready. Validate the [registered MONGODB source ID](https://github.com/googledatastudio/ds-data-registry/blob/master/sources/mongodb.json), external URL prefixes, English metadata, support and signup instructions. The general connector discovers schemas dynamically. A fixed-schema variant needs a shared template.
- [ ] After authorization, give **viewer** access to the production script to `data-studio-contrib-qa@googlegroups.com` and `data-studio-contrib@google.com`. Review the submitter terms and send the Partner Connector form. Track the decision and any requested changes separately from the gateway release.
