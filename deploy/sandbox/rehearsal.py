#!/usr/bin/env python3
"""Exercise only the private, disposable services in deploy/terraform/rehearsal."""
import argparse
from datetime import datetime, timedelta, timezone
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import subprocess

from console import _gcloud
from reviewed_grants import reviewed_grants


GATEWAY = "mlc-rehearsal-gateway"
CONSOLE = "mlc-rehearsal-console"
CATALOG = "mlc-rehearsal"
STORE = "mlc-rehearsal-secrets"
FIRESTORE = "firestore.googleapis.com"
ADMIN = "/api/v1/admin/"


class DrillError(Exception):
    """Only log messages constructed from safe labels, status and request IDs."""


def require(condition, message):
    if not condition:
        raise DrillError(message)


class Target:
    def __init__(self, project, region, image):
        require(re.fullmatch(r"[a-z][a-z0-9-]{4,28}[a-z0-9]", project)
                and re.fullmatch(r"[a-z]+-[a-z]+[0-9]+", region), "Invalid project or region.")
        registry = f"{region}-docker.pkg.dev/{project}/mlc-sandbox/"
        require(image.startswith(registry) and re.fullmatch(r"[a-z0-9._/-]+@sha256:[0-9a-f]{64}",
                                                            image[len(registry):]), "Expected a sandbox digest URI.")
        self.project, self.region, self.image = project, region, image
        self.email = f"mlc-rehearsal-login@{project}.iam.gserviceaccount.com"
        self.audience = f"https://mlc-admin.invalid/projects/{project}/locations/{region}/services/{GATEWAY}"

    def service(self, data, name, outage, gateway=None):
        status, spec = data["status"], data["spec"]["template"]["spec"]
        latest, url = status["latestReadyRevisionName"], status["url"]
        require(data["metadata"]["name"] == name and name in (GATEWAY, CONSOLE)
                and re.fullmatch(r"https://" + name + r"-[a-z0-9.-]+\.run\.app", url)
                and spec["serviceAccountName"] == f"{name}@{self.project}.iam.gserviceaccount.com",
                "Refusing unexpected Cloud Run target or identity.")
        require(latest == status["latestCreatedRevisionName"]
                and any(t.get("revisionName") == latest and t.get("percent") == 100 for t in status["traffic"]),
                f"{name} must serve only its latest ready revision.")
        container, = spec["containers"]
        require(container["image"] == self.image, f"{name} has a different image.")
        env = {v["name"]: v.get("value") for v in container["env"]}
        require(env.get("MLC_REHEARSAL_CATALOG_OUTAGE") == ("true" if outage and name == GATEWAY else None),
                "Unexpected catalog outage setting.")
        expected = {
            "MLC_ADMIN_PROJECT": self.project, "MLC_ADMIN_DATABASE": CATALOG + ("-unavailable" if outage else ""),
            "MLC_ADMIN_SECRET": STORE, "MLC_ADMIN_EMAIL": self.email, "MLC_ADMIN_AUDIENCE": self.audience,
            "MLC_HOSTED_LOGIN_ENABLED": "true",
        } if name == GATEWAY else {"MLC_HOSTED_GATEWAY": "https://" + gateway}
        require(expected.items() <= env.items(), f"Refusing unexpected {name} configuration.")
        return url[8:]

    def validate_pin(self, pin):
        require(re.fullmatch(f"projects/{self.project}/secrets/{STORE}/versions/[1-9][0-9]*", pin),
                "Refusing to disable a version outside this rehearsal.")


def request(host, method, path, headers, body=None, expected=200, trace=None):
    """Do not follow redirects, forward credentials, or print payloads on errors."""
    conn = http.client.HTTPSConnection(host, timeout=60)
    try:
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body)
            headers = {**headers, "Content-Type": "application/json"}
        conn.request(method, path, body=body, headers=headers)
        response = conn.getresponse()
        rid = response.getheader("X-Request-ID", "")
        rid = rid if re.fullmatch(r"[0-9a-f]{32}", rid) else ""
        allowed = expected if isinstance(expected, tuple) else (expected,)
        require(response.status in allowed, f"{trace or method} returned HTTP {response.status}, request {rid or 'unknown'}.")
        data = response.read(65536)
        value = json.loads(data) if data and response.getheader("Content-Type", "").startswith("application/json") else {}
        if trace:
            require(rid and value.get("error", {}).get("requestId", rid) == rid, "Missing or inconsistent request ID.")
            print(f"{trace} HTTP {response.status}, request {rid}", flush=True)
        return value, {"cookie": response.getheader("Set-Cookie", "").split(";")[0]}
    finally:
        conn.close()


