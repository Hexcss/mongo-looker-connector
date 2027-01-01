#!/usr/bin/env python3
"""Exercise a reviewed gallery build on the sandbox, without requiring browser consent."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from urllib.parse import quote

from console import _gcloud
from report_smoke import request, sandbox_clients
import sales_report
from setup_check import CONNECTOR, SALES, temporary_key


def reporting_origin(hostname, manifest):
    if not re.fullmatch(r"([a-z0-9][a-z0-9-]*\.)+[a-z]{2,63}", hostname):
        raise ValueError("Provide the approved sandbox reporting hostname without a scheme or path.")
    origin = "https://" + hostname
    if origin + "/api/v1/" not in manifest["urlFetchWhitelist"]:
        raise ValueError("The reviewed build does not include this sandbox reporting origin.")
    # Registration alone does not entitle an origin to receive the sandbox fixture key.
    mapping = json.loads(_gcloud(
        os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"], "beta", "run", "domain-mappings",
        "describe", "--domain=" + hostname, "--region=" + os.getenv("TF_VAR_region", "europe-west1"),
        "--format=json(metadata.name,spec.routeName,status.conditions)"))
    if (mapping["metadata"]["name"] != hostname or mapping["spec"]["routeName"] != "mlc-console"
            or not any(c["type"] == "Ready" and c["status"] == "True" for c in mapping["status"]["conditions"])):
        raise ValueError("Expected a ready mapping to the sandbox reporting proxy.")
    return origin


def reviewed_files(package, site):
    # Execute exactly the bytes reviewed, even if a fresh export replaces the input directory.
    names = {"appsscript.json", "Installation.gs", "Code.gs"}
    if {p.name for p in package.iterdir()} != names:
        raise ValueError("Provide the three files from a clean gallery build.")
    files = {name: (package / name).read_text(encoding="utf-8") for name in names}
    with tempfile.TemporaryDirectory() as work:
        for name, content in files.items():
            (Path(work) / name).write_text(content, encoding="utf-8")
        subprocess.run([sys.executable, "-B", str(CONNECTOR / "review.py"), "--site-origin", site,
                        "--package", work], check=True)
    return files


def verify(package, site, hostname):
    files = reviewed_files(package, site)
    origin = reporting_origin(hostname, json.loads(files["appsscript.json"]))
    gallery = {"settings": files["Installation.gs"], "source": files["Code.gs"],
               "rows": sales_report.expected_rows(), "schema": SALES}
    params = {"gatewayOrigin": quote(origin, safe=""), "connectionId": "%40datasets",
              "collection": sales_report.DATASET, "dateField": "firstOrderAt"}
    host, _, admin = sandbox_clients()
    with temporary_key(host, admin) as key:
        subprocess.run(["node", str(Path(__file__).with_name("workspace_connector.mjs"))],
                       text=True, check=True, timeout=360, input=json.dumps({
                           "origin": origin, "connectorConfig": json.dumps(params),
                           "gallery": gallery, "key": key,
                       }))
    request(hostname, "GET", "/api/v1/connections", {"X-MLC-Token": key}, expected=401)
    print("Verified credential reset and revocation. Test consent and rendering separately in Data Studio.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--site-origin", required=True)
    parser.add_argument("--package", type=Path, required=True)
    args = parser.parse_args()
    verify(args.package, args.site_origin, os.environ["TF_VAR_reporting_hostname"])
