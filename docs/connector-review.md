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

| Google Auth Platform field | Proposed value |
| --- | --- |
| App name | MongoDB Reporting |
| Audience | External |
| Authorized domain | `hexcss.com` |
| Home page | [mongo.hexcss.com](https://mongo.hexcss.com/) |
| Privacy | [Privacy policy](https://mongo.hexcss.com/privacy) |
| Terms | [Terms of use](https://mongo.hexcss.com/terms) |
| Support | [Support](https://mongo.hexcss.com/support) and the publisher's monitored support email |
| Logo | [128 × 128 static PNG](https://mongo.hexcss.com/assets/mark.png) |
| Data access | `https://www.googleapis.com/auth/script.external_request` |

**Scope explanation for reviewers**

> MongoDB Reporting connects a Looker Studio data source to an HTTPS reporting gateway selected by its administrator. Apps Script uses UrlFetchApp to validate a scoped reporting key, list permitted sources, read field definitions and retrieve filtered rows for reports. Requests go directly to approved reporting API prefixes. Redirects are disabled. The key stays associated with its gateway in the authorizing user's Apps Script properties. Google account tokens are never sent to the gateway. Without external requests the connector cannot retrieve a schema or report data.

### Publisher actions

- [x] Publisher approved the policy and terms. Verified the effective date, public contact, unauthenticated pages, DNS verification and pending status on the live site.
- [x] Deploy a [dedicated standard project](../deploy/terraform/connector/README.md), verify the publisher's project and Search Console access, and save the separate Apps Script project with its manifest visible. Compare the saved files with the reviewed package.
- [x] Run the [gallery sandbox check](#gallery-sandbox-check) against the approved reporting hostname. Use a short-lived synthetic dataset key.
- [ ] Confirm developer notification recipients and the production HTTPS frontend before submission. The [sandbox review hostname](../deploy/terraform/review-host/README.md) is for synthetic tests.
- [ ] Complete Google's policy acknowledgement, configure the brand, contacts, test audience and single scope above, and associate only the new script with the standard project. Confirm that Google Auth Platform accepts the domain. Do not add the private connector's IAM scope.
- [ ] Deploy a fixed version for testing. Compare the version's exported files with the reviewed build. Grant only the designated Google tester access, complete first-use onboarding, test consent and render a filtered chart in Data Studio. Create the `Production` deployment only when feature complete.
- [ ] Record the consent walkthrough below and provide review access as requested by Google. Submit through Google Auth Platform's Verification Center. Retest on a fresh account after approval and confirm there is no unverified-app warning.

### Gallery sandbox check

Use the [review hostname](../deploy/terraform/review-host/README.md) and existing [November sales fixture](setup-check.md). Set the sandbox `PROJECT_ID`, `OPERATOR_ACCOUNT` and `TF_VAR_region`. Run from the repository root with Python, Node and the Google Cloud CLI. Use the trusted build directory or a private copy of the three exported files.

```sh
export TF_VAR_reporting_hostname=reports.example.org
python3 -B deploy/sandbox/gallery_smoke.py \
  --site-origin https://mongo.hexcss.com --package "$NEW_PRIVATE_OUTPUT"
```

The check validates the files and live site, then checks the exact API allowlist and Cloud Run domain mapping before issuing a ten-minute key. Node runs the packaged Apps Script entry points with local substitutes for Google services and live HTTPS requests to the reporting proxy. It checks an invalid gateway path, Spanish configuration, field grants, every sales row, filter pushdown and credential reset. The gateway key is revoked on exit and the successful run checks for HTTP 401. Test Google consent, data source creation and chart rendering separately in a browser.

**January 1, 2027 verification.** The publisher owns the standard project, billing is disabled, the Apps Script API is enabled and the Terraform plan showed no drift. Search Console reported delegated ownership of `hexcss.com`. It did not find a separate direct-verification TXT token for the account. The [two types of owner](https://support.google.com/webmasters/answer/7687615) have the same Search Console permissions. Check [brand verification](https://developers.google.com/identity/protocols/oauth2/production-readiness/brand-verification) in the OAuth project before submission.

The three reloaded editor files matched the gallery build from [73a2630](https://github.com/Hexcss/mongo-looker-connector/commit/73a2630). The script and gateway tests agreed on all rows. The scoped key exposed six fields, denied `_id` and failed after revocation. The fresh account reached the Data Studio onboarding form. Connector consent and a rendered chart remain unverified.

| Synthetic sales selection | Result rows | Orders | Revenue |
| --- | ---: | ---: | ---: |
| November 2026 | 360 | 10,000 | €1,524,015.36 |
| North, web, November 1–15 | 15 | 408 | €62,215.17 |

### Reviewer walkthrough

Show the domain, privacy and support pages, then the correct Cloud project, app identity and declared scope. Start in a new Google account. Open the production connector, show the full consent screen and explain why it needs to reach the approved gateway. Hide keys, personal identifiers and customer data from recordings. Demonstrate the credential form, select a permitted dataset, show field discovery and render the synthetic chart. Change one filter and compare totals. Show an invalid input error, denial of a restricted field, key revocation, credential reset and the removal instructions. Use the [first chart fixture](setup-check.md) when available. Share review credentials separately through the approved private channel and retire them after review.

## Google gallery review

- [ ] Recheck [Google's requirements and submission form](https://developers.google.com/data-studio/connector/pscc-requirements). Confirm OAuth verification has completed, the product is supported and the production deployment is ready. Validate the [registered MONGODB source ID](https://github.com/googledatastudio/ds-data-registry/blob/master/sources/mongodb.json), external URL prefixes, English metadata, support and signup instructions. The general connector discovers schemas dynamically. A fixed-schema variant needs a shared template.
- [ ] After authorization, give **viewer** access to the production script to `data-studio-contrib-qa@googlegroups.com` and `data-studio-contrib@google.com`. Review the submitter terms and send the Partner Connector form. Track the decision and any requested changes separately from the gateway release.
