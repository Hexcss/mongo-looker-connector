# Self-host the gateway and console

## Install a release

Use the checkout for the release on Linux/amd64 with Python 3.10+, Docker Engine with BuildKit and the Docker Compose plugin. The first run builds a hardened MongoDB 7.0.50 catalog image from the pinned release recipe. Allow the build host to fetch its inputs before scheduling downtime. Run the commands from the repository root as the same host user. For production, obtain the Docker archive and its trusted `SHA256SUMS` from the [release](https://github.com/Hexcss/mongo-looker-connector/releases). Keep them in the same directory with their original filenames. To rehearse an upcoming version, follow the [candidate build instructions](#test-a-candidate).

```sh
archive="$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz"
python3 deploy/selfhost/init.py --owner admin@example.org --archive "$archive"
```

Open [the private console](http://localhost:8093/) on the Docker host. For a remote installation, forward the console over a private SSH session with `ssh -N -L 127.0.0.1:8093:127.0.0.1:8093 operator@your-host`, then open the same local URL. Read the initial owner password from the path printed by the installer, sign in, and choose a new password. Remove the initial password file. The **Team members** page lets owners create individual accounts, assign roles, and reset member passwords. The installation works without a Google operator account.

All temporary passwords, including the initial owner and recovery passwords, expire after **24 hours**. Share each privately. Change it within that window, even if a sign-in session has already started. A temporary password can start more than one restricted session until it changes or expires. Permanent passwords keep working across upgrades. Temporary passwords issued before v0.16.1 have no expiry timestamp and must be reset. Review unused accounts and disable any that no longer need access. For an expired member credential use **Team members → Reset password**. For the primary owner run `python3 deploy/selfhost/init.py recover-owner` as described below.

The installer checks the archive against the checksum file before importing it. Use `--checksums PATH` for a separate trusted copy. The gateway and both proxies run the same immutable local image ID. No sample connection, reporter or data is provisioned. Use **Connections** to add your own read-only source. To trust a private CA for source connections, add `--ca-file PATH` with public PEM certificates during first installation.

Run `python3 deploy/selfhost/init.py up` to restart. The default private state directory is `~/.local/share/mongo-looker-connector`. If you choose `--state-dir PATH`, use the same absolute path on every command. This path determines the Compose project and volume. To change loopback ports use `up --console-port 8093 --gateway-port 8092 --reporting-port 8091`. Never reuse a current or retired reporting port for either private service. To reload a missing local image, repeat `up --archive "$archive"` with the identical release. Keep the prior image available until you have tested rollback.

## Try the demo

Use a separate state directory and ports if the production stack is already running. This mode builds the checkout locally.

```sh
python3 deploy/selfhost/init.py --demo --owner admin@example.org \
  --state-dir "$HOME/.local/share/mlc-demo" --console-port 8193 --gateway-port 8192 --reporting-port 8191
```

In the [demo console](http://localhost:8193/) select the **sample** connection and the **analytics.orders** collection. This pipeline returns the largest order in the two-row fixture.

```json
[{"$sort":{"amount":-1}},{"$limit":1}]
```

The demo also includes `analytics.shipping_zones`, with matching `_id` values and a scalar `region`. Join it to `analytics.orders` in **Pipeline workspace** and use **Explain** to inspect index use. The native sample uses `order-1001` and an amount of `42.5`. Existing installations retain the collection permissions configured by their owners.

## Publish to Looker Studio

Apps Script needs an HTTPS URL reachable from Google's servers. Terminate TLS at a reverse proxy on the same host and forward **only to the reporting proxy**. Keep the private console and gateway off every public route. The reporting proxy accepts scoped discovery, schema and query requests plus scoped MCP requests when enabled. It has no sign-in page, session exchange or admin routes.

| Default loopback port | Service | Exposure |
| --- | --- | --- |
| 8091 | Reporting and MCP | Public HTTPS through a reverse proxy |
| 8092 | Gateway | Host and internal Compose network only |
| 8093 | Administration | Local browser or private SSH tunnel |

Use the reporting port printed by the installer. Preserve the original Host header. For example, use this Caddyfile with the default ports.

```caddyfile
reports.example.org {
    reverse_proxy 127.0.0.1:8091
}
```

Before sharing the URL, verify that `GET /`, `GET /admin/`, `POST /session/login` and `GET /api/v1/admin/me` all return **404** over public HTTPS. An anonymous `GET /api/v1/connections` must return **401**. Confirm that the private console still works locally and that the reporting request at the admin origin returns **404**. Stop forwarding if any check fails. Never redirect a public error to the console.

Configure the generic Apps Script connector's trusted gateways as described in [the connector guide](../../docs/looker-studio.md#use-a-gateway-url-and-reporting-key). Configure the matching deployment ID and public reporting origin when starting the stack.

```sh
MLC_LOOKER_CONNECTOR_ID='your-deployment-id' \
MLC_LOOKER_GATEWAY_ORIGIN='https://reports.example.org' \
python3 deploy/selfhost/init.py
```

The installer remembers these settings, `MLC_MCP_ORIGIN`, `MLC_TRUSTED_PROXY_IP` and the selected ports. Omit them to reuse the saved values on restart. Set both Looker variables to empty strings on `up` to clear the handoff. A data source needs a reporting token authorized for the published dataset. The editor, preview and user administration work without a public URL.

## Storage and recovery

The installer creates a dedicated **mlc_gateway** MongoDB database with a database-scoped read/write identity for metadata. It stores managed connections, ordered pipeline JSON, published schemas, reporting-token hashes and grants, account password hashes, and expiring browser sessions. Managed source URIs use AES-256-GCM and a host-held key. MongoDB stays on the Compose network.

### Back up the installation

Schedule downtime. Start with all services running. Use two new paths outside the checkout in existing, private parent directories. The database archive contains the Compose MongoDB volume. External source databases and Google reports need their own backups. The private state copy contains database credentials and the matching encryption key. Protect both destinations and store them separately.

```sh
snapshot="$HOME/backups/mlc-before-upgrade.tar.gz"
private="$HOME/private-vault/mlc-before-upgrade"
python3 deploy/selfhost/init.py backup --backup "$snapshot" --state-backup "$private"
```

The installer checks the MongoDB version, stops the writers, confirms MongoDB exited cleanly, takes a cold snapshot and starts the services again. Only use a completed pair with `snapshot.json` in the private copy. If backup fails, check the reported phase and service status before retrying with new paths. The installer supports MongoDB 7.0.50 and the reviewed 7.0.25 to 7.0.50 cold restore. For other catalog versions, prepare a compatible backup using your database tooling before upgrading. Keep the matching state with each generation of backups.

### Monitor the installation

Assign a primary operator and a backup contact. Schedule the [read-only health check](health.py) on the Docker host with a systemd timer or a monitoring agent. For example, run every five minutes from the checkout matching the active release. Use the same port flags as the installer for custom listeners.

```sh
python3 -B deploy/selfhost/health.py
python3 -B deploy/selfhost/health.py --snapshot "$private/snapshot.json" --max-age-hours 26
```

The first check verifies the gateway version, catalog readiness and expected anonymous responses on the split listeners. It uses only GET requests to loopback, without Docker, tokens, redirects or service changes. The second also checks the last completed backup marker. For a daily backup, 26 hours allows a two-hour margin. Point the monitor at the latest successful private backup directory, keep its original modification times and run the check under the backup owner. A fresh marker cannot establish archive integrity, source availability or external HTTPS access. Monitor those separately.

Route nonzero exits and missed runs to the on-call operator. Suppress expected downtime only during scheduled maintenance. Test alert delivery on a disposable installation by passing a missing snapshot path. Confirm acknowledgment, restore the correct path and verify recovery. Set downtime and data-loss targets before onboarding. Rehearse a [clean-host restore](#restore-on-another-host) on a schedule and before major changes. Record snapshot age, elapsed time through report refresh, a known total and denial of old credentials. Keep secrets and raw response bodies out of alerts.

### Upgrade and roll back

Use the checkout matching the target archive and your **original state path**. The v1.0.0-rc.3 rehearsal covers upgrades from **v1.0.0-rc.2**, **v0.17.0** and **v0.16.1**. Keep candidate tests isolated. The installer also recognizes v1.0.0-rc.1, v0.16.0, v0.15.0, v0.14.0, v0.13.0 and v0.12.0. Rehearse any older path with a disposable copy before relying on it. The catalog format, existing grants and undated reporting keys carry over.

**RC3 replaces the catalog image.** RC2, RC1 and v0.17.0 also report MongoDB 7.0.50. Running `up` preserves an existing container. Use `upgrade` with the RC3 checkout and archive to install the OS fixes. Allow a maintenance window for a clean database stop and restart. The installer checks the running image ID and keeps the patched catalog if you roll the gateway back.

1. **Pause public forwarding first.** A pre-v0.17 installation uses one listener for reporting and administration. Take a backup with the old services running. On v0.12.0 the installer reads their image ID, ports and handoff settings during that first backup. Check that the backup completed before upgrading.
2. For upgrades from v0.17.0 or later, retain the separate private and reporting ports. On earlier releases the former console port becomes the reporting port, including custom ports. Private administration moves to 8093 or the next port clear of the two configured ports. To choose another private port on upgrade, append `--console-port PORT`. The installer can also move an older combined listener to the private port during a backup restart. Follow the URL printed by the installer.
3. Run the upgrade and verify the release. Repeat the [public and private checks](#publish-to-looker-studio) before admitting clients.

```sh
python3 deploy/selfhost/init.py upgrade --archive "$archive"
curl --fail http://127.0.0.1:8092/version
```

Sign in and compare an existing report's schema, result order and allowed fields. Test a revoked key too. If a rollout stops between services, retry the same upgrade or run `python3 deploy/selfhost/init.py rollback`. The journal blocks unrelated maintenance until recovery.

For a rollback drill, upgrade a populated installation first. A fresh installation or restored snapshot has no previous release to select. Run `python3 deploy/selfhost/init.py rollback` from the target checkout while the old image is still available. Verify the prior version, access checks and report totals, then repeat the upgrade. Run [health checks](#monitor-the-installation) from the checkout matching the running version.

**Rollback to pre-v0.17 pauses public reporting and MCP.** Keep forwarding offline during rollback. The installer stops the reporting service and runs the previous combined console on the private port only. Never redirect the public proxy to that port. Re-upgrade and verify both surfaces before restoring forwarding. Catalog edits made since the upgrade remain in place. Use a snapshot for data recovery.

### Recover the primary owner

From the installation host, run `python3 deploy/selfhost/init.py recover-owner`. This stops the serving processes, resets the existing primary owner and invalidates that account's sessions. Use the owner-only `recovery-password` file to sign in, change the password immediately and remove the file. Normal starts preserve the account. The command needs the original state and functioning catalog. It provides no remote password reset route.

### Rotate the catalog encryption key

Back up first. Run `python3 deploy/selfhost/init.py rotate-key` during a maintenance window. The installer stops the gateway and both proxies while re-encrypting managed source URIs. The source passwords, connection generations and dataset grants remain unchanged. After an interruption keep **both** `encryption-key` and `encryption-key.next` and retry the command. The new key replaces the host file only after the catalog confirms success. Verify a report and take a new backup.

### Restore on another host

Keep the destination isolated from public traffic. Copy the trusted gateway release, matching checkout, database archive and private backup to the new host. Use a new state path and unused ports. The installer verifies both halves and the catalog image, creates a new volume and checks the owner and encryption key before enabling the console and reporting proxy. A snapshot from a combined deployment follows the [same port migration](#upgrade-and-roll-back) as an upgrade.

```sh
python3 deploy/selfhost/init.py restore --archive "$archive" \
  --backup "$snapshot" --state-backup "$private" \
  --state-dir "$HOME/.local/share/mlc-restored" --console-port 8293 --gateway-port 8292 --reporting-port 8291
```

**Recovery deliberately revokes access that may have changed since the snapshot.** All reporting and MCP keys are revoked, MCP is disabled, sessions, tickets and agent drafts are cleared, and secondary accounts are disabled with their old passwords invalidated.

1. Sign in as the owner with `recovery-password`, change it and remove the file.
2. Review restored source credentials, network settings, memberships and grants. Reconcile changes made after the snapshot.
3. In **Team members**, edit each approved account and set its status to **Enabled**. The previous password remains invalid. Choose **Reset password** and share the new temporary password privately.
4. Issue replacement keys with reviewed grants, update reporting clients and compare the exact report results before redirecting traffic.

If restore fails, leave that project offline. The `restoring` marker blocks ordinary startup. Correct the cause and restore the original pair to a fresh path. Keep the original installation and backups intact.

### External MongoDB catalog

The Compose lifecycle commands above manage the bundled catalog. For an external catalog, use the database operator's own backup and restore process.

For a dedicated existing MongoDB server, configure `MLC_CONTROL_MONGO_DATABASE`, `MLC_CONTROL_MONGO_URI_FILE`, and `MLC_CONTROL_MONGO_KEY_FILE` on the gateway. Give its identity read/write access only to the named control database, including index creation. The key file contains a standard base64-encoded 32-byte random key. To bootstrap, run the gateway binary once with `init-owner` and two additional files, `MLC_OWNER_EMAIL_FILE` and `MLC_OWNER_PASSWORD_FILE`. Configure both proxies with `MLC_STANDALONE_UPSTREAM` pointing to the gateway's internal origin. Use `MLC_HOSTED_MODE=admin` for the private console. Start the reporting proxy with `serve-standalone-reporting` and `MLC_HOSTED_MODE=reporting`. Use TLS for remote database and upstream connections.

For an expired primary password on an external catalog, stop the gateway and both proxies. Supply the original owner email, matching catalog settings and a fresh private password file. Run the gateway binary with `recover-owner` and restart the services. Repeating `init-owner` preserves an existing account and its original deadline.

The gateway and maintenance commands override catalog URI options to enable primary discovery, read from the primary and require journaled majority writes. Replica set members must advertise addresses reachable by the gateway. Use a catalog that supports those acknowledgements. Reporting source settings are independent. Before using an external replica set in production, verify revocation from a second gateway and after a primary election on your deployment.

## Reverse proxy and authentication limits

The private console groups login attempts by transport peer. The reporting proxy does the same for unsuccessful MCP authentications. If your installation uses a reverse proxy, set `MLC_TRUSTED_PROXY_IP` to that proxy's IP as seen by the reporting service. Ensure only that proxy can connect with the trusted source address. Configure the proxy to overwrite `X-Forwarded-For` with its client's IP or append its client's IP at the right edge on every request. Other peers use their socket address. Clients behind the same IPv4 NAT or in the same IPv6 /64 share an allowance.

The supported public MCP URL is `https://<reporting-host>/mcp`. The console uses the configured Looker reporting origin for client setup by default. To run MCP without Looker Studio or use a separate HTTPS name for it, run `MLC_MCP_ORIGIN=https://reports.example.org python3 deploy/selfhost/init.py up` with your own reporting origin. Supply the origin without the `/mcp` path. The origin check ignores forwarded host and scheme headers. Keep direct gateway access private.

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

For the full rehearsal, download the archive and trusted SHA256SUMS for [v0.16.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.1), [v0.17.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0) and [v1.0.0-rc.2](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.2) into separate directories. These tests use Docker, OpenSSL and Node 22. They create isolated local stacks with disposable credentials and remove them on exit. A rollback to v0.17.0 or v1.0.0-rc.2 keeps the reporting proxy running on its original port. Check both listeners before restoring any public traffic.

```sh
python3 -B -m unittest discover -s deploy/selfhost -p '*_test.py'
mkdir "$dir/combined" "$dir/split" "$dir/rc"
git archive v0.16.1 deploy/selfhost | tar -x -C "$dir/combined"
git archive v0.17.0 deploy/selfhost deploy/security/catalog.Dockerfile | tar -x -C "$dir/split"
git archive v1.0.0-rc.2 deploy/selfhost deploy/security/catalog.Dockerfile | tar -x -C "$dir/rc"
python3 -B tests/selfhost_smoke.py "$archive" "$HOME/releases/0.16.1/mongo-looker-connector-linux-amd64.tar.gz" \
  --previous-installer "$dir/combined/deploy/selfhost" \
  --split-previous "$HOME/releases/0.17.0/mongo-looker-connector-linux-amd64.tar.gz" \
  --split-installer "$dir/split/deploy/selfhost" \
  --rc-previous "$HOME/releases/1.0.0-rc.2/mongo-looker-connector-linux-amd64.tar.gz" \
  --rc-installer "$dir/rc/deploy/selfhost"
python3 -B tests/selfhost_disaster.py "$archive"
```

The disaster drill removes the disposable installation, its catalog volume and its TLS source. It restores a paired snapshot into a new project on the same host, rebuilds the synthetic source from seed files, and checks prior sessions, passwords, reporting and agent keys. It times the first correct scoped result through the connector in Node over local HTTPS. The timer includes teardown. Record host preparation, backup transfer, real source recovery, public HTTPS cutover and the first correct Looker Studio chart separately during independent acceptance.
