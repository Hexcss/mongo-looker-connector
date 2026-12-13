"""Check the owner's audit response without printing catalog or credential values."""
from datetime import datetime
import json
import re


def events(history, *forbidden):
    rows = history["events"]
    fields = {"time", "actorId", "action", "resourceId", "revision", "outcome", "requestId"}
    if set(history) != {"events", "retentionDays"} or not 1 <= history["retentionDays"] <= 365 or len(rows) > 100:
        raise RuntimeError("Unexpected audit history bounds")
    data = json.dumps(history)
    if any(value in data for value in forbidden):
        raise RuntimeError("Sensitive data found in audit history")
    previous = None
    for row in rows:
        if set(row) != fields or not re.fullmatch(r"[a-f0-9]{32}", row["requestId"]):
            raise RuntimeError("Unexpected audit fields or missing request ID")
        try:
            stamp = datetime.fromisoformat(row["time"].replace("Z", "+00:00"))
        except ValueError:
            raise RuntimeError("Invalid audit timestamp") from None
        if not stamp.tzinfo or (previous and previous < stamp):
            raise RuntimeError("Unexpected audit timestamp or ordering")
        previous = stamp
    return rows


def successful(rows, actor, action, resource, revision=None):
    matches = [row for row in rows if row["actorId"] == actor and row["action"] == action and
               row["resourceId"] == resource and row["outcome"] == "success" and row["revision"] and
               (revision is None or row["revision"] == revision)]
    if not matches:
        raise RuntimeError(f"No matching successful {action} event in audit history")
    return matches
