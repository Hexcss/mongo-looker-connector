# Audit history

The catalog stores sensitive changes separately from request logs. Each record has a UTC timestamp, an opaque actor or key ID, a registered action, a resource ID and revision on success, an outcome and a gateway-generated request ID. Never put secrets in resource IDs.

## Storage and retention

The initial retention period is 90 days. An owner may select 1 through 365 days. The policy in `settings/auditRetention` applies to subsequent events. Existing records keep their original expiration. Reducing the period cannot erase evidence of an earlier action, and extending it cannot revive an expired event.

- MongoDB creates a TTL index on `auditEvents.expiresAt` and an index for descending time when the catalog opens.
- Firestore uses the Terraform TTL policy on the same field and the default single-field index on `time`. If provisioning a catalog manually, enable that TTL policy before use.
- Both stores hide expired events even while background deletion is pending. The console reads at most 100 recent events per request. A Firestore page may temporarily contain fewer when expired entries await deletion.
- Catalog snapshots follow the backup policy. Restoring one also restores its retention setting and the history captured in that snapshot. Restrict backup access and verify policy after recovery. Keep an independent log archive if you need records that survive catalog loss or administrator changes to the database.

## Trace a change

Use the owner account or the verified deployment operator. Finish any required password change first. Viewers, editors, reporting credentials and MCP credentials cannot inspect or change retention.

`GET /api/v1/admin/audit` returns the newest records first. The response includes the retention setting, even when the history is empty.

```json
{
  "events": [
    {
      "time": "2026-01-19T13:03:21Z",
      "actorId": "operator",
      "action": "reporting.rotate",
      "resourceId": "1fa212e99a7c12f05dbedbda37148c88",
      "revision": "23f303a67d924045a071cc0b19f30887",
      "outcome": "success",
      "requestId": "4227b9f4b812ce6899b9f16a695f613f"
    }
  ],
  "retentionDays": 90
}
```

`PUT /api/v1/admin/audit` accepts a JSON body such as `{"retentionDays":30}` and returns HTTP 204. Use the same session and `X-MLC-Request: console` header as other console mutations. The change itself is recorded under the previous retention policy.

| Action | How to read the record |
| --- | --- |
| `user.bootstrap`, `user.create`, `user.update`, `user.reset_password`, `user.password` | Account ID and resulting revision. Updates include role changes and disablement. Match the ID against the user inventory. |
| `reporting.issue`, `reporting.rotate`, `reporting.expiry`, `reporting.revoke` | Reporting key ID. For rotation the resource is the original key ID and the revision identifies its replacement. Check both keys during cutover. |
| `connection.create`, `connection.update`, `connection.delete` | Connection ID and revision. Updates include changes to the database credential. |
| `dataset.create`, `dataset.update`, `dataset.delete`, `workspace.publish`, `mcp.publish` | Dataset ID and revision. An idempotent retry can reference the same revision. Deletions record the revision removed. |
| `mcp.update`, `mcp.issue`, `mcp.expiry`, `mcp.revoke` | MCP setting and enabled state, or the affected agent key ID. |
| `mcp.draft`, `draft.delete` | Draft ID. |
| `audit.retention` | New retention period in days. |

The actor is an opaque account ID, `operator` for the shared deployment identity, or the scoped MCP key ID. For MCP, find a successful `mcp.publish` and match its actor to the resource ID of `mcp.revoke`. Revocation leaves the earlier publication intact. When a resource has no version, the request ID identifies the change. Search gateway request logs for the corresponding `request_id`. Avoid sharing raw histories outside the operator team.

## Failure handling

A sensitive operation first creates a durable `pending` record. If that fails, the gateway refuses the operation with `audit_unavailable`. A successful operation records the affected resource. A failed operation records `failure` and omits untrusted target values. If an outcome cannot be written, the attempt stays pending. Check the current resource and the gateway log for `audit_incomplete` with that request ID before retrying. The two writes are separate, so treat a pending outcome as unknown.

Only authorized requests that reach a change handler are recorded. For authentication failures, denied requests and read-only queries, use request logs. The audit history excludes request bodies, passwords, bearer values, session cookies, query text and result rows. Disabling an account invalidates its sessions. Review and revoke any separately issued reporting or agent keys as part of offboarding.
