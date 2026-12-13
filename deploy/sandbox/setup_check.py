#!/usr/bin/env python3
"""Check a generic connector package, workspace handoff and reporting grants."""
import argparse
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import tempfile
from urllib.parse import parse_qs, quote, urlsplit

from console import _gcloud
from reviewed_grants import reviewed_grants
from report_smoke import request, sandbox_clients
import sales_report

CONNECTOR = Path(__file__).resolve().parents[2] / "connector"
GOOGLE_LINKS = ("https://lookerstudio.google.com/datasources/create?",
                "https://datastudio.google.com/datasources/create?")
SALES = {"firstOrderAt": "YEAR_MONTH_DAY_SECOND", "region": "TEXT", "territory": "TEXT",
         "channel": "TEXT", "orders": "NUMBER", "revenueEUR": "NUMBER"}
ORDERS_DATASET = "setup-orders"
ORDERS_FIELDS = {"_id": "TEXT", "amount": "NUMBER", "orderedAt": "YEAR_MONTH_DAY_SECOND"}


class SetupError(Exception):
    """Fixed diagnostics only. Never include a key, link, pipeline or response body."""


class SetupParser(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, "Invalid arguments. Use --help and keep reporting credentials in --key-file.\n")


def unique_object(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise SetupError("Duplicate property in the manifest or handoff.")
    return result


def check_link(link, deployment, origin=None, dataset=None):
    if not re.fullmatch(r"[a-zA-Z0-9_-]{8,256}", deployment):
        raise SetupError("Supply the expected deployment ID from Apps Script.")
    if not link.startswith(GOOGLE_LINKS) or "#" in link or re.search(r"[\x00-\x20\x7f]", link):
        raise SetupError("Use the original Looker Studio handoff URL.")
    try:
        params = parse_qs(link.partition('?')[2], strict_parsing=True, keep_blank_values=True, max_num_fields=2)
        if params.pop("connectorId", []) != [deployment]:
            raise SetupError("Deployment ID mismatch. Check the versioned connector selected for this link.")
        if origin is None:
            if params:
                raise SetupError("The pinned connector needs its own plain deployment link.")
            return
        if set(params) == {"connectorConfig"}:
            actual = json.loads(params["connectorConfig"][0], object_pairs_hook=unique_object)
            if actual == {"gatewayOrigin": quote(origin, safe=""), "connectionId": "%40datasets",
                          "collection": dataset}:
                return
    except ValueError:
        pass
    raise SetupError("The handoff must contain only the selected reporting origin and published dataset.")


def package(directory, origin, invoker=None):
    mode = ["--gateway-url", origin, "--invoker", invoker] if invoker else ["--gateway-origin", origin]
    subprocess.run([sys.executable, str(CONNECTOR / "package.py"), *mode, "--output", str(directory)],
                   check=True, capture_output=True, timeout=15)


def check_package(directory, origin, invoker=None):
    """Check local generated files as data. Never run a supplied script with a credential."""
    manifest = json.loads((directory / "appsscript.json").read_text(), object_pairs_hook=unique_object)
    whitelist = [origin + "/api/v1/"]
    scopes = ["https://www.googleapis.com/auth/script.external_request"]
    if invoker:
        whitelist.append("https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/" + invoker + ":generateIdToken")
        scopes.append("https://www.googleapis.com/auth/iam")
        settings = f'const MLC_GATEWAY_URL = "{origin}";\nconst MLC_INVOKER = "{invoker}";'
    else:
        settings = f'const MLC_GATEWAY_ORIGINS = Object.freeze(["{origin}"]);'
    if (manifest["dataStudio"]["authType"] != (["KEY"] if invoker else ["PATH_KEY"])
            or sorted(manifest["oauthScopes"]) != sorted(scopes)
            or sorted(manifest["urlFetchWhitelist"]) != sorted(whitelist)
            or (directory / "Installation.gs").read_text().strip() != settings):
        raise SetupError("Package mismatch. Check the HTTPS origin, auth mode, invoker, scopes and URL allowlist.")
    if (directory / "Code.gs").read_bytes() != (CONNECTOR / "Code.gs").read_bytes():
        raise SetupError("Connector source differs from this checkout. Rebuild the package from the release.")


def read_key(path):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as source:
        info = os.fstat(source.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            raise SetupError("Use a private reporting key file owned by you with mode 0600.")
        raw = source.read(128)
    if not re.fullmatch(rb"mlc_[a-f0-9]{32}\.[a-zA-Z0-9_-]{43}(?:\r?\n)?", raw):
        raise SetupError("Expected one scoped reporting key.")
    return raw.strip().decode("ascii")


def check_schema(schema, fields):
    if not schema:
        raise SetupError("No accessible dataset. Check the published revision and dataset grant.")
    visible = {field["name"]: field["type"] for field in schema["fields"]}
    if not fields.keys() <= visible.keys():
        raise SetupError("Missing field grant. Include the metrics, date and filter fields the chart needs.")
    if any(visible[name] != kind for name, kind in fields.items()):
        raise SetupError("A published field type differs. Review the schema before reconnecting the data source.")


def probe(host, headers, dataset, fields):
    # The host comes from operator configuration or Cloud Run, never the handoff.
    visible = request(host, "GET", "/api/v1/connections", headers, expected=(200, 401, 403))
    if not visible:
        raise SetupError("Access denied. Check the reporting key, expiry and invoker permissions.")
    if "@datasets" not in visible["connections"]:
        raise SetupError("Missing published dataset grant. A collection grant alone cannot open a saved dataset.")
    namespace = {"connectionId": "@datasets", "database": "published", "collection": dataset}
    schema = request(host, "POST", "/api/v1/schema", headers, namespace, (200, 400, 403, 404))
    check_schema(schema, fields)
    return schema


def verify_orders(query):
    """Compare the published two-order fixture using the same dates as the first chart."""
    expected = [["order-001", 42, "20261101120000"], ["order-002", 17, "20261102153000"]]
    fields = list(ORDERS_FIELDS)
    for count in (2, 1):
        result = query({
            "connectionId": "@datasets", "database": "published", "collection": ORDERS_DATASET,
            "fields": fields, "chartOrder": True,
            "dateRange": {"field": "orderedAt", "startDate": "2026-11-01", "endDate": f"2026-11-0{count}"},
        })
        if result != {"fields": fields, "rows": expected[:count]}:
            raise SetupError("Unexpected orders fixture result. Check the source, schema, sort and UTC date range.")


@contextmanager
def temporary_key(host, admin):
    path = "/api/v1/admin/tokens"
    reviewed = reviewed_grants([{"datasetId": sales_report.DATASET, "fields": list(SALES)}], lambda path: request(host, "GET", "/api/v1/admin/" + path, admin))
    issued = request(host, "POST", path, admin, {
        "label": "setup-check-" + secrets.token_hex(6),
        "expiresAt": (datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat(),
        "grants": reviewed,
    }, 201)
    try:
        yield issued["secret"]
    finally:
        request(host, "DELETE", path + "/" + issued["token"]["id"], admin, expected=204)


def sandbox(args, deployment):
    project, account = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
    region = os.getenv("TF_VAR_region", "europe-west1")
    public = _gcloud(project, account, "run", "services", "describe", "mlc-console",
                     "--region=" + region, "--format=value(status.url)")
    if not re.fullmatch(r"https://mlc-console-[a-z0-9.-]+\.run\.app", public):
        raise SetupError("Unexpected sandbox reporting origin.")
    host, transport, admin = sandbox_clients()
    if not re.fullmatch(r"mlc-sandbox-[a-z0-9.-]+\.run\.app", host):
        raise SetupError("Unexpected private gateway origin.")
    invoker = f"mlc-reporting@{project}.iam.gserviceaccount.com"
    handoff = request(host, "GET", "/api/v1/admin/workspace/looker/" + sales_report.DATASET,
                      admin, expected=(200, 404, 503))
    if not handoff or handoff["datasetId"] != sales_report.DATASET:
        raise SetupError("Publish the sales dataset and configure looker_handoff before testing.")
    check_link(handoff["url"], deployment, public, sales_report.DATASET)
    with tempfile.TemporaryDirectory() as work:
        for directory, origin, identity in ((args.package, public, None),
                                            (args.pinned_package, "https://" + host, invoker)):
            if not directory:
                directory = Path(work) / ("pinned" if identity else "generic")
                package(directory, origin, identity)
            check_package(directory, origin, identity)
    with temporary_key(host, admin) as key:
        headers = {"X-MLC-Token": key}
        public_host = urlsplit(public).netloc
        generic = probe(public_host, headers, sales_report.DATASET, SALES)
        private = probe(host, {**transport, **headers}, sales_report.DATASET, SALES)
        if private != generic or len(generic["fields"]) != len(SALES):
            raise SetupError("Public and private readers must expose exactly the same six sales fields.")
        sales_report.verify(public_host, key)
    request(public_host, "GET", "/api/v1/connections", headers, expected=401)
    print("Verified local generic and pinned packages, sales handoff, both reporting paths and key revocation.")


def check(args):
    deployment = os.getenv("EXPECTED_CONNECTOR_ID", "")
    if args.fixture_orders and (args.sandbox or args.dataset is not None or args.field):
        raise SetupError("Use --fixture-orders separately from --sandbox, --dataset and --field.")
    if args.pinned_link_file:
        pinned = os.getenv("EXPECTED_PINNED_CONNECTOR_ID", "")
        if pinned == deployment:
            raise SetupError("Generic and pinned deployment IDs must differ.")
        check_link(args.pinned_link_file.read_text().strip(), pinned)
        print("Verified pinned connector link against its expected deployment ID.")
    if args.sandbox:
        if any((args.origin, args.dataset, args.field, args.link_file, args.key_file)):
            raise SetupError("Sandbox mode discovers its own settings and issues a disposable credential.")
        sandbox(args, deployment)
        return
    if args.pinned_package or not all((args.origin, args.package, args.link_file, args.key_file)):
        raise SetupError("Provide --origin, --package, --link-file and --key-file or use --sandbox.")
    label = r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?"
    if not re.fullmatch(rf"https://(?:{label}\.)+{label}(?::[1-9][0-9]{{0,4}})?", args.origin):
        raise SetupError("Use the trusted lowercase HTTPS reporting origin without a trailing slash.")
    # Validate the optional port before opening the credential file.
    address = urlsplit(args.origin)
    try:
        address.port
    except ValueError:
        raise SetupError("Invalid reporting port.") from None
    dataset = ORDERS_DATASET if args.fixture_orders else args.dataset
    if not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", dataset or "") or not (args.fixture_orders or args.field):
        raise SetupError("Use --dataset and --field for a published dataset or --fixture-orders for setup-orders.")
    fields = dict(ORDERS_FIELDS) if args.fixture_orders else {}
    for value in args.field or []:
        name, _, kind = value.rpartition(":")
        if not name or name in fields or kind not in {"TEXT", "NUMBER", "BOOLEAN", "YEAR_MONTH_DAY_SECOND"}:
            raise SetupError("Use one --field name:TYPE per required chart field.")
        fields[name] = kind
    check_link(args.link_file.read_text().strip(), deployment, args.origin, dataset)
    check_package(args.package, args.origin)
    headers = {"X-MLC-Token": read_key(args.key_file)}
    probe(address.netloc, headers, dataset, fields)
    if args.fixture_orders:
        verify_orders(lambda body: request(address.netloc, "POST", "/api/v1/query", headers, body))
        print("Verified both orders and the November 1 filter with totals of 59 and 42.")
    print("Verified the local connector, handoff, dataset grant and required field types.")


def main():
    parser = SetupParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--sandbox", action="store_true", help="Check November sales with a temporary reporting key.")
    parser.add_argument("--fixture-orders", action="store_true", help="Check the setup-orders fixture and date filters.")
    parser.add_argument("--origin", help="Trusted public HTTPS reporting origin from installation settings.")
    parser.add_argument("--package", type=Path, help="Local single-origin generic connector directory.")
    parser.add_argument("--pinned-package", type=Path, help="Local private connector directory for --sandbox.")
    parser.add_argument("--pinned-link-file", type=Path, help="Optional pinned deployment URL to check separately.")
    parser.add_argument("--link-file", type=Path, help="Saved URL from Open in Looker Studio.")
    parser.add_argument("--key-file", type=Path, help="Private file holding one reporting key.")
    parser.add_argument("--dataset")
    parser.add_argument("--field", action="append", help="Required field such as amount:NUMBER. Repeat for each field.")
    try:
        check(parser.parse_args())
    except SetupError as exc:
        parser.exit(1, str(exc) + "\n")
    except (OSError, RuntimeError, ValueError, TypeError, KeyError, subprocess.SubprocessError, http.client.HTTPException):
        parser.exit(1, "Setup check failed. Verify the input files, account permissions, network and gateway status.\n")


if __name__ == "__main__":
    main()
