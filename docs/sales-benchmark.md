# Sales dashboard benchmark

The hosted **Sales dashboard** runs five MongoDB aggregations against a synthetic November 2026 sales ledger. Its 10,000 orders total €1,524,015.36. The fixture contains 500 customers, 64 products and 20,000 order lines. Both lines of each order sum to the original amount in integer euro cents.

The period, shipping region and channel selectors add a MongoDB `$match` before grouping. The chart groups by day, the regional table groups by shipping region, and the customer table ranks customers by sales and joins the names of the top five. The category table groups lines by product before joining the catalog and summing each category. The latest-line table takes the five most recent lines and joins both their parent orders and catalog products. The chart’s **View daily figures** control exposes the same data as a table.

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

The gateway connection needs read access to `bench_orders`, `bench_customers`, `bench_products` and `bench_order_lines` in the same database. Sign in as a workspace editor or owner. When several databases expose these collections, choose one in **Data source**.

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

## Measure rendering and query time

With the sandbox seeded and the hosted console deployed, run the browser smoke against its HTTPS address. The existing operator launcher supplies a private browser session.

```sh
cd frontend
PROJECT_ID=your-sandbox OPERATOR_ACCOUNT=your-operator \
  HOSTED_CONSOLE_URL=https://your-console.run.app \
  MLC_SMOKE_BENCHMARK=1 MLC_BENCHMARK_SAMPLES=20 \
  node tests/hosted-smoke.js
```

For a loopback self-hosted console, sign in once and complete the initial password change. Supply a local editor or owner’s email and a private file containing that account’s current password.

```sh
cd frontend
BENCHMARK_CONSOLE_URL=http://localhost:8091 BENCHMARK_EMAIL=editor@example.org \
  BENCHMARK_PASSWORD_FILE=/path/to/private-password MLC_BENCHMARK_SAMPLES=20 \
  node tests/local-benchmark.js
```

The check verifies order counts, revenue and every displayed chart and table against independently computed fixture values. It measures the initial, unfiltered dashboard separately. Then it selects the final seven days, exercises the shipping region selector, alternates the online and retail channels, and reports nearest-rank p50 and p95 times for those channel changes. `queryMs` runs from the browser’s first dashboard API request until all five responses have been decoded. `renderMs` runs from navigation or a filter interaction until the expected figures are present and the browser has had an opportunity to paint. Both include the network path to the hosted console. The first navigation starts in an authenticated session and can reuse a warm service instance.

The results describe a single browser using the hosted console with this fixture size. Looker Studio has its own rendering and caching path. Measure a configured Looker report separately to include Apps Script, report charts and Google’s caches.

On December 11, 2026, a loopback self-hosted run using MongoDB 7 and Chromium measured **187 ms** for the five initial query responses and **388 ms** to display the unfiltered dashboard. Across 20 channel changes, query times were **101 ms p50 / 169 ms p95** and interaction-to-render times were **153 ms p50 / 225 ms p95**. The browser verified all chart values against the deterministic ledger.
