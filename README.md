# Mongo Looker Connector

[Website](https://mongo.hexcss.com/) · [Setup guide](https://mongo.hexcss.com/setup) · [Register a gateway](https://mongo.hexcss.com/register) · [Support](https://mongo.hexcss.com/support)

**Query MongoDB where it lives.** This self-hosted Go gateway gives reporting tools a tabular view of the collections you choose. Your company owns the deployment, database credentials, and data. Each report runs directly against its source.

[Administration console](docs/administration.md) · [Managed datasets](docs/datasets.md) · [Quickstart](#run-your-first-query) · [HTTP API](docs/api.md) · [Query reference](docs/query.md) · [Terraform deployment](deploy/terraform/README.md) · [Roadmap](docs/roadmap/README.md)

## Build a report from the workspace

The shared connector is in preparation. Gateway administrators can [verify a reporting hostname and request registration](https://mongo.hexcss.com/register). Publication requires a separate publisher review. Existing [private deployments](docs/looker-studio.md) continue working without a registry. Publishers can follow the [OAuth and gallery review guide](docs/connector-review.md).

![Pipeline workspace showing a filter, sort and limit with sample orders](docs/images/pipeline-workspace.png)

Open the hosted console and sign in with your team account. Select a collection, add a **Match**, **Sort**, or **Group** stage with the stage builder, or edit the aggregation as JSON. **Run preview** displays the result rows and field types. Choose **Open in Looker Studio** to save the pipeline as a dataset and open its preconfigured data source. Owners grant reporting access by dataset and field. [Console guide](docs/administration.md) · [Looker Studio setup](docs/looker-studio.md#use-a-gateway-url-and-reporting-key)

To join data from another collection, choose **Join collections** and select the two matching fields. **Explain** shows the indexes the database used and how many documents it examined. The sandbox includes an orders-to-shipping-regions example. [Try the join](docs/query.md#join-two-collections-and-inspect-an-execution-plan)

The sandbox includes 10,000 synthetic orders, 20,000 line items, 500 customers and 64 products for testing reports and joins. The workspace also supports live joins to small reference collections in another authorized database. Choose English or Spanish in the header. [Sales benchmark](docs/sales-benchmark.md) · [Cross-database example](docs/query.md#join-a-reference-database) · [Debug a request](docs/diagnostics.md)

### Start a new workspace

An AI agent can follow the [installation and recovery guide](docs/agent-install.md) from a fresh checkout. The guide separates automated checks from account-owner actions.

On Linux/amd64, use a verified Docker archive and its adjacent `SHA256SUMS`. See the [installation guide](deploy/selfhost/README.md) for BuildKit prerequisites, a local demo and the upgrade from v0.16.1. **Pause public forwarding before upgrading.** Only the reporting proxy should be reachable through public HTTPS.

```sh
python3 deploy/selfhost/init.py --owner admin@example.org \
  --archive "$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz"
```

The installer creates a MongoDB catalog without sample data and generates a first-use owner password. Open the [private console](http://localhost:8093/) on the Docker host, choose your own password and add teammates under **Team members**. The [recovery guide](deploy/selfhost/README.md#storage-and-recovery) covers backups, rollback, owner recovery and catalog key rotation. For the Google Cloud hosted service, see the [Terraform guide](deploy/terraform/README.md).

## Publish a managed dataset

Turn a collection into a reporting view with a saved aggregation and a fixed schema. In the admin console, publish a dataset, then issue a token for its permitted fields. In Looker Studio, choose **Published datasets → your dataset**. Repeated identical gateway queries can use a token-isolated cache for up to 60 seconds. [Publish the orders example](docs/datasets.md)

Before publishing, **Validate report** checks the full result and shows the schema and access changes. An owner can [rotate a reporting token](docs/administration.md#rotate-a-reporting-token) while the previous key still works, then revoke it after checking every data source.

Report authors with a raw collection grant can also choose **Custom aggregation** during Looker Studio data source setup and paste a MongoDB pipeline. That data source uses the pipeline’s output fields in charts. [Try a custom aggregation](docs/looker-studio.md#enter-a-custom-aggregation)

## Connect Claude Code or Codex

Open **Administration → MCP access** to issue an expiring key for selected collections or dataset fields. Agents can inspect schemas, run aggregations and explain query plans. Give a key permission to save drafts or publish new datasets when the workflow calls for it. [Client setup and example query](docs/mcp.md)

## Run your first query

With Docker Compose and curl installed, run these commands from the repository root. The demo starts the gateway on `127.0.0.1:8080` and seeds a local MongoDB with two synthetic orders.

```sh
docker compose up --build --detach --wait

curl --fail-with-body --json '{
  "connectionId": "demo",
  "database": "analytics",
  "collection": "orders",
  "pipeline": [{"$match": {"_id": "order-001"}}],
  "fields": ["amount", "_id"]
}' http://127.0.0.1:8080/api/v1/query
```

The response preserves the requested column order.

```json
{"fields":["amount","_id"],"rows":[[42,"order-001"]]}
```

Try `GET /api/v1/connections` to discover the configured connection, or send the same namespace to `POST /api/v1/schema` to inspect its fields. Run `docker compose down --volumes` to remove the demo. The bundled credentials and records are for this disposable fixture.

## How a query reaches your data

```mermaid
flowchart LR
    client["API client"] -->|HTTPS| gateway["Go gateway"]
    looker["Looker Studio"] -->|Generic connector| console["Hosted console"]
    console -->|Scoped reporting token| gateway
    looker -->|Pinned connector with token + Google identity| gateway
    gateway -->|Read-only aggregation| mongo["MongoDB"]
    gateway -->|Workload OIDC| firestore["Firestore Enterprise with MongoDB compatibility"]
```

Operators define named connections and their database and collection allowlists in the console or deployment configuration. The Google Cloud stack stores managed credentials in Secret Manager. The standalone installer encrypts them in the MongoDB catalog with a key kept on the host. The gateway uses the same scope for discovery, schema sampling, and queries. It flattens nested fields, preserves high-precision numeric values as text when needed, and caps execution time and response size.

| Source | Verification |
| --- | --- |
| Self-hosted MongoDB | Docker smoke covers discovery, schema inference, an exact query result, and denial of access to an unlisted collection. |
| Firestore Enterprise with MongoDB compatibility | The sandbox smoke exercises a named database through Cloud Run with workload identity and read-only IAM. See the roadmap for run evidence. |
| MongoDB Atlas | Uses the MongoDB driver connection path. A live Atlas deployment remains unverified. |

Forward only the [standalone reporting listener](deploy/selfhost/README.md#publish-to-looker-studio) to public HTTPS. The default is port 8091. Keep the gateway on 8092 and the console on 8093 private.

Use the [first-chart guide](docs/setup-check.md) to check your gateway URL, deployment and reporting permissions. The [provider matrix](docs/roadmap/production.md#v016-provider-and-viewer-tests) covers native MongoDB 7.0.25 and 8.0.40 over TLS and Firestore Enterprise with MongoDB compatibility. [Browser measurements](docs/sales-benchmark.md#verify-a-candidate) track visible chart results separately from [gateway response times](docs/capacity.md).

See the [production readiness checklist](docs/roadmap/production.md) for the proposed v1.0 support scope, upgrade and recovery tests, and remaining provider checks.

**Connect a Looker Studio report.** Install the Apps Script community connector against your private gateway, enter a collection-scoped token, then select the connection, database, and collection. Select a BSON date field to enable report date ranges. [Connector setup](docs/looker-studio.md) · [Roadmap](docs/roadmap/README.md)

## Deploy on Google Cloud

Choose the [independent production stack](deploy/terraform/production/README.md) for a dedicated project or the [sandbox](deploy/terraform/README.md) for a synthetic fixture. Both keep the gateway private and serve Looker Studio and MCP on a separate, key-protected reporting origin. Production uses IAP and requires your organization to enforce MFA. Open the sandbox portal with the [local IAM launcher](deploy/sandbox/README.md).

Owners can check the catalog under **Operations**, search the [audit history](docs/audit.md) and test individual sources under **Connections**. The [operations guide](docs/operations.md) covers alerts, offboarding, recovery and rollback.

## Security and support

[Report a vulnerability privately](SECURITY.md) · [Supported configurations](docs/operations.md#release-compatibility) · [Release inventory](https://github.com/Hexcss/mongo-looker-connector/releases)

## Contribute

Read the [branch and release guide](AGENTS.md) before opening a PR. The [maintainer playbook](SKILLS.md) lists the checks for API, provider, infrastructure, and release changes. User-visible changes go in the [changelog](CHANGELOG.md).

Released under the [Apache License 2.0](LICENSE).
