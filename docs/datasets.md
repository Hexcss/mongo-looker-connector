# Managed datasets

A managed dataset is a named, read-only view of a configured collection and any authorized collections joined by its saved pipeline. Its definition includes a MongoDB aggregation pipeline and an ordered list of output fields with fixed types. A report author can select the published fields their token permits. The gateway checks that every joined collection is still configured before serving a result, including a cache hit. Use `$unwind` and `$project` to publish scalar fields from joined records.

## Publish a view

Open **Datasets** in the administration console. Choose a source connection, database and collection. Enter the pipeline and declare the fields its output should have. For the sandbox orders, the following definition publishes a report-friendly name for the order ID.

```json
{
  "id": "order-amounts",
  "connectionId": "demo",
  "database": "mlc-sandbox",
  "collection": "orders",
  "pipeline": [
    {"$project": {"orderId": "$_id", "sales": "$amount", "orderedAt": 1}}
  ],
  "fields": [
    {"name": "orderId", "type": "TEXT"},
    {"name": "sales", "type": "NUMBER"},
    {"name": "orderedAt", "type": "YEAR_MONTH_DAY_SECOND"}
  ]
}
```

The fields and their order stay fixed across empty results, source additions and subsequent reads. A missing value returns null. A value incompatible with its declared type fails the query. Supported types are `TEXT`, `NUMBER`, `BOOLEAN` and `YEAR_MONTH_DAY_SECOND`. Use scalar output fields and normalize any mixed source types in the saved pipeline. Nested output paths use dots. Publication uses the gateway's [read-only pipeline rules](query.md).

## Validate a publication

**Validate report** runs an uncached chart query with every declared field. For the example above, open **Test report filters**, enter `orderId` in **Report fields**, add `{"sales":42}` under **Equality filters** and select `orderedAt` for 1 November 2026. Expect one matching row. The filter uses `sales` without displaying it. The optional test runs separately and its settings stay out of the saved dataset.

An empty result preserves the declared schema. Investigate empty results and fields missing or null in every row before relying on their types. A later source write can still change a result. The gateway checks again when saving, including publications from the workspace and MCP, and rejects incompatible values during subsequent reporting.

A mixed-type column can appear after the preview window. Normalize it in the source or project a consistently typed field. If the full chart exceeds [report limits](query.md#limits), group rows or narrow the saved pipeline. A test filter cannot hide an oversized unfiltered result. An explicit `$limit` changes the meaning of totals and is appropriate only when the report intentionally selects a subset.

## Grant access and connect a report

In **Access tokens**, select the dataset and the fields the recipient may read. For example, grant `orderId` and `sales` to an aggregate report and only `orderId` to a directory report. A dataset grant alone gives no access to the underlying collection. Issue a separate raw collection grant only to users who should query it directly.

In the installed Looker Studio connector, enter the reporting token and select **Published datasets → order-amounts**. Only granted fields appear in the schema. A granted date field also enables the connector's date-range control. Existing raw-collection data sources use their original selections. [Looker Studio setup](looker-studio.md)

For HTTP clients, use the standard schema and query endpoints with the same virtual namespace. This request filters the published output and preserves the requested column order.

```json
{
  "connectionId": "@datasets",
  "database": "published",
  "collection": "order-amounts",
  "fields": ["sales", "orderId"],
  "filters": {"sales": 42}
}
```

With the example definition and a grant for both fields, the response contains `[[42,"order-001"]]`. Equality filters and UTC date ranges operate on published fields after the saved pipeline. Field restrictions also apply to filter and date fields. The reporting client can submit an empty pipeline or the connector's standard ascending `_id` sort. Define transformations in the published pipeline.

Text equality compares the UTF-8 bytes of native BSON strings, including case and accents. The saved pipeline continues to use its collection collation. The scalar `filters` object accepts BSON strings for text equality. ObjectIDs and Decimal128 values render as text in a report but retain their BSON types in the saved output, so a scalar string predicate matches neither. Use JSON numbers within the range −9,007,199,254,740,991 through 9,007,199,254,740,991 for numeric equality. Date equality accepts an exact UTC timestamp in `YYYYMMDDhhmmss` format with zero milliseconds. A BSON date with nonzero milliseconds renders at second precision and retains its full instant for scalar equality. Use `dateRange` to select whole UTC days. Multiple equality filters must all match. Looker Studio fetches wide charts in separate field batches. The gateway preserves the publisher’s sort priority and breaks ties with the source or group ID and the positions of unwound elements. A projection can remove the ID from the published output. MongoDB permits 32 sort keys. In chart mode use at most 31 publisher keys, or include the current unique source/group `_id` while it still defines the row identity. A 32-key sort with no room for a tie-breaker reports its stage number when the chart runs. For joined datasets, chart reads order foreign matches by ID using MongoDB’s `$sortArray` operator (MongoDB 5.2 or newer). Concurrent writes to the source during a refresh can still change results between requests.

## Edit, republish and revoke

Editing or deleting a dataset requires its latest revision. A concurrent edit returns HTTP 409 so the operator can reload first. Republishing issues a new revision. [Review and replace the affected grants](administration.md#rotate-a-reporting-token) for that revision, including when a deleted ID is reused. Rotating a managed source credential also requires the administrator to review and republish the dataset against the current source before granting access again.

## Cache behavior

The gateway authenticates every request and checks the live grant, dataset revision and source access before looking up a cached result. Each reporting token has its own cache entries. The key distinguishes the selected fields and their order, permitted fields, filters, date range and pipeline options. A denied request cannot reuse an authorized result.

Successful managed dataset queries report `X-MLC-Cache: MISS` or `HIT`. Entries live for up to 60 seconds from insertion. During that interval a report can see an earlier value after an ordinary source-data change. Revocation, dataset changes and removal of source access take effect on the next request even when its rows are cached. The cache lives in the gateway process, with a limit of 64 entries and 8 MiB of result payloads. A cold start, eviction or routing to another instance can produce an earlier miss.

Looker Studio runs its own cache. Revoking a gateway token blocks new gateway reads. Results already fetched by a report can remain visible according to its data freshness settings. To exercise the gateway directly, run the [sandbox cache verification](../deploy/sandbox/dataset_smoke.py).
