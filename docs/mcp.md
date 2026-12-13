# Give an agent access to the gateway

A workspace owner can connect Claude Code, Codex or a Streamable HTTP MCP client at `https://<reporting-host>/mcp`. For Google Cloud, append `/mcp` to the sandbox output `hosted_console_url` or production output `reporting_origin`. The client can inspect a schema, run a bounded aggregation and ask MongoDB for its query plan. Each key has its own data grants, expiration and optional publishing permission.

## Issue a key

1. [Sign in as an owner](administration.md#sign-in-to-the-hosted-console). Open **Administration → MCP access** and choose **Enable MCP**. A new installation starts with MCP disabled.
2. Choose **Issue MCP key**, give it a recognizable label and set its expiration. Select the physical collections the agent may query, including both sides of any join. For a published dataset, select just the fields the agent needs.
3. For an agent working on physical collections, optionally enable saving drafts for review, publishing new datasets, or both. Leave both unchecked for discovery, queries and Explain alone.
4. Copy the secret when it appears and set it as `MLC_MCP_TOKEN` in the environment of the client process. **Connect a client** provides configuration with your deployment's endpoint. Each agent or automation can use its own key.

Each selection includes the `grantRevision` from the owner's list of connections or datasets. If the definition, source or allowed namespaces change during review, the gateway returns HTTP 409 (`approval_required`) without issuing a secret. Refresh the page and review the new scope before trying again.

**Status** shows whether the key is active, paused, expired or revoked. **Grants** shows **Partial access** when only some grants still work and **Stale** when none match the current catalog. These warnings also appear while MCP is paused. Review the current definitions, issue a replacement with the intended grants, update the client and revoke the previous key.

**Edit expiration** changes the deadline of an active key. **Revoke** permanently ends that key's access. Disabling MCP pauses all keys. After re-enabling, only unexpired, unrevoked keys work. The gateway checks each incoming request, including requests from an already connected client. Revoking a publisher key ends future operations. Datasets already published remain in the workspace with their own reporting grants.

## Connect a client

Add this entry to your Codex `config.toml`, using the URL from the console, and start a session with the environment variable set. [Codex MCP configuration](https://developers.openai.com/codex/mcp/)

```toml
[mcp_servers.mongo_gateway]
url = "https://gateway.example.org/mcp"
bearer_token_env_var = "MLC_MCP_TOKEN"
```

For Claude Code, add the following to the project's `.mcp.json`, start Claude Code in that project and approve the server when prompted. Keep the environment variable reference in the file. [Claude Code MCP configuration](https://code.claude.com/docs/en/mcp)

```json
{
  "mcpServers": {
    "mongo_gateway": {
      "type": "http",
      "url": "https://gateway.example.org/mcp",
      "headers": {"Authorization": "Bearer ${MLC_MCP_TOKEN}"}
    }
  }
}
```

The gateway advertises `MLC_MCP_ORIGIN` for client configuration and uses `MLC_ADMIN_ORIGIN` for draft review links. The MCP endpoint can use `MLC_LOOKER_GATEWAY_ORIGIN` when the two public endpoints share a host. Draft links use only the private admin origin. Set these on the gateway with HTTPS origins, without paths or trailing slashes. The Cloud Run stacks supply the split origins. On standalone installations, open the relative draft path on the private console (default `http://localhost:8093`) or select the draft under **Recent agent drafts**.

In the sandbox, the draft review link points to an IAM-protected service. Use the [launcher](../deploy/sandbox/README.md) to sign in as an editor or owner, then select **Pipeline workspace → Recent agent drafts**. A local launcher address belongs only to that browser session. Keep the public reporting origin in remote MCP client settings.

## Test a query and publish it

For a sandbox key granted `demo / mlc-sandbox / orders`, try asking the agent:

> Find the largest order in the sandbox. Show me its ID and amount, then explain which index MongoDB used. If the result is 42, publish it as `largest-order` with only the amount field.

| Tool | What the agent can do |
| --- | --- |
| `list_connections`, `list_databases`, `list_collections` | Discover the sources granted to this key. |
| `get_schema`, `run_query` | Inspect field types and request ordered rows. On physical collections, pass a read-only pipeline. Published datasets expose their fixed pipelines and granted fields. |
| `explain_query` | Request execution statistics for a pipeline on granted physical collections. The provider determines which statistics are available. |
| `save_query_draft` | Save a pipeline and return a review link. An editor or owner can open it in the workspace, preview, edit or publish. Requires the draft permission. |
| `publish_dataset` | Validate a pipeline and its selected output fields against the source, then create a managed dataset. Requires the publishing permission. A configured Looker Studio connector supplies a data-source setup link. |

Each MCP key can keep 10 open drafts. The workspace holds up to 50. New drafts expire 30 days after creation. The first save and identical retries return only `id` and `reviewUrl`. A retry keeps the original ID and expiration while the draft exists. When a limit is reached, an editor or owner can free a slot with **Pipeline workspace → Recent agent drafts → Discard draft**, including after a source has been rotated or removed. The list shows each draft’s expiration and the public ID of the key that created it. Drafts created before v0.11.1 count toward the workspace limit and remain available until discarded.

For example, the arguments for `publish_dataset` could be:

```json
{
  "id": "largest-order",
  "connectionId": "demo",
  "database": "mlc-sandbox",
  "collection": "orders",
  "pipeline": [{"$sort": {"amount": -1, "_id": 1}}, {"$limit": 1}],
  "fields": ["amount"]
}
```

Each publish validates the current source. A retry returns the existing dataset when the pipeline and selected field types still match. A different definition requires a new ID. Owners manage reporting credentials and grant access to the published fields separately. An agent with only published-dataset access can use Looker-compatible filters on its granted fields. [Dataset grants](datasets.md) · [Supported pipelines and joins](query.md)

## Verified deployments for v0.11.0

Claude Code connected to the hosted sandbox endpoint. Codex discovered six read tools using a field-scoped key. An authoring key discovered the authorized collection, inspected its schema and query plan, and returned `order-001` with amount `42`. It saved a reviewable draft and published a reusable dataset exposing only `amount`. The gateway rejected an attempted overwrite, a read of `_id`, and publication by a reader.

A signed-in browser issued a scoped key, displayed the secret once, changed its expiration and revoked it. Already connected clients received HTTP 401 on their next request after expiration or revocation. Disabling MCP blocked calls and re-enabling restored access for eligible keys. After cleanup, the sandbox had MCP disabled and zero active keys. [Tested sandbox revision](https://github.com/Hexcss/mongo-looker-connector/commit/1830373b1fc9940aa0089b40b9b29bea9cd2eb40) · [Sandbox promotion](https://github.com/Hexcss/mongo-looker-connector/pull/50)

A fresh self-hosted installation from `45d717b` used MongoDB 7 with the Looker integration unconfigured. Claude Code and Codex both connected through the hosted frontend. The order fixture returned `order-1001` with amount `42.5`. Its saved draft survived a gateway restart. The published dataset returned its single permitted field, rejected `_id`, and revoked access returned HTTP 401. The temporary installation was removed after verification.
