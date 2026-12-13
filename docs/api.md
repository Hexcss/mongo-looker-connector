# Gateway HTTP API

## Connection configuration

Set `GATEWAY_CONNECTIONS` to a JSON array. Each entry grants access to the named collections. The gateway intersects those grants with the databases and collections the driver discovers. Configure the database identity itself with read-only access to the same namespaces.

```json
[
  {
    "id": "demo",
    "uriEnv": "MONGODB_URI",
    "databases": { "analytics": ["orders"] }
  }
]
```

Supply the complete driver URI through the named environment variable. On Cloud Run, mount a Secret Manager version as that environment variable. Every connection ID must be unique and contain 1–64 ASCII letters, digits, hyphens or underscores. Each connection needs at least one database and each database needs at least one collection. Restart the service after changing its configuration.

Collection discovery asks for names only. If MongoDB returns `Unauthorized` (code 13), the gateway retries with `authorizedCollections: true`. This lets a MongoDB identity with collection-specific read access discover its visible collections. The gateway applies the same configured allowlist to both responses.

The listener uses `PORT` (default `8080`). For local development publish the container port on `127.0.0.1`. The examples below use a local gateway. On Google Cloud choose the endpoint by caller.

| Client | Sandbox output | Production output | Authentication |
| --- | --- | --- | --- |
| Generic Looker Studio connector or reporting client | `hosted_console_url` | `reporting_origin` | Scoped reporting token in `X-MLC-Token` or `Authorization: Bearer`. Send one credential. |
| MCP agent | `hosted_console_url` + `/mcp` | `reporting_origin` + `/mcp` | Separate MCP bearer key with current grants. |
| Browser | `private_admin_url` via [launcher](../deploy/sandbox/README.md) | `admin_origin` via IAP | Cloud access check followed by a workspace session. |
| Authorized service or scheduled probe | `service_url` | `gateway_url` | Cloud Run invocation identity and the required application credential for each protected operation. |

