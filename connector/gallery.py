"""Build the separate public Apps Script package from freshly reviewed registrations."""
import hashlib
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parent.parent
ORIGIN = re.compile(r"https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}")


def approved(bucket, directory):
    store = ["-bucket", bucket] if bucket else ["-dir", str(directory.resolve())]
    result = subprocess.run(["go", "run", "./cmd/registry", *store, "export"],
                            cwd=ROOT, stdout=subprocess.PIPE, text=True, check=True, timeout=180)
    return json.loads(result.stdout)


def render(manifest, source, entries, site, publisher):
    if not site or not ORIGIN.fullmatch(site) or not publisher or not publisher.strip():
        raise ValueError("Supply the public site HTTPS origin and publisher name.")
    if not entries:
        raise ValueError("No approvals. Retire the existing deployment if the last gateway was revoked.")
    registrations = {}
    for entry in entries:
        origin = entry["origin"]
        if not ORIGIN.fullmatch(origin) or not re.fullmatch("[a-f0-9]{32}", entry["id"]) or origin in registrations:
            raise ValueError("Invalid or duplicate approval.")
        # Distinguish re-registrations without publishing the private request reference.
        registrations[origin] = hashlib.sha256((origin + "\n" + entry["id"]).encode()).hexdigest()
    return render_package(manifest, source, registrations, site, publisher)


def render_package(manifest, source, registrations, site, publisher):
    """Render from the public identifiers, also used to verify an exported script."""
    manifest["urlFetchWhitelist"] = [url + "/api/v1/" for url in registrations]
    manifest["oauthScopes"] = ["https://www.googleapis.com/auth/script.external_request"]
    manifest["dataStudio"].update(
        company=publisher.strip(), companyUrl=site + "/", addOnUrl=site + "/",
        logoUrl=site + "/assets/mark.png", privacyPolicyUrl=site + "/privacy",
        termsOfServiceUrl=site + "/terms", supportUrl=site + "/support",
        authType=["PATH_KEY"], sources=["MONGODB"], feeType=["FREE"],
        description="Use a registered gateway URL and a reporting key from your administrator to connect "
                    "MongoDB to Data Studio. Choose a dataset, explore a collection or write a read-only aggregation.")
    settings = ("const MLC_GATEWAY_ORIGINS = Object.freeze(" + json.dumps(list(registrations)) + ");\n"
                "const MLC_REGISTRATIONS = Object.freeze(" + json.dumps(registrations) + ");\n"
                "const MLC_HELP_URL = " + json.dumps(site + "/setup") + ";\n")
    code, sections = re.subn(r"(?ms)^ *// BEGIN PRIVATE IAM\n.*?^ *// END PRIVATE IAM\n", "", source)
    if sections != 2 or any(s in code for s in ("ScriptApp.", "MLC_INVOKER", "iamcredentials.")):
        raise ValueError("Review private IAM code before building the public connector.")
    return settings, code
