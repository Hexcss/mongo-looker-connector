#!/usr/bin/env python3
"""Verify offboarding and role changes on the IAM-private sandbox admin console."""
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
from http import client, cookies
import json
import os
import re
import secrets

from audit_smoke import events, successful
from console import _gcloud
from reviewed_grants import reviewed_grants
from report_smoke import request, sandbox_clients


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def verify():
    project, operator = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
    require(project == "mongo-looker-connector", "This smoke uses the sandbox order fixture")
    region = os.getenv("TF_VAR_region", "europe-west1")
    gateway, reporting, admin = sandbox_clients()
    origin = _gcloud(project, operator, "run", "services", "describe", "mlc-admin",
                     f"--region={region}", "--format=value(status.url)")
    if not re.fullmatch(r"https://[a-z0-9-]+(?:\.[a-z0-9-]+)*\.run\.app", origin):
        raise RuntimeError("Cloud Run returned an invalid admin URL.")
    hosted = origin.removeprefix("https://")
    # Cloud Run verifies the caller. The console must authorize only the named
    # session, so never forward an operator assertion to the hosted service.
    transport = {"X-Serverless-Authorization": admin["X-Serverless-Authorization"], "Origin": origin}
    base = "/api/v1/admin/"
    email = "smoke-" + secrets.token_hex(10) + "@example.invalid"

    def login(password, expected=204):
        conn = client.HTTPSConnection(hosted, timeout=30)
        try:
            conn.request("POST", "/session/login", body=json.dumps({"email": email, "password": password}),
                         headers={**transport, "Content-Type": "application/json"})
            response = conn.getresponse()
            if response.status != expected:
                raise RuntimeError(f"Password sign-in returned HTTP {response.status}, expected {expected}.")
            if expected == 204:
                jar = cookies.SimpleCookie(response.getheader("Set-Cookie", ""))
                ticket = jar["__Host-mlc-session"]
                if not (ticket["httponly"] and ticket["secure"] and ticket["samesite"].lower() == "strict"):
                    raise RuntimeError("Invalid session cookie attributes.")
                return ticket.key + "=" + ticket.value
        finally:
            conn.close()

    def console(session, method, path, body=None, code=200):
        return request(hosted, method, base + path,
                       {**transport, "X-MLC-Request": "console", "Cookie": session}, body, code)

    grant = {"connectionId": "demo", "database": "mlc-sandbox", "collection": "orders"}
    with ExitStack() as cleanup:
        label = "verify-offboarding-" + secrets.token_hex(8)
        expires = (datetime.now(timezone.utc) + timedelta(minutes=15)).isoformat()
        reviewed = reviewed_grants([grant], lambda path: request(gateway, "GET", base + path, admin))
        issued = request(gateway, "POST", base + "tokens", admin,
                         {"label": label, "grants": reviewed, "expiresAt": expires}, 201)
        key_id = issued["token"]["id"]
        cleanup.callback(request, gateway, "DELETE", base + "tokens/" + key_id, admin, None, 204)
        shared = {**reporting, "Authorization": "Bearer " + issued["secret"]}
        request(gateway, "GET", base + "audit", shared, expected=403)
        request(gateway, "GET", "/api/v1/connections", shared)

        created = request(gateway, "POST", base + "users", admin, {"email": email, "role": "viewer"}, 201)
        user_id = created["user"]["id"]
        member = base + "users/" + user_id
        temporary = created["temporaryPassword"]
        password = secrets.token_urlsafe(24)

        def revision():
            users = request(gateway, "GET", base + "users", admin)["users"]
            return next(u["revision"] for u in users if u["id"] == user_id)

        try:
            require(created["user"]["temporaryPasswordExpiresAt"], "Missing temporary password deadline")
            session = login(temporary)
            require(console(session, "GET", "me")["mustChangePassword"], "Missing initial password reset")
            console(session, "GET", "datasets", code=403)
            console(session, "POST", "password", {"currentPassword": temporary, "newPassword": password}, 204)
            console(session, "GET", "me", code=401)
            login(temporary, 401)
            session = login(password)
            require(not console(session, "GET", "me")["mustChangePassword"], "Password change did not persist")
            require(all(set(d) == {"id"} for d in console(session, "GET", "datasets")["datasets"]),
                    "Viewer received non-public dataset metadata")
            for path in ["users", "connections", "tokens", "audit"]:
                console(session, "GET", path, code=403)
            console(session, "PUT", "audit", {"retentionDays": 0}, 403)
            sample = {**grant, "pipeline": [{"$match": {"amount": 42}}]}
            console(session, "POST", "workspace/explain", sample, 403)
            request(gateway, "PUT", member, admin, {"role": "editor", "disabled": False, "revision": revision()})
            console(session, "GET", "me", code=401)
            session = login(password)
            require(console(session, "GET", "me")["role"] == "editor", "Role change did not persist")
            console(session, "GET", "audit", code=403)
            require(any(c["id"] == "demo" for c in console(session, "GET", "connections")["connections"]),
                    "Missing fixture connection")
            result = console(session, "POST", "workspace/preview", {
                **grant, "pipeline": [{"$sort": {"amount": -1, "_id": 1}}, {"$limit": 1},
                                      {"$project": {"_id": 0, "amount": 1}}]})
            require(result["rows"] == [[42]], "Unexpected preview")
            require(console(session, "POST", "workspace/explain", sample)["documentsExamined"] >= 1,
                    "Unexpected explain plan")
            console(session, "POST", "tokens", {}, 403)
            reset = request(gateway, "POST", member + "/reset-password", admin, {"revision": revision()})
            console(session, "GET", "me", code=401)
            login(password, 401)
            session = login(reset["temporaryPassword"])
            require(console(session, "GET", "me")["mustChangePassword"], "Missing reset requirement")
        finally:
            previous = revision()
            request(gateway, "PUT", member, admin, {"role": "viewer", "disabled": True, "revision": previous})
        request(gateway, "PUT", member, admin, {"role": "editor", "disabled": False, "revision": previous}, 409)
        request(gateway, "POST", member + "/reset-password", admin, {"revision": previous}, 409)
        console(session, "GET", "me", code=401)
        login(reset["temporaryPassword"], 401)
        # A separate reporting key can still read its grant until explicitly revoked.
        require(request(gateway, "GET", "/api/v1/connections", shared) == {"connections": ["demo"]},
                "Offboarding changed a separately issued reporting key")
    request(gateway, "GET", "/api/v1/connections", shared, expected=401)

    rows = events(request(gateway, "GET", base + "audit", admin), email, temporary, password,
                  reset["temporaryPassword"], issued["secret"], label, "$match", "$project")
    successful(rows, "operator", "user.create", user_id)
    successful(rows, user_id, "user.password", user_id)
    changes = successful(rows, "operator", "user.update", user_id)
    require(len({change["revision"] for change in changes}) == 2, "Missing role change or disablement")
    successful(rows, "operator", "user.reset_password", user_id)
    successful(rows, "operator", "reporting.issue", key_id)
    successful(rows, "operator", "reporting.revoke", key_id)
    print("Verified private sign-in, role changes, owner-only audit, session invalidation and separate key revocation.")


if __name__ == "__main__":
    verify()
