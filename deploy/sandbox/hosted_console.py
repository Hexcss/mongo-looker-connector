#!/usr/bin/env python3
"""Open a short-lived session on the hosted admin console."""
import argparse
import http.client
import json
import os
import re
import webbrowser

from console import ConsoleServer, _gcloud, admin_tokens, service_url


def login_ticket(project, account, region):
    url = service_url(project, account, region)
    iam, proof = admin_tokens(project, account, region)
    conn = http.client.HTTPSConnection(url.removeprefix("https://"), timeout=30)
    try:
        conn.request("POST", "/api/v1/admin/hosted-ticket", body=b"{}",
                     headers={"X-Serverless-Authorization": "Bearer " + iam,
                              "X-MLC-Admin-Assertion": proof, "X-MLC-Request": "console",
                              "Content-Type": "application/json"})
        response = conn.getresponse()
        if response.status != 201:
            raise RuntimeError(f"The gateway declined hosted login (HTTP {response.status}).")
        ticket = json.loads(response.read(1024))["ticket"]
        if not re.fullmatch(r"[A-Za-z0-9_-]{43}", ticket):
            raise RuntimeError("The gateway returned an invalid ticket.")
        return ticket
    finally:
        conn.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--print-url", action="store_true", help="print a one-use URL for a browser on this machine")
    parser.add_argument("--team", action="store_true", help="use a named workspace login instead of an operator ticket")
    args = parser.parse_args()
    project, account = os.environ.get("PROJECT_ID"), os.environ.get("OPERATOR_ACCOUNT")
    if not project or not account:
        parser.error("Set PROJECT_ID and OPERATOR_ACCOUNT.")
    region = os.getenv("TF_VAR_region", "europe-west1")
    hosted = _gcloud(project, account, "run", "services", "describe", "mlc-admin",
                     f"--region={region}", "--format=value(status.url)")
    if not re.fullmatch(r"https://[a-z0-9-]+(?:\.[a-z0-9-]+)*\.run\.app", hosted):
        raise SystemExit("The private portal has no valid Cloud Run URL.")

    def mint():
        return (_gcloud(project, account, "auth", "print-identity-token"),)

    with ConsoleServer(hosted.removeprefix("https://"), mint, hosted=True) as server:
        server.tokens()
        address = f"http://{server.host}{server.entry_path}"
        if not args.team:
            address += "#" + login_ticket(project, account, region)
        if args.print_url:
            print(address, flush=True)
        elif not webbrowser.open(address, new=2):
            raise SystemExit("Could not open a browser. Run again with --print-url.")
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
