#!/usr/bin/env python3
"""Install and verify a deterministic sales workload in dedicated collections."""
import argparse
from datetime import datetime
import json
import os
import subprocess


FIXTURE = "sales-v1"
ORDER_COUNT = 10_000
CUSTOMER_COUNT = 500
PRODUCT_COUNT = 64
REGIONS = ("North", "Central", "South", "West")
CHANNELS = ("web", "retail", "partner")
CATEGORIES = ("Accessories", "Apparel", "Electronics", "Garden", "Home", "Office", "Sports", "Travel")


def customer(i):
    return {"_id": f"bench-client-{i:04d}", "fixtureVersion": FIXTURE, "name": f"Account {i:03d}"}


def order(i):
    day = 1 + (i // 19 + i % 17) % 30
    buyer = 1 + (i * 71 + i // 43) % CUSTOMER_COUNT
    return {
        "_id": f"bench-order-{i:05d}", "fixtureVersion": FIXTURE,
        "day": day, "orderedAt": datetime(2026, 11, day, i % 24, i % 60),
        "amountCents": 500 + (i * 127 + buyer * 37) % 29_500,
        "customerId": f"bench-client-{buyer:04d}", "region": REGIONS[(buyer + i // 13) % 4],
        "channel": CHANNELS[i % 3],
    }


def product(i):
    return {"_id": f"bench-product-{i:03d}", "fixtureVersion": FIXTURE,
            "sku": f"SKU-{i:03d}", "category": CATEGORIES[(i - 1) % len(CATEGORIES)]}


def order_line(i):
    index = (i + 1) // 2
    sale = order(index)
    position = (i - 1) % 2
    sku = 1 + (index * 11 + index // 13 + position * 23) % PRODUCT_COUNT
    first_cents = sale["amountCents"] * (40 + index % 21) // 100
    return {
        "_id": f"bench-line-{i:05d}", "fixtureVersion": FIXTURE, "orderId": sale["_id"],
        "productId": f"bench-product-{sku:03d}", "day": sale["day"], "channel": sale["channel"],
        "region": sale["region"], "lineCents": first_cents if position == 0 else sale["amountCents"] - first_cents,
    }


def ensure(collection, make, count):
    from pymongo.errors import BulkWriteError
    wanted = {doc["_id"]: doc for doc in (make(i) for i in range(1, count + 1))}

    def missing_documents():
        missing = dict(wanted)
        with collection.find({"fixtureVersion": FIXTURE}).batch_size(500) as records:
            for doc in records:
                if missing.pop(doc["_id"], None) != doc:
                    raise SystemExit(f"Benchmark fixture conflict in {collection.name}. Existing records were preserved.")
        return list(missing.values())

    missing = missing_documents()
    for offset in range(0, len(missing), 200):
        try:
            collection.insert_many(missing[offset:offset + 200], ordered=False)
        except BulkWriteError as err:
            # Concurrent seeders can insert the same ID. Verify complete documents below.
            problems = err.details.get("writeErrors", [])
            if not problems or any(e.get("code") != 11000 for e in problems) or err.details.get("writeConcernErrors"):
                raise
    if missing and missing_documents():
        raise SystemExit(f"Missing benchmark records or conflicting IDs in {collection.name}. Existing records were preserved.")


def sandbox_client(database="mlc-sandbox"):
    from pymongo import MongoClient
    project = os.environ["PROJECT_ID"]
    account = os.environ["OPERATOR_ACCOUNT"]
    region = os.environ.get("TF_VAR_region", "europe-west1")

    def gcloud(*args):
        return subprocess.check_output(["gcloud", *args, f"--project={project}", f"--account={account}"], text=True).strip()

    info = json.loads(gcloud("firestore", "databases", "describe", f"--database={database}", "--format=json"))
    if (info["name"] != f"projects/{project}/databases/{database}" or info["locationId"] != region
            or info["databaseEdition"] != "ENTERPRISE" or info["mongodbCompatibleDataAccessMode"] != "DATA_ACCESS_MODE_ENABLED"):
        raise SystemExit("Selected database differs from the Terraform sandbox.")
    uri = (f"mongodb://{info['uid']}.{region}.firestore.goog:443/{database}"
           "?loadBalanced=true&tls=true&retryWrites=false&authMechanism=PLAIN&authSource=$external")
    return MongoClient(uri, username="access_token", password=gcloud("auth", "print-access-token"),
                       serverSelectionTimeoutMS=15_000, timeoutMS=45_000), database


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--sandbox", action="store_true", help="use the Terraform sandbox and signed-in gcloud account")
    mode.add_argument("--database", help="native MongoDB database to seed, using BENCHMARK_MONGODB_URI")
    args = parser.parse_args()
    from pymongo import MongoClient
    from pymongo.errors import PyMongoError
    try:
        if args.sandbox:
            client, database = sandbox_client()
        else:
            uri = os.environ.get("BENCHMARK_MONGODB_URI")
            if not uri:
                parser.error("--database requires BENCHMARK_MONGODB_URI")
            client, database = MongoClient(uri, serverSelectionTimeoutMS=15_000, timeoutMS=90_000), args.database
        with client:
            db = client[database]
            ensure(db.bench_customers, customer, CUSTOMER_COUNT)
            ensure(db.bench_orders, order, ORDER_COUNT)
            ensure(db.bench_products, product, PRODUCT_COUNT)
            ensure(db.bench_order_lines, order_line, ORDER_COUNT * 2)
        total = sum(order(i)["amountCents"] for i in range(1, ORDER_COUNT + 1))
        lines_total = sum(order_line(i)["lineCents"] for i in range(1, ORDER_COUNT * 2 + 1))
        if lines_total != total:
            raise SystemExit("Order and line amounts do not reconcile.")
        print(f"Verified {ORDER_COUNT} orders, {CUSTOMER_COUNT} customers, {PRODUCT_COUNT} products, "
              f"{ORDER_COUNT * 2} order lines and {total} euro cents.")
    except PyMongoError as err:
        # A driver's bulk error can include full documents or connection details.
        raise SystemExit(f"MongoDB benchmark seed failed ({type(err).__name__}, code {getattr(err, 'code', None)}).") from None


if __name__ == "__main__":
    main()
