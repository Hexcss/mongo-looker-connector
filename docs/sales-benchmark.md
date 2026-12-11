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

## Looker Studio report

The private sandbox sales report uses `november-sales-overview`. Two scorecards show gross euro revenue and order count. Daily sales appear in a bar chart and a table, and a channel breakdown shows revenue from web, retail and partner orders. Region and channel controls filter the page. The full November report showed **10,000 orders and €1,524,015.36**. [Publish and validate the report data source](looker-studio.md#sandbox-sales-data-source)

### Concurrent filter changes

Four tabs viewed the report through **one signed-in Google account** using viewer credentials. All 32 regional filter changes produced the expected values. In the first four simultaneous interactions, the median time to verified chart values was **3.11 s**. Across the next 28, the median was **1.02 s** and p95 was **1.23 s**. The first wave began with the report already open. Looker Studio's cache state was unknown. Multiple signed-in viewer identities and initial page load remain unmeasured.

| Interactions | Samples | Visible values, median | Visible values, p95 | Screenshot complete, median | Screenshot complete, p95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| First wave | 4 | 3,109.5 ms | 3,202 ms | 3,224.5 ms | 3,290 ms |
| Subsequent waves | 28 | 1,024.5 ms | 1,234 ms | 1,149 ms | 1,327 ms |

Reproduce the test on a private copy of the report with four viewer tabs.

1. Publish the data source and set the report range to **November 1–30, 2026**. Set `firstOrderAt` to **Day** granularity and use **Sum** for both numeric fields. Use the same data source for all charts and controls.
2. Open four viewer tabs, leave the channel control on all channels and wait for every chart to load. Prepare the region dropdown in each tab. In the first wave select **Only** for North, Central, South and West in tabs 1–4, respectively. Rotate this list one place left for each subsequent wave.
3. Dispatch the four selections together and start each timer at dispatch. In this run the four clicks in every wave were issued within 1 ms. After each dropdown closes, check the visible order count and gross revenue, all three channel revenues and the first three daily revenue values against the fixture. Record elapsed time when those values match together. Take a screenshot and record its completion as a conservative visual upper bound. Wait for all four tabs before the next wave.
4. Repeat for eight waves. Compute medians from the middle pair of ordered samples and use nearest rank for p95. Report the first wave and subsequent waves separately.

| November region filter | Orders | Gross revenue | Web | Retail | Partner |
| --- | ---: | ---: | ---: | ---: | ---: |
| North | 2,502 | €381,299.26 | €128,033.09 | €127,214.08 | €126,052.09 |
| Central | 2,498 | €379,723.52 | €127,375.68 | €126,687.70 | €125,660.14 |
| South | 2,498 | €380,893.00 | €125,390.93 | €128,787.48 | €126,714.59 |
| West | 2,502 | €382,099.58 | €127,587.66 | €125,325.69 | €129,186.23 |

Applying **North** and **web** together displayed 838 orders, €128,033.09 and a single channel row. The first three daily amounts were €3,813.78, €5,725.15 and €4,747.72. For each visible daily value, sum `amountCents` for the selected day, region and channels across the seeded orders, then divide by 100. The publisher checks all 360 day, region and channel totals against these orders. [Fixture generator](../deploy/sandbox/benchmark_seed.py) · [Sales dataset verification](../deploy/sandbox/sales_report.py)

Each cell below gives **visible values / screenshot complete** in milliseconds.

| Wave | Tab 1 | Tab 2 | Tab 3 | Tab 4 |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 3202 / 3290 | 3079 / 3191 | 3140 / 3258 | 3077 / 3183 |
| 2 | 1218 / 1320 | 1234 / 1320 | 1233 / 1327 | 1251 / 1347 |
| 3 | 1094 / 1180 | 1230 / 1311 | 1216 / 1290 | 1176 / 1264 |
| 4 | 1065 / 1154 | 1174 / 1265 | 1160 / 1253 | 1092 / 1192 |
| 5 | 1025 / 1147 | 1090 / 1173 | 1006 / 1148 | 1024 / 1150 |
| 6 | 962 / 1077 | 919 / 1047 | 995 / 1084 | 928 / 1054 |
| 7 | 907 / 990 | 915 / 992 | 845 / 959 | 876 / 979 |
| 8 | 924 / 1020 | 870 / 980 | 957 / 1043 | 931 / 1035 |

### Reporting API latency

A separate benchmark issued four dataset-scoped credentials and queried the public reporting endpoint over fresh HTTPS connections. Each request fetched `firstOrderAt`, `orders` and `revenueEUR` for one region across November. Each of four concurrent readers queried every region and immediately repeated each selection. The timer covered connection setup through the final response byte. The largest difference between request start times within a wave was 0.48 ms.

| Observed gateway cache header | Requests | p50 | p95 | Range |
| --- | ---: | ---: | ---: | ---: |
| `MISS` | 16 | 380 ms | 551 ms | 288–551 ms |
| `HIT` | 16 | 239 ms | 305 ms | 198–305 ms |

Both API percentiles use nearest rank. All 32 responses contained the expected 90 daily and channel rows for their region. The four temporary credentials were revoked and each subsequently received HTTP 401. Apps Script, Looker Studio and browser rendering are outside this timing boundary.

## Historical gateway console timings

The v0.9.0 gateway console rendered daily sales, regional totals, top customers, product categories and recent line items. The tagged release preserves its [browser benchmark](https://github.com/Hexcss/mongo-looker-connector/blob/v0.9.0/frontend/tests/hosted-benchmark.js) and [run instructions](https://github.com/Hexcss/mongo-looker-connector/blob/v0.9.0/docs/sales-benchmark.md).

On December 11, 2026, a single Chromium session using loopback MongoDB 7 measured **187 ms** for the five initial query responses and **388 ms** to display the unfiltered gateway dashboard. Across 20 channel changes, query times were **101 ms p50 / 169 ms p95** and interaction-to-render times were **153 ms p50 / 225 ms p95**. The browser verified each displayed value against the ledger. [Sandbox measurements and release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.9.0)
