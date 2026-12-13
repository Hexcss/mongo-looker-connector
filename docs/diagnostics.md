# Diagnose a failed query

When a preview or Explain request fails, copy its **Request ID** from the console. API clients can read the same value from the `X-Request-ID` response header and from `error.requestId` in structured errors. A validation error can also include a one-based `error.stage`. For example, stage 2 identifies the second object in your aggregation array.

Open Logs Explorer in the gateway's Google Cloud project. Replace the example ID and run this query.

```text
resource.type="cloud_run_revision"
jsonPayload.request_id="0123456789abcdef0123456789abcdef"
```

Both web proxies log with `service="console"`. To distinguish them, inspect `resource.labels.service_name`. In the sandbox, `mlc-admin` serves the private portal and `mlc-console` serves reports and MCP. The private gateway is `mlc-sandbox`.

The `console` and `gateway` entries share an ID when the gateway responds. A request rejected at the console, or a request that fails before the gateway responds, has a console reference. In a self-hosted installation, filter the services' JSON logs on the same `request_id`. [Cloud Logging structured entries](https://cloud.google.com/logging/docs/structured-logging)

| Log field | What to check |
| --- | --- |
| `route`, `status`, `service` | Identify the operation and the service that responded. |
| `duration_ms` | Compare elapsed HTTP time at the gateway and at the responding proxy. The proxy measurement includes the upstream round trip. |
| `error_code`, `reason` | A rejected pipeline identifies a safe validation reason. A database timeout suggests narrowing the input or checking Explain. |
| `cache` | A reporting request with a cache decision records `HIT` or `MISS`. |

Application logs contain route templates and omit credentials, account identifiers, pipeline text, filter values and records. The request ID is a diagnostic reference and grants no access. Each retry gets a new ID.

To check the deployed sandbox, set `PROJECT_ID` and `OPERATOR_ACCOUNT` and run `python3 deploy/sandbox/diagnostics_smoke.py`. The check sends a never-issued reporting credential and verifies the error reference from both services in Cloud Logging.

## Source connections under load

Each gateway request log includes `source_pools.static` and `source_pools.managed`. Read these counters separately per Cloud Run instance. A process restart resets them. `created` counts MongoDB driver connection creation events, `ready` counts completed handshakes, `open` is created minus closed (including pending handshakes), and `peak` is the maximum open count since process start. These counts describe the driver pools for report sources. Topology monitors, metadata clients, provider-side connection totals and network sockets outside these pools are excluded.

Compare counter differences over a bounded test on a single instance. Never sum cumulative counts across log entries. Static clients keep their pools for the life of the process. A gateway retains up to 16 managed clients, with a two-minute idle timeout. When full, it evicts the least recently used idle client. If all slots are busy, additional sources get a temporary client until the request ends.

Each managed read checks the pinned credential, including cached dataset reads. Reuse requires the same source ID, generation, revision and credential fingerprint. Grants and visible namespaces stay local to each request. When a client is retired, existing readers can finish. A failed credential lookup denies access even if a driver or result is warm. The measurements aggregate endpoints and omit URIs, addresses, user identifiers and commands.
