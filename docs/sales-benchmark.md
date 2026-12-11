# Sales benchmark fixture

The synthetic November 2026 ledger contains **10,000 orders totaling €1,524,015.36**, 500 customers, 64 products and 20,000 order lines. Both lines of each order sum to the original amount in integer euro cents. Use the fixture to validate report totals and exercise joins in the pipeline workspace.

To inspect this three-collection query, select **bench_order_lines** in **Pipeline workspace**, paste the pipeline below and choose **Explain**. It finds online line items from the final week, then resolves the five selected records to order regions and product categories.

```json
[
  {"$match": {"fixtureVersion": "sales-v1", "channel": "web", "day": {"$gte": 24}}},
  {"$sort": {"day": -1, "_id": -1}},
  {"$limit": 5},
  {"$lookup": {"from": "bench_orders", "localField": "orderId", "foreignField": "_id", "as": "sale"}},
  {"$unwind": "$sale"},
  {"$lookup": {"from": "bench_products", "localField": "productId", "foreignField": "_id", "as": "product"}},
  {"$unwind": "$product"},
  {"$project": {"day": 1, "lineCents": 1, "region": "$sale.region", "category": "$product.category"}}
]
```

## Load the fixture

The gateway connection needs read access to `bench_orders`, `bench_customers`, `bench_products` and `bench_order_lines` in the same database.

Run the seed script with Python 3 and PyMongo installed. For a sandbox already provisioned with the project’s Terraform, use the signed-in operator account.

```sh
PROJECT_ID=your-sandbox OPERATOR_ACCOUNT=your-operator \
  python3 deploy/sandbox/benchmark_seed.py --sandbox
```

For native MongoDB, supply the seeding URI through `BENCHMARK_MONGODB_URI` in the process environment and choose the fixture database. Its seeding identity needs read and insert access to the four collections. The gateway continues to use its read-only identity.

```sh
python3 deploy/sandbox/benchmark_seed.py --database analytics
```

The script compares every synthetic document with the expected fixture. A rerun fills missing records after an interruption. If an existing document conflicts with the expected values, the script reports a conflict and leaves that document intact.

## Historical gateway console timings

The v0.9.0 gateway console rendered daily sales, regional totals, top customers, product categories and recent line items. The tagged release preserves its [browser benchmark](https://github.com/Hexcss/mongo-looker-connector/blob/v0.9.0/frontend/tests/hosted-benchmark.js) and [run instructions](https://github.com/Hexcss/mongo-looker-connector/blob/v0.9.0/docs/sales-benchmark.md).

On December 11, 2026, a single Chromium session using loopback MongoDB 7 measured **187 ms** for the five initial query responses and **388 ms** to display the unfiltered gateway dashboard. Across 20 channel changes, query times were **101 ms p50 / 169 ms p95** and interaction-to-render times were **153 ms p50 / 225 ms p95**. The browser verified each displayed value against the ledger. [Sandbox measurements and release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.9.0)

Measure Looker Studio in the report itself, from a viewer's filter selection until its charts display the expected filtered values. Record simultaneous viewers, samples, initial loads and subsequent changes separately so readers can interpret the results.