The private gateway requires Cloud Run IAM. For direct calls, send the service ID token with the gateway audience in `X-Serverless-Authorization: Bearer <id-token>`. Use `Authorization` for the scoped reporting token when reading data. On legacy deployments without administration, an authorized invoker can read all configured namespaces. [Cloud Run authentication](https://cloud.google.com/run/docs/authenticating/service-to-service) · [Administration guide](administration.md)

For Firestore Enterprise with MongoDB compatibility, use a connection per database. The Go driver accepts the Firestore URI with load balancing, TLS, retryable writes disabled, and GCP machine OIDC. The gateway uses the Cloud Run service identity and discovers names with empty filters. [Firestore connection instructions](https://cloud.google.com/firestore/mongodb-compatibility/docs/connect) · [Command compatibility](https://cloud.google.com/firestore/mongodb-compatibility/docs/behavior-differences)

## Endpoints

| Method and path | Description | Example response |
| --- | --- | --- |
| `GET /health` | Service liveness, independent of database availability | `{"status":"ok"}` |
| `GET /ready` | Catalog readiness, independent of source availability | `{"status":"ready"}` |
| `GET /version` | Version and source revision embedded at build time | `{"version":"0.1.0","revision":"abc1234"}` |
| `GET /api/v1/connections` | Configured connection IDs in sorted order | `{"connections":["demo"]}` |
| `GET /api/v1/connections/demo/databases` | Available, allowed databases for connection `demo` | `{"databases":["analytics"]}` |
| `GET /api/v1/collections?connectionId=demo&database=analytics` | Available, allowed collections in that database | `{"collections":["orders"]}` |
| `POST /api/v1/schema` | Sample the output of an optional aggregation pipeline | `{"fields":[{"name":"region","type":"TEXT"}]}` |
| `POST /api/v1/query` | Run the pipeline and return values in the requested field order | `{"fields":["region","total"],"rows":[["west",12]]}` |

In the split deployment, `/health`, `/ready` and `/version` are available on the private gateway. The public reporting service exposes the five `/api/v1` operations listed above and `/mcp`. It returns HTTP 404 for browser login, session and admin paths.

Both POST routes accept a single JSON object with `Content-Type: application/json`. Supply the connection ID, database and collection exactly as configured. The optional `pipeline` is an array of aggregation stages. For queries, supply a nonempty `fields` array. Schema field names can be passed directly to the query.

### Check dependencies

- `GET /ready` checks the catalog with a two-second timeout. It returns HTTP 200 on success or HTTP 503 with `catalog_unavailable`. Static installations without a catalog return ready. This check never contacts a reporting source.
- Owners can use `GET /api/v1/admin/readiness` from the portal for the same check. For a saved source, send `POST /api/v1/admin/connections/demo/test` with `Content-Type: application/json`, `X-MLC-Request: console` and body `{}`. The connection ID comes from the path. Supplying a URI or a namespace in the body returns HTTP 400.
- The source test attempts a read of one allowed collection per database under a shared five-second deadline. A successful response such as `{"status":"ready","databases":2}` reports the number of databases tested. The response omits rows and credentials. Empty collections can pass. An unknown connection returns HTTP 404, a busy probe returns HTTP 429 and a failed source check returns HTTP 503 with `source_unavailable`. Use the response's request ID for [diagnostics](diagnostics.md).

Owners can read the newest 100 events at `GET /api/v1/admin/audit` and change retention for future records at `PUT /api/v1/admin/audit`. [Audit fields and examples](audit.md)

### Sample a schema

```sh
curl --fail-with-body http://127.0.0.1:8080/api/v1/schema \
  --json '{"connectionId":"demo","database":"analytics","collection":"orders"}'
```

### Aggregate a report

```sh
curl --fail-with-body http://127.0.0.1:8080/api/v1/query --json '{
  "connectionId": "demo",
  "database": "analytics",
  "collection": "orders",
  "pipeline": [
    {"$group":{"_id":"$region","total":{"$sum":"$amount"}}},
    {"$sort":{"_id":1}}
  ],
  "fields": ["_id","total"]
}'
```

## Limits and errors

The API accepts bodies up to 256 KiB. Discovery runs for up to 15 seconds. Schema and query operations run for up to 10 seconds. Each selected database endpoint enforces its URI `timeoutMS` during discovery, queries and reference reads, including Explain. A reference read can shorten the base query budget with its own deadline. All stages and cursor reads share the remaining operation budget, and a caller disconnect cancels outstanding work. See the pipeline syntax, BSON conversions and result limits in the [query reference](query.md).

A handled error looks like `{"error":{"code":"not_found","message":"Connection or namespace is unavailable."}}`.

| HTTP status | Code | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | Malformed request, unsupported pipeline or incompatible report fields |
| 404 | `not_found` | Connection, database or collection falls outside the configured grants |
| 413 | `limit_exceeded` | Request, pipeline or result exceeds a gateway limit |
| 415 | `unsupported_media_type` | The POST request requires JSON |
| 502 | `database_error` | The driver could not complete the operation |
| 504 | `timeout` | The database operation exceeded the request deadline |

### Filter pipeline output

On `POST /api/v1/query`, raw and published sources accept optional `dimensionFilters`. Groups combine with AND. Within a group, terms combine with OR and each term matches any listed value. The gateway applies the predicates after the source pipeline. Published sources require a grant for every filtered field, including fields omitted from `fields`. The filtered query uses its own permission-scoped cache entry.

```json
{"connectionId":"demo","database":"sales","collection":"orders","fields":["amount"],"dimensionFilters":[[{"field":"region","type":"TEXT","values":["North","West"]}],[{"field":"paid","type":"BOOLEAN","values":[true]}]]}
```

Supply 1–32 nonempty groups, up to 128 total JSON scalar values, and one of `TEXT`, `NUMBER` or `BOOLEAN` per term. The gateway accepts literal values and validates their types. A successful schema response with the header `X-MLC-Dimension-Filters: 1` advertises support for this request shape. [Looker Studio filter behavior](looker-studio.md#chart-filter-pushdown)

## Filter by a UTC date range

On `POST /api/v1/query`, add `"dateRange":{"field":"orderedAt","startDate":"2026-11-01","endDate":"2026-11-30"}` to filter a BSON date on the source documents before running the report pipeline. Both calendar dates are inclusive. The gateway uses a native MongoDB range from midnight UTC on the first day to midnight UTC after the last day, so MongoDB can use an index on the date field. Nested paths such as `order.createdAt` are supported. Keys that require escaped dots or backslashes, empty path components, and dollar-prefixed path components are excluded. Omit the range for unfiltered queries.

## Managed datasets

Signed-in operators use `GET /api/v1/admin/datasets` to list definitions and `POST` on the same path to publish one. Update or delete with `PUT` or `DELETE /api/v1/admin/datasets/{id}` and the current `revision`. Use the separate [grant revision](#issue-a-scoped-key) when approving access to a dataset.

Reporting clients discover the virtual connection `@datasets` and database `published` under the usual discovery endpoints. Pass the dataset ID as the collection to `/schema` and `/query`. The published schema response includes `stableChartOrder: true` when the gateway can preserve row order across Looker field batches. Dataset queries accept a `filters` object containing exact scalar matches on granted fields. When the dataset schema includes `"stableChartOrder":true`, send `"chartOrder":true` to `/query` to preserve the published ranking with deterministic row ties across field batches. Omit a caller-supplied sort for this mode. [Examples, field types, revision semantics and cache headers](datasets.md)

### Preview a change

Send one object to `POST /api/v1/admin/impact`. For a dataset, wrap its proposed definition, including `id` and the current `revision` on update, in `dataset`. For a managed connection, use the following shape. Set `rotateCredential` when replacing the URI. Omit the URI itself.

```json
{"connection":{"id":"shop","revision":"current-revision","databases":{"sales":["orders"]},"rotateCredential":false}}
```

For deletion send `{"delete":true,"dataset":{"id":"order-amounts","revision":"current-revision"}}` or substitute `connection`. The response lists `datasets` with source paths, `fields` with changed types, and affected `grants` with key kind, ID, label, target, status and partial access. A live direct grant can carry `rawAccess:true`. Editors can preview dataset publication with `redacted:true` and an empty grants list. Connection changes and deletion previews require an owner. A stale revision returns 409. This is a read-only snapshot. Writes still require ordinary revision and access checks.

### Test a publication

Send the [dataset definition](datasets.md#publish-a-view) to `POST /api/v1/admin/datasets/validate` including `id` and, on update, `revision`. Optional `reportFields`, `filters`, `dimensionFilters` and `dateRange` run an additional chart query. For example, append `"reportFields":["orderId"],"filters":{"sales":42}` to the orders definition. The response omits row values.

```json
{"valid":true,"rowCount":1,"empty":false,"reportFields":["orderId"],"missingFields":[]}
```

The count and empty flag describe the tested result. Missing fields are checked across the unfiltered publication. Incompatible values return 400. An oversized result returns 413. Neither request saves a partial result. [Publication limits and remedies](datasets.md#validate-a-publication)

### Issue a scoped key

Owners and operators can issue a reporting key with `POST /api/v1/admin/tokens` or an [agent key](#mcp-transport-and-key-management) with `POST /api/v1/admin/mcp/tokens`. Include the opaque `grantRevision` from the exact entry reviewed for each grant. Read a raw collection’s value from the matching connection in `GET /api/v1/admin/connections` and a dataset’s value from `GET /api/v1/admin/datasets`. A dataset whose source has been replaced needs republication before granting access.

For example, to issue a reporting key for two dataset fields, substitute the reviewed dataset’s value in this request.

```json
{"label":"Order totals","grants":[{"datasetId":"order-amounts","fields":["orderId","sales"],"grantRevision":"<dataset-grant-revision>"}]}
```

A raw grant such as `{"connectionId":"shop","database":"sales","collection":"orders","grantRevision":"<connection-grant-revision>"}` permits direct access to every field in the collection. Missing or outdated grant revisions return HTTP 409 (`approval_required`) without issuing a key. Refresh the catalog and review the new definitions before resubmitting. HTTP 201 returns `token` and a one-time `secret`.

### Rotate reporting credentials

Owners can include a future RFC 3339 `expiresAt` when issuing a key, or send `{"expiresAt":"2030-01-01T00:00:00Z"}` to `PUT /api/v1/admin/tokens/{id}` for an active key. Success returns 204. Omitting expiration on initial issuance keeps the key undated.

`POST /api/v1/admin/tokens/{id}/rotate` accepts `{}` to preserve current grants and expiration. Optional `label`, `expiresAt` and `grants` set a replacement label, deadline or narrower scope. HTTP 201 returns `token` with `replaces` and a one-time `secret`. The original remains independently revocable.

For stale grants, review `staleGrants` from `GET /api/v1/admin/tokens` and the current definitions. Submit the full approved subset in `grants` and the returned `approval` value. A changed review or inactive key returns 409. Adding a namespace or dataset field returns 400. Unrelated grants still work on the original key. Call `DELETE /api/v1/admin/tokens/{id}` to revoke it after verification.

## Team accounts

Owners use the account’s `revision` from `GET /api/v1/admin/users` to update another member. Role, status and password changes replace this value.

| Request | JSON body |
| --- | --- |
| `PUT /api/v1/admin/users/{id}` | `{"role":"editor","disabled":false,"revision":"<reviewed-revision>"}` |
| `POST /api/v1/admin/users/{id}/reset-password` | `{"revision":"<reviewed-revision>"}` |

A missing or blank revision returns HTTP 400. A stale revision returns HTTP 409 even when the requested settings match the latest values. Refresh the account and review it before retrying.

Temporary passwords expire 24 hours after issuance, including bootstrap, recovery and resets. The account’s `temporaryPasswordExpiresAt` shows the UTC deadline, which also ends any pending password-change session. Reset any pre-upgrade temporary password without a deadline because it counts as expired.

## Query workspace

Owners and editors can preview and publish from the console. Send a JSON object with `connectionId`, `database`, `collection` and the literal read-only `pipeline` array to `POST /api/v1/admin/workspace/preview`. The result contains typed `fields`, up to 50 `rows` in field order and a `filterableFields` array of field names. The array can be empty. Only fields sampled consistently as strings, finite numbers or booleans qualify for suggested `$match` filters.

Both workspace preview and `POST /api/v1/admin/preview` sample up to 100 rows and return the first 50 normalized rows using managed chart ordering on physical collections. Public raw schema and query requests retain their existing ordering.

To publish, add a unique `id` to the same request and send it to `POST /api/v1/admin/workspace/open`. The gateway samples the pipeline, validates the declared output and creates a managed dataset. The catalog write has a separate five-second budget within the request deadline. A successful response is HTTP 201 with `datasetId` and `url`. Repeating the same publication returns its link with HTTP 200. Reusing an ID for a different definition returns HTTP 409. All console roles can retrieve a saved link with `GET /api/v1/admin/workspace/looker/{id}`. Opening the link requires a separate reporting grant to read fields and rows.

The public reporting origin accepts scoped reporting keys in `X-MLC-Token` on the connections, databases, collections, schema and query endpoints. The private gateway checks the key and current grants on each operation. [Team roles and password initialization](administration.md)

### Explain a workspace pipeline

Owners and editors can send the same JSON body as preview to `POST /api/v1/admin/workspace/explain`. Explain executes a bounded aggregation using the source database's `executionStats` verbosity. The response includes `documentsExamined`, `keysExamined`, `indexesUsed`, and `rowLimit`. Missing statistics are represented as `null`. Index details come from the executed plan. The gateway returns a summary and keeps the raw plan private. [Join and Explain example](query.md#join-two-collections-and-inspect-an-execution-plan)

## MCP transport and key management

`POST /mcp` serves Streamable HTTP JSON-RPC using the MCP key as an HTTP bearer credential. Clients negotiate a protocol version with `initialize`, then use `tools/list` and `tools/call`. The public reporting service forwards requests to the private gateway. Host the endpoint behind HTTPS for remote clients. [Tool arguments, permissions and examples](mcp.md)

| Owner endpoint | Request or result |
| --- | --- |
| `GET /api/v1/admin/mcp` | Returns `enabled` and the configured public `endpoint` when available. |
| `PUT /api/v1/admin/mcp` | Set `{"enabled":true}` or `false`. |
| `GET /api/v1/admin/mcp/tokens` | Lists key metadata. For unexpired, unrevoked keys, optional `staleGrants` identifies ineffective grants even when MCP is paused. If it contains every grant, the key has no current data access. |
| `POST /api/v1/admin/mcp/tokens` | Supply `label`, [reviewed grants](#issue-a-scoped-key), future RFC 3339 `expiresAt`, and optional booleans `allowDrafts` and `allowPublish`. The creation response includes the one-time `secret`. |
| `PUT /api/v1/admin/mcp/tokens/{id}` | Set a new future `expiresAt` on an active key. |
| `DELETE /api/v1/admin/mcp/tokens/{id}` | Revoke the key. |

Owners and editors can list the 50 newest drafts with `GET /api/v1/admin/workspace/drafts`, open one with `GET /api/v1/admin/workspace/drafts/{id}`, and discard it with `DELETE` on the same path. New list and detail records include `creatorId` (the public MCP key ID) and `expiresAt`. The gateway admits up to 10 active drafts per key and 50 per workspace. A distinct save at capacity returns a tool error with code `draft_quota`. New drafts expire after 30 days. The first save and identical retries return only `id` and `reviewUrl`. A retry preserves the original draft’s expiration while it exists.
