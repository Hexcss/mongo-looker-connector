"""Verify one four-tab Looker Studio run against the sales seed. Read JSON from stdin."""
from functools import lru_cache
import json
from math import ceil
from statistics import median
import sys

from benchmark_seed import CHANNELS, ORDER_COUNT, REGIONS, order


@lru_cache(maxsize=5)
def expected(region):
    """Count directly from the synthetic orders, independently of gateway aggregation."""
    channels = {name: [0, 0] for name in CHANNELS}
    daily = [0] * 30
    orders = 0
    for i in range(1, ORDER_COUNT + 1):
        sale = order(i)
        if region and sale["region"] != region:
            continue
        orders += 1
        counts = channels[sale["channel"]]
        counts[0] += 1
        counts[1] += sale["amountCents"]
        daily[sale["day"] - 1] += sale["amountCents"]
    return (orders, sum(daily), *(n for pair in channels.values() for n in pair), *daily[:3])


def distribution(values):
    return {"median": median(values), "p95": sorted(values)[ceil(len(values) * .95) - 1]}


def check(waves):
    if not isinstance(waves, list) or len(waves) != 9:
        raise ValueError("Expected first load and eight filter waves.")
    groups = {"load": [], "first": [], "repeat": []}
    for wave, samples in enumerate(waves):
        if not isinstance(samples, list) or len(samples) != 4:
            raise ValueError(f"Wave {wave} needs four simultaneous tabs.")
        group = "load" if wave == 0 else "first" if wave == 1 else "repeat"
        for tab, row in enumerate(samples):
            region = REGIONS[(wave - 1 + tab) % 4] if wave else None
            if (not isinstance(row, list) or len(row) != 16 or row[:2] != [tab, region]
                    or any(type(n) is not int for n in [row[0], *row[2:]])):
                raise ValueError(f"Wave {wave}, tab {tab} is missing, out of order or incomplete.")
            offset, visible, capture = row[2:5]
            if not (0 <= offset <= 100 and 0 < visible <= capture):
                raise ValueError(f"Invalid dispatch or elapsed times at wave {wave}, tab {tab}.")
            if tuple(row[5:]) != expected(region):
                raise ValueError(f"Incorrect scorecards, channels or daily sales at wave {wave}, tab {tab}.")
            groups[group].append((offset, visible, capture))
        if max(row[2] for row in samples) >= min(row[2] + row[3] for row in samples):
            raise ValueError(f"Tab measurements did not overlap at wave {wave}.")
    report = {}
    for name, samples in groups.items():
        offsets, visible, capture = zip(*samples)
        target = {"load": 30000, "first": 35000, "repeat": 5000}[name]
        report[name] = {
            "n": len(samples), "max_dispatch_ms": max(offsets),
            "visible_ms": distribution(visible), "capture_ms": distribution(capture),
            "passed": max(visible) <= 35000 and distribution(visible)["p95"] <= target,
        }
    report["passed"] = all(group["passed"] for group in report.values())
    return report


if __name__ == "__main__":
    try:
        result = check(json.load(sys.stdin))
    except ValueError as exc:
        sys.exit(f"Invalid viewer run: {exc}")
    print(json.dumps(result, indent=2))
    sys.exit(0 if result["passed"] else 1)
