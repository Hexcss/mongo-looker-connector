#!/usr/bin/env python3
"""Verify four synthetic sales territories in the Terraform reference database."""
from benchmark_seed import sandbox_client

REGIONS = {"North": "Northern territory", "South": "Southern territory",
           "West": "Western territory", "Central": "Central territory"}


def main():
    from pymongo.errors import DuplicateKeyError, PyMongoError
    try:
        client, database = sandbox_client("mlc-reference")
        with client:
            regions = client[database]["regions"]
            for name, territory in REGIONS.items():
                expected = {"_id": name, "territory": territory}
                if regions.find_one({"_id": name}) is None:
                    try:
                        regions.insert_one(expected.copy())
                    except DuplicateKeyError:
                        pass  # Another seeder can insert the same row concurrently.
                if regions.find_one({"_id": name}) != expected:
                    raise SystemExit("Reference fixture conflict. Existing records were preserved.")
        print("Verified four synthetic regions in mlc-reference.regions.")
    except PyMongoError as err:
        raise SystemExit(f"Reference fixture failed ({type(err).__name__}, code {getattr(err, 'code', None)}).") from None


if __name__ == "__main__":
    main()
