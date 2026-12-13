"""Attach owner inventory revisions to first-time grants for controlled fixtures."""


def reviewed_grants(grants, fetch):
    """Snapshot each inventory once. A changed definition must fail issuance, never auto-retry."""
    inventories = {}
    reviewed = []
    for grant in grants:
        resource, field = ("datasets", "datasetId") if "datasetId" in grant else ("connections", "connectionId")
        if resource not in inventories:
            inventories[resource] = {item["id"]: item.get("grantRevision") for item in fetch(resource)[resource]}
        revision = inventories[resource].get(grant[field])
        if not revision:
            raise RuntimeError("Missing or stale grant definition. Check the owner inventory.")
        reviewed.append(dict(grant, grantRevision=revision))
    return reviewed