def login(gateway, console, transport, admin):
    ticket, _ = request(gateway, "POST", ADMIN + "hosted-ticket", admin, {}, 201, "Issue login ticket")
    browser = {**transport, "Origin": "https://" + console}
    _, headers = request(console, "POST", "/session/redeem", browser, ticket["ticket"].encode(), 204, "Redeem ticket")
    require(re.fullmatch(r"__Host-mlc-session=[A-Za-z0-9_-]{43}", headers["cookie"]), "Missing session cookie.")
    browser["Cookie"] = headers["cookie"]
    try:
        account, _ = request(console, "GET", ADMIN + "me", browser, trace="Signed-in operator")
        require(account.get("operator") is True, "Expected an operator session.")
    finally:
        request(console, "POST", "/session/logout", browser, expected=303, trace="End session")
    request(console, "GET", ADMIN + "me", browser, expected=401, trace="Reject closed session")


def report(gateway, transport, admin, source):
    path = ADMIN + "tokens"
    grant = {"connectionId": source, "database": "mlc-sandbox", "collection": "orders"}
    expiry = datetime.now(timezone.utc) + timedelta(minutes=5)
    grants = reviewed_grants(
        [grant], lambda resource: request(gateway, "GET", ADMIN + resource, admin)[0])
    issued, _ = request(gateway, "POST", path, admin, {
        "label": "rehearsal-" + secrets.token_hex(6), "grants": grants, "expiresAt": expiry.isoformat(),
    }, 201, "Issue five-minute grant")
    token_id = issued["token"]["id"]
    require(re.fullmatch("[0-9a-f]{32}", token_id), "Invalid token ID.")
    try:
        reader = {**transport, "X-MLC-Token": issued["secret"]}
        fields = ["_id", "amount"]
        result, _ = request(gateway, "POST", "/api/v1/query", reader, {
            **grant, "pipeline": [{"$sort": {"_id": 1}}], "fields": fields,
        }, trace="Read fixture")
        require(result == {"fields": fields, "rows": [["order-001", 42], ["order-002", 17]]},
                "Unexpected fixture result.")
        request(gateway, "GET", ADMIN + "me", reader, expected=403, trace="Deny admin access")
    finally:
        request(gateway, "DELETE", path + "/" + token_id, admin, expected=204, trace="Revoke grant")
    request(gateway, "GET", "/api/v1/connections", reader, expected=401, trace="Reject revoked key")


def probe(gateway, headers, path="/ready", code=None):
    method, body = ("GET", None) if path == "/ready" else ("POST", {})
    label = "catalog_ready" if path == "/ready" else "source_ready"
    data, _ = request(gateway, method, path, headers, body, 503 if code else 200, code or label)
    if code:
        require(data["error"]["code"] == code, "Unexpected dependency error.")
    else:
        require(data["status"] == "ready", "Dependency is unavailable.")


