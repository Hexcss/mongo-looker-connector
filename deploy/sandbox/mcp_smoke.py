#!/usr/bin/env python3
"""Exercise remote MCP on the sandbox with disposable credentials and one temporary dataset."""
import argparse
import json
import os
import secrets
import time
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
from urllib.parse import urlsplit

from audit_smoke import events, successful
from report_smoke import deny_portal, request, sandbox_clients
from reviewed_grants import reviewed_grants

BASE = "/api/v1/admin/"
SETTINGS = BASE + "mcp"
KEYS = SETTINGS + "/tokens"
VERSION = "2025-11-25"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def expiry(seconds):
    return (datetime.now(timezone.utc) + timedelta(seconds=seconds)).isoformat()


class Client:
    def __init__(self, host, key):
        self.host = host
        self.headers = {"Accept": "application/json, text/event-stream", "Authorization": "Bearer " + key}
        self.next_id = 0

    def rpc(self, method, params=None, status=200, notify=False):
        self.next_id += 1
        data = {"jsonrpc": "2.0", "method": method}
        if not notify:
            data["id"] = self.next_id
        if params is not None:
            data["params"] = params
        return request(self.host, "POST", "/mcp", self.headers, data, status)

    def initialize(self):
        reply = self.rpc("initialize", {"protocolVersion": VERSION, "capabilities": {},
                                        "clientInfo": {"name": "sandbox-verifier", "version": "1"}})
        version = reply["result"]["protocolVersion"]
        require(version == VERSION, "Unexpected negotiated protocol version")
        self.headers["MCP-Protocol-Version"] = version
        self.rpc("notifications/initialized", status=202, notify=True)

    def tools(self):
        return {tool["name"] for tool in self.rpc("tools/list", {})["result"]["tools"]}

    def call(self, name, args, denied=False):
        reply = self.rpc("tools/call", {"name": name, "arguments": args})
        result = reply.get("result", {})
        failed = "error" in reply or result.get("isError", False)
        require(failed == denied, f"Unexpected tool result for {name} (denial expected: {denied})")
        return result.get("structuredContent")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--clients", action="store_true", help="also connect installed Claude Code and Codex CLIs")
    args = parser.parse_args()
    require(os.environ["PROJECT_ID"] == "mongo-looker-connector", "This smoke uses the sandbox order fixture")
    host, _, admin = sandbox_clients()

    def manage(method, path, body=None, status=200):
        return request(host, method, path, admin, body, status)

    settings = manage("GET", SETTINGS)
    endpoint = urlsplit(settings["endpoint"])
    require(endpoint.scheme == "https" and endpoint.path == "/mcp" and not endpoint.query, "Unexpected hosted MCP endpoint")
    label = "verify-mcp-" + secrets.token_hex(6)
    source = {"connectionId": "demo", "database": "mlc-sandbox", "collection": "orders"}
    pipeline = [{"$sort": {"amount": -1, "_id": 1}}, {"$limit": 1}]
    query = {**source, "pipeline": pipeline}
    with ExitStack() as cleanup:
        if not settings["enabled"]:
            paused = any(not row["revoked"] and datetime.fromisoformat(row["expiresAt"]) > datetime.now(timezone.utc)
                         for row in manage("GET", KEYS)["tokens"])
            require(not paused, "Enabling this sandbox would resume paused users' keys")
            manage("PUT", SETTINGS, {"enabled": True})
            cleanup.callback(manage, "PUT", SETTINGS, {"enabled": False})

        def issue(grants, **permissions):
            reviewed = reviewed_grants(grants, lambda path: manage("GET", "/api/v1/admin/" + path))
            item = manage("POST", KEYS, {"label": label + "-key", "expiresAt": expiry(900), "grants": reviewed, **permissions}, 201)
            path = KEYS + "/" + item["token"]["id"]
            cleanup.callback(manage, "DELETE", path, None, 204)
            return Client(endpoint.netloc, item["secret"]), path

        agent, key_path = issue([source], allowPublish=True, allowDrafts=True)
        agent.initialize()
        deny_portal(endpoint.netloc, agent.headers)
        require(agent.tools() >= {"get_schema", "run_query", "explain_query", "save_query_draft", "publish_dataset"},
                "Missing agent authoring tools")
        require(agent.call("list_connections", {}) == {"connections": ["demo"]}, "Scope did not restrict connection discovery")
        require(agent.call("list_collections", {"connectionId": "demo", "database": "mlc-sandbox"}) ==
                {"collections": ["orders"]}, "Scope did not restrict collection discovery")
        require({"name": "amount", "type": "NUMBER"} in agent.call("get_schema", query)["fields"], "Missing amount field")
        result = agent.call("run_query", {**query, "fields": ["amount", "_id"]})
        require(result == {"fields": ["amount", "_id"], "rows": [[42, "order-001"]]}, "Unexpected fixture result")
        require(bool(agent.call("explain_query", query)), "Missing query statistics")
        agent.call("run_query", {**query, "collection": "ungranted", "fields": ["amount"]}, denied=True)
        print("Remote handshake, discovery, schema, query, Explain and collection scoping passed.", flush=True)

        draft = agent.call("save_query_draft", {**query, "name": label})
        draft_path = BASE + "workspace/drafts/" + draft["id"]
        cleanup.callback(manage, "DELETE", draft_path, None, 204)
        reviewed = manage("GET", draft_path)
        require(reviewed["name"] == label and reviewed["creatorId"] == key_path.rsplit("/", 1)[1], "Draft attribution mismatch")
        lifetime = datetime.fromisoformat(reviewed["expiresAt"]) - datetime.fromisoformat(reviewed["createdAt"])
        require(lifetime == timedelta(days=30), "Unexpected draft expiration")
        require(any(row["id"] == draft["id"] and row["creatorId"] == reviewed["creatorId"]
                    for row in manage("GET", BASE + "workspace/drafts")["drafts"]), "Draft missing from workspace")
        with ExitStack() as quota_cleanup:
            def save_slot(index):
                slot = agent.call("save_query_draft", {**query, "name": f"{label}-{index}"})
                path = BASE + "workspace/drafts/" + slot["id"]
                quota_cleanup.callback(manage, "DELETE", path, None, 204)
                return path

            for index in range(1, 10):
                last = save_slot(index)
            failure = agent.rpc("tools/call", {"name": "save_query_draft", "arguments": {**query, "name": label + "-10"}})["result"]
            require(failure.get("isError") and json.loads(failure["content"][0]["text"])["error"]["code"] == "draft_quota",
                    "Missing draft quota error")
            require(agent.call("save_query_draft", {**query, "name": label}) == draft, "Retry at quota changed draft")
            manage("DELETE", last, status=204)
            save_slot(10)
        print("Draft attribution, expiration, quota, retry and discard/reclaim passed.", flush=True)

        publish = {**query, "id": label, "fields": ["amount"]}
        published = agent.call("publish_dataset", publish)
        require(published["datasetId"] == label, "Unexpected published dataset ID")
        def remove_dataset():
            dataset = next(d for d in manage("GET", BASE + "datasets")["datasets"] if d["id"] == label)
            manage("DELETE", BASE + "datasets/" + label, {"revision": dataset["revision"]}, 204)
        cleanup.callback(remove_dataset)
        require(urlsplit(published["url"]).hostname == "lookerstudio.google.com", "Looker Studio handoff missing")
        require(agent.call("publish_dataset", publish) == published, "Publish retry changed the dataset")
        agent.call("publish_dataset", {**publish, "fields": ["_id"]}, denied=True)
        reader, reader_path = issue([{"datasetId": label, "fields": ["amount"]}])
        reader.initialize()
        if args.clients:
            from mcp_clients import check
            check(settings["endpoint"], reader.headers["Authorization"].removeprefix("Bearer "))
        require(not reader.tools().intersection({"save_query_draft", "publish_dataset"}), "Unexpected authoring capability")
        reader.call("publish_dataset", publish, denied=True)
        virtual = {"connectionId": "@datasets", "database": "published", "collection": label}
        require(reader.call("get_schema", virtual)["fields"] == [{"name": "amount", "type": "NUMBER"}], "Unexpected published schema")
        require(reader.call("run_query", {**virtual, "fields": ["amount"]})["rows"] == [[42]], "Could not read published result")
        reader.call("run_query", {**virtual, "fields": ["_id"]}, denied=True)
        print("Draft review, scoped publication, conflict handling and field-restricted reporting passed.", flush=True)

        manage("PUT", reader_path, {"expiresAt": expiry(5)}, 204)
        time.sleep(5.5)
        reader.rpc("tools/list", {}, 401)
        manage("PUT", reader_path, {"expiresAt": expiry(900)}, 409)
        if not settings["enabled"]:
            manage("PUT", SETTINGS, {"enabled": False})
            agent.rpc("tools/list", {}, 404)
            manage("PUT", SETTINGS, {"enabled": True})
            require("publish_dataset" in agent.tools(), "Active credential did not resume")
        manage("DELETE", key_path, status=204)
        agent.rpc("tools/list", {}, 401)
        agent.rpc("tools/call", {"name": "publish_dataset", "arguments": publish}, 401)
        dataset = next(d for d in manage("GET", BASE + "datasets")["datasets"] if d["id"] == label)
        actor = key_path.rsplit("/", 1)[1]
        rows = events(manage("GET", BASE + "audit"), label + "-key", "order-001", "$sort", "$limit",
                      agent.headers["Authorization"].removeprefix("Bearer "),
                      reader.headers["Authorization"].removeprefix("Bearer "))
        published_events = successful(rows, actor, "mcp.publish", label, dataset["revision"])
        revoked = successful(rows, "operator", "mcp.revoke", actor)
        require(len(published_events) == 2 and rows.index(revoked[0]) < rows.index(published_events[0]),
                "Expected only initial publication and its idempotent retry before revocation")
        require(any(row["actorId"] == actor and row["action"] == "mcp.publish" and
                    row["outcome"] == "failure" and not row["resourceId"] and not row["revision"] for row in rows),
                "Missing redacted publication conflict")
        print("Expiration, revocation, denied publication and retained key attribution passed.", flush=True)
    require(manage("GET", SETTINGS)["enabled"] == settings["enabled"], "Initial MCP setting was not restored")
    print("Removed test data, revoked temporary keys and restored the gateway setting.")


if __name__ == "__main__":
    main()
