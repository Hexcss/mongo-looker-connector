# Audit history

The catalog stores sensitive changes separately from request logs. Each record has a UTC timestamp, an opaque actor or key ID, a registered action, a resource ID and revision on success, an outcome and a gateway-generated request ID. Never put secrets in resource IDs.

## Storage and retention

The initial retention period is 90 days. An owner may select 1 through 365 days. The policy in `settings/auditRetention` applies to subsequent events. Existing records keep their original expiration. Reducing the period cannot erase evidence of an earlier action, and extending it cannot revive an expired event.

- MongoDB creates a TTL index on `auditEvents.expiresAt` and an index for descending time when the catalog opens.
- Firestore uses the Terraform TTL policy on the same field and the default single-field index on `time`. If provisioning a catalog manually, enable that TTL policy before use.
- Both stores hide expired events even while background deletion is pending. The console reads at most 100 recent events per request. A Firestore page may temporarily contain fewer when expired entries await deletion.
- Catalog snapshots follow the backup policy. Restoring one also restores its retention setting and the history captured in that snapshot. Restrict backup access and verify policy after recovery. Keep an independent log archive if you need records that survive catalog loss or administrator changes to the database.