def recover(target, gateway, transport, admin, cloud, fixture_uid):
    require(re.fullmatch(r"[a-z0-9-]+", fixture_uid), "Invalid fixture identifier.")
    name = "rehearsal-" + secrets.token_hex(12)
    path = ADMIN + "connections/" + name
    uri = (f"mongodb://{fixture_uid}.{target.region}.firestore.goog:443/mlc-sandbox"
           "?loadBalanced=true&tls=true&retryWrites=false&authMechanism=MONGODB-OIDC"
           "&authMechanismProperties=ENVIRONMENT:gcp,TOKEN_RESOURCE:FIRESTORE")
    config = {"uri": uri, "databases": {"mlc-sandbox": ["orders"]}}
    doc = f"/v1/projects/{target.project}/databases/{CATALOG}/documents/connections/id-{name}"
    record, _ = request(gateway, "POST", ADMIN + "connections", admin, dict(config, id=name), 201, "Create drill source")
    revision = record["revision"]
    try:
        probe(gateway, admin, path + "/test")
        snapshot, _ = request(FIRESTORE, "GET", doc, cloud)
        fields = snapshot["fields"]
        require(fields["revision"]["stringValue"] == revision, "Snapshot revision changed.")
        pin = fields["credentialVersion"]["stringValue"]
        target.validate_pin(pin)
        # Retire the claim through the API. Only the version just created by this run can be disabled.
        request(gateway, "DELETE", path, admin, {"revision": revision}, 204, "Retire original pin")
        revision = None
        retired, _ = request("secretmanager.googleapis.com", "POST", "/v1/" + pin + ":disable", cloud, {})
        require(retired["state"] == "DISABLED", "Credential version still active.")
        restored, _ = request(FIRESTORE, "PATCH", doc + "?currentDocument.exists=false", cloud, {"fields": fields})
        revision = record["revision"]
        require(restored["fields"] == fields, "Snapshot restore changed the document.")
        probe(gateway, admin, path + "/test", "source_unavailable")
        probe(gateway, transport)
        report(gateway, transport, admin, "demo")
        fresh, _ = request(gateway, "PUT", path, admin, dict(config, revision=revision), trace="Replace retired pin")
        revision = fresh["revision"]
        repaired, _ = request(FIRESTORE, "GET", doc, cloud)
        new_pin = repaired["fields"]["credentialVersion"]["stringValue"]
        target.validate_pin(new_pin)
        require(new_pin != pin and revision != record["revision"], "Expected a new credential version and revision.")
        probe(gateway, admin, path + "/test")
        report(gateway, transport, admin, name)
    finally:
        if revision is not None:
            request(gateway, "DELETE", path, admin, {"revision": revision}, 204, "Remove drill source")
    print("Restored a managed connection to a disabled pin, verified isolation and recovered with a new pin.")


def run(command):
    target = Target(os.environ["PROJECT_ID"], os.getenv("TF_VAR_region", "europe-west1"), os.environ["TF_VAR_image_uri"])
    version, revision = os.environ["EXPECTED_VERSION"], os.getenv("EXPECTED_REVISION")
    candidate = (Path(__file__).resolve().parents[2] / "VERSION").read_text().strip()
    previous = ("0.17.0", "0.16.1", "1.0.0-rc.1", "1.0.0-rc.2", "1.0.0-rc.3")
    require(version == candidate or (command == "check" and version in previous),
            "Unexpected rehearsal version.")

    def gcloud(*args):
        return _gcloud(target.project, os.environ["OPERATOR_ACCOUNT"], *args)

    def describe(name):
        return json.loads(gcloud("run", "services", "describe", name, f"--region={target.region}", "--format=json"))

    gateway = target.service(describe(GATEWAY), GATEWAY, command == "outage")
    console = target.service(describe(CONSOLE), CONSOLE, command == "outage", gateway)
    request(gateway, "GET", "/health", {}, expected=(401, 403))
    request(console, "GET", "/", {}, expected=(401, 403))
    print("Both services reject anonymous access and serve the expected digest.")
    transport = {"X-Serverless-Authorization": "Bearer " + gcloud("auth", "print-identity-token")}
    health, _ = request(gateway, "GET", "/health", transport, trace="Health")
    build, _ = request(gateway, "GET", "/version", transport, trace="Build metadata")
    require(health == {"status": "ok"} and build["version"] == version and build["revision"]
            and (not revision or build["revision"] == revision), "Unexpected gateway version, revision or health.")
    print(f"Verified gateway {version}.")
    if command == "outage":
        probe(gateway, transport, code="catalog_unavailable")
        return
    probe(gateway, transport)
    cloud = {"Authorization": "Bearer " + gcloud("auth", "print-access-token")}
    assertion, _ = request("iamcredentials.googleapis.com", "POST",
                           f"/v1/projects/-/serviceAccounts/{target.email}:generateIdToken", cloud,
                           {"audience": target.audience, "includeEmail": True})
    admin = {**transport, "X-MLC-Admin-Assertion": assertion["token"], "X-MLC-Request": "console"}
    if command == "recover":
        uid = gcloud("firestore", "databases", "describe", "--database=mlc-sandbox", "--format=value(uid)")
        recover(target, gateway, transport, admin, cloud, uid)
    else:
        login(gateway, console, transport, admin)
        report(gateway, transport, admin, "demo")
        print("Verified console sign-in, session termination, scoped orders and key revocation.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["check", "outage", "recover"])
    try:
        run(parser.parse_args().command)
    except DrillError as err:
        parser.exit(1, f"{err}\n")
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError, http.client.HTTPException):
        parser.exit(1, "Drill failed. Check deploy environment, service names, permissions and response format.\n")
