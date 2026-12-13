# Self-host the gateway and console

## Install a release

Use the checkout for the release on Linux/amd64 with Python 3.10+, Docker Engine and the Docker Compose plugin. Run the commands from the repository root as the same host user. For production, obtain the Docker archive and its trusted `SHA256SUMS` from the [release](https://github.com/Hexcss/mongo-looker-connector/releases). Keep them in the same directory with their original filenames. To rehearse an upcoming version, follow the [candidate build instructions](#test-a-candidate).

```sh
archive="$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz"
python3 deploy/selfhost/init.py --owner admin@example.org --archive "$archive"
```

Open [the console](http://localhost:8091/). Read the initial owner password from the path printed by the installer, sign in, and choose a new password. You can then remove the initial password file. The **Team members** page lets owners create individual accounts, assign roles, and reset member passwords. The installation works without a Google operator account.

All temporary passwords, including the initial owner and recovery passwords, expire after **24 hours**. Share each privately. Change it within that window, even if a sign-in session has already started. A temporary password can start more than one restricted session until it changes or expires. Permanent passwords keep working across upgrades. Temporary passwords issued before v0.16.1 have no expiry timestamp and must be reset. Review unused accounts and disable any that no longer need access. For an expired member credential use **Team members → Reset password**. For the primary owner run `python3 deploy/selfhost/init.py recover-owner` as described below.

The installer checks the archive against the checksum file before importing it. Use `--checksums PATH` for a separate trusted copy. Both services run the same immutable local image ID. Docker pulls the pinned MongoDB 7 image if needed. No sample connection, reporter or data is provisioned. Use **Connections** to add your own read-only source. To trust a private CA for source connections, add `--ca-file PATH` with public PEM certificates during first installation.

Run `python3 deploy/selfhost/init.py up` to restart. The default private state directory is `~/.local/share/mongo-looker-connector`. If you choose `--state-dir PATH`, use the same absolute path on every command. This path determines the Compose project and volume. To change loopback ports use `up --console-port 8091 --gateway-port 8092`. To reload a missing local image, repeat `up --archive "$archive"` with the identical release. Keep the prior image available until you have tested rollback.

## Try the demo

Use a separate state directory and ports if the production stack is already running. This mode builds the checkout locally.

```sh
python3 deploy/selfhost/init.py --demo --owner admin@example.org \
  --state-dir "$HOME/.local/share/mlc-demo" --console-port 8191 --gateway-port 8192
```

In the [demo console](http://localhost:8191/) select the **sample** connection and the **analytics.orders** collection. This pipeline returns the largest order in the two-row fixture.

```json
[{"$sort":{"amount":-1}},{"$limit":1}]
```

The demo also includes `analytics.shipping_zones`, with matching `_id` values and a scalar `region`. Join it to `analytics.orders` in **Pipeline workspace** and use **Explain** to inspect index use. The native sample uses `order-1001` and an amount of `42.5`. Existing installations retain the collection permissions configured by their owners.

## Publish to Looker Studio

Apps Script needs an HTTPS URL reachable from Google's servers. Terminate TLS at a reverse proxy and forward the public hostname to the console's loopback port. Preserve the original Host header. For example, this Caddyfile serves both browser sessions and scoped reporting API requests.

```caddyfile
reports.example.org {
    reverse_proxy 127.0.0.1:8091
}
```

Configure the generic Apps Script connector's trusted gateways as described in [the connector guide](../../docs/looker-studio.md#use-a-gateway-url-and-reporting-key). Configure the matching deployment ID and public console origin when starting the stack.

```sh
MLC_LOOKER_CONNECTOR_ID='your-deployment-id' \
MLC_LOOKER_GATEWAY_ORIGIN='https://reports.example.org' \
python3 deploy/selfhost/init.py
```

The installer remembers these settings, `MLC_MCP_ORIGIN`, `MLC_TRUSTED_PROXY_IP` and the selected ports. Omit them to reuse the saved values on restart. Set both Looker variables to empty strings on `up` to clear the handoff. A data source needs a reporting token authorized for the published dataset. The editor, preview and user administration work without a public URL.

## Storage and recovery

The installer creates a dedicated **mlc_gateway** MongoDB database with a database-scoped read/write identity for metadata. It stores managed connections, ordered pipeline JSON, published schemas, reporting-token hashes and grants, account password hashes, and expiring browser sessions. Managed source URIs use AES-256-GCM and a host-held key. MongoDB stays on the Compose network. The browser console and gateway bind to loopback ports 8091 and 8092 respectively.

### Back up the installation

Schedule downtime. Start with all three services running. Use two new paths outside the checkout in existing, private parent directories. The database archive contains the Compose MongoDB volume. External source databases and Google reports need their own backups. The private state copy contains database credentials and the matching encryption key. Protect both destinations and store them separately.

```sh
snapshot="$HOME/backups/mlc-before-upgrade.tar.gz"
private="$HOME/private-vault/mlc-before-upgrade"
python3 deploy/selfhost/init.py backup --backup "$snapshot" --state-backup "$private"
```

The installer checks the MongoDB version, stops the writers, confirms MongoDB exited cleanly, takes a cold snapshot and starts the services again. Only use a completed pair with `snapshot.json` in the private copy. If backup fails, check the reported phase and service status before retrying with new paths. If the running MongoDB version differs from the pinned restore version, take a compatible database backup using your existing tooling before upgrading. Keep the matching state with each generation of backups.

### Upgrade and roll back

Upgrade directly from **v0.16.0, v0.15.0, v0.14.0, v0.13.0 or v0.12.0** using the v0.16.1 checkout and your **original state path**. Take a backup with the old services running. On v0.12.0 the installer reads their image ID, ports and handoff settings during that first backup. Check that the backup completed before upgrading. The catalog format, demo data if present, existing grants and undated reporting keys carry over.

```sh
python3 deploy/selfhost/init.py upgrade --archive "$archive"
curl --fail http://127.0.0.1:8092/version
```

Sign in and compare an existing report's schema, result order and allowed fields. Test a revoked key too. If a rollout stops between services, retry the same upgrade or run `python3 deploy/selfhost/init.py rollback`. The journal blocks unrelated maintenance until recovery. Rollback switches both services back to their recorded image. Catalog edits made since the upgrade remain in place. Use a snapshot for data recovery.

### Recover the primary owner

From the installation host, run `python3 deploy/selfhost/init.py recover-owner`. This stops the serving processes, resets the existing primary owner and invalidates that account's sessions. Use the owner-only `recovery-password` file to sign in, change the password immediately and remove the file. Normal starts preserve the account. The command needs the original state and functioning catalog. It provides no remote password reset route.

### Rotate the catalog encryption key

Back up first. Run `python3 deploy/selfhost/init.py rotate-key` during a maintenance window. The installer stops both services while re-encrypting managed source URIs. The source passwords, connection generations and dataset grants remain unchanged. After an interruption keep **both** `encryption-key` and `encryption-key.next` and retry the command. The new key replaces the host file only after the catalog confirms success. Verify a report and take a new backup.

### Restore on another host

Keep the destination isolated from public traffic. Copy the trusted v0.16.1 release, database archive and private backup to the new host. This installer accepts matching backup pairs from v0.12.0, v0.13.0, v0.14.0, v0.15.0 or v0.16.0 with the same pinned MongoDB image. Use a new state path and unused ports. The installer verifies the two halves, creates a new volume and checks the owner and encryption key before enabling the console.

```sh
python3 deploy/selfhost/init.py restore --archive "$archive" \
  --backup "$snapshot" --state-backup "$private" \
  --state-dir "$HOME/.local/share/mlc-restored" --console-port 8291 --gateway-port 8292
```

**Recovery deliberately revokes access that may have changed since the snapshot.** All reporting and MCP keys are revoked, MCP is disabled, sessions, tickets and agent drafts are cleared, and secondary accounts are disabled with their old passwords invalidated.

1. Sign in as the owner with `recovery-password`, change it and remove the file.
2. Review restored source credentials, network settings, memberships and grants. Reconcile changes made after the snapshot.
3. In **Team members**, edit each approved account and set its status to **Enabled**. The previous password remains invalid. Choose **Reset password** and share the new temporary password privately.
4. Issue replacement keys with reviewed grants, update reporting clients and compare the exact report results before redirecting traffic.

If restore fails, leave that project offline. The `restoring` marker blocks ordinary startup. Correct the cause and restore the original pair to a fresh path. Keep the original installation and backups intact.

### External MongoDB catalog

The Compose lifecycle commands above manage the bundled catalog. For an external catalog, use the database operator's own backup and restore process.

For a dedicated existing MongoDB server, configure `MLC_CONTROL_MONGO_DATABASE`, `MLC_CONTROL_MONGO_URI_FILE`, and `MLC_CONTROL_MONGO_KEY_FILE` on the gateway. Give its identity read/write access only to the named control database, including index creation. The key file contains a standard base64-encoded 32-byte random key. To bootstrap, run the gateway binary once with `init-owner` and two additional files, `MLC_OWNER_EMAIL_FILE` and `MLC_OWNER_PASSWORD_FILE`. Configure the console service with `MLC_STANDALONE_UPSTREAM` pointing to the gateway's internal origin. Use TLS for remote database and upstream connections.

For an expired primary password on an external catalog, stop all gateway and console processes. Supply the original owner email, matching catalog settings and a fresh private password file. Run the gateway binary with `recover-owner` and restart the services. Repeating `init-owner` preserves an existing account and its original deadline.

The gateway and maintenance commands override catalog URI options to enable primary discovery, read from the primary and require journaled majority writes. Replica set members must advertise addresses reachable by the gateway. Use a catalog that supports those acknowledgements. Reporting source settings are independent. Before using an external replica set in production, verify revocation from a second gateway and after a primary election on your deployment.

## Reverse proxy and authentication limits

Publish the console behind HTTPS and keep the gateway private. The console groups login attempts and unsuccessful MCP authentications by transport peer. If your installation uses a reverse proxy, set `MLC_TRUSTED_PROXY_IP` to that proxy's IP as seen by the console. Ensure only that proxy can connect with the trusted source address. Configure the proxy to overwrite `X-Forwarded-For` with its client's IP or append its client's IP at the right edge on every request. Other peers use their socket address. Clients behind the same IPv4 NAT or in the same IPv6 /64 share an allowance.

The supported public MCP URL is `https://<console-host>/mcp`. For a private browser integration terminating TLS in front of the gateway itself, set `MLC_MCP_ORIGIN` to the exact public-facing HTTPS origin of that gateway, such as `https://gateway.example.org`. The origin check ignores forwarded host and scheme headers. Apply client admission at your reverse proxy if you expose that direct route beyond your private network.

## Test a candidate

To rehearse the archive path before a release, build from the candidate checkout on a disposable Linux/amd64 Docker host. This creates a local test tag. Use the published archive and a trusted checksum for a real deployment.

```sh
dir=$(mktemp -d)
image="mongo-looker-connector:$(cat VERSION)"
archive="$dir/mongo-looker-connector-linux-amd64.tar.gz"
docker build --build-arg "REVISION=$(git rev-parse HEAD)" -t "$image" .
docker save "$image" | gzip -n > "$archive"
(cd "$dir" && sha256sum mongo-looker-connector-linux-amd64.tar.gz > SHA256SUMS)
```

For the full rehearsal, download the [v0.16.0 archive and SHA256SUMS](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.0) into a different directory. The test uses OpenSSL and creates isolated local stacks, a TLS-protected MongoDB source and temporary credentials. It removes the test stacks on exit.

```sh
python3 -B -m unittest discover -s deploy/selfhost -p '*_test.py'
python3 -B tests/selfhost_smoke.py "$archive" "$HOME/releases/0.16.0/mongo-looker-connector-linux-amd64.tar.gz"
```
