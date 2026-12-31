#!/usr/bin/env python3
"""Prepare a Looker Studio connector for registered gateway URLs or private Cloud Run."""
import argparse
import json
import re
import subprocess
from pathlib import Path
from urllib.parse import urlsplit

parser = argparse.ArgumentParser(description=__doc__)
mode = parser.add_mutually_exclusive_group(required=True)
mode.add_argument("--gateway-origin", action="append", help="Registered public HTTPS gateway, repeatable")
mode.add_argument("--gateway-url", help="Private Cloud Run origin for the IAM connector")
mode.add_argument("--gallery-bucket", help="Private publisher registry bucket")
mode.add_argument("--gallery-dir", type=Path, help="Local publisher registry directory")
parser.add_argument("--site-origin", help="Website HTTPS origin for the gallery package")
parser.add_argument("--publisher", help="Display name of the gallery publisher")
parser.add_argument("--invoker", help="Reporting service account for the private IAM connector")
parser.add_argument("--output", type=Path, required=True)
args = parser.parse_args()
src = Path(__file__).resolve().parent
out = args.output
if out.resolve() == src:
    parser.error("Use a separate installation directory.")
manifest = json.loads((src / "appsscript.json").read_text())
code = (src / "Code.gs").read_text()
if args.gallery_bucket is not None or args.gallery_dir is not None:
    import gallery
    if args.invoker or out.exists():
        parser.error("Use a new output directory and omit the IAM invoker for the gallery package.")
    try:
        entries = gallery.approved(args.gallery_bucket, args.gallery_dir)
        installation, code = gallery.render(manifest, code, entries, args.site_origin, args.publisher)
    except (ValueError, subprocess.SubprocessError, OSError) as exc:
        parser.error(str(exc))
elif args.site_origin or args.publisher:
    parser.error("Use a gallery registry with --site-origin and --publisher.")
elif args.gateway_origin:
    if args.invoker:
        parser.error("--invoker only applies to --gateway-url.")
    origins = []
    for value in args.gateway_origin:
        origin = value.removesuffix("/").lower()
        if not re.fullmatch(r"https://(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?::[1-9][0-9]{0,4})?", origin):
            parser.error("Register an HTTPS origin with no path, credentials, query, or fragment.")
        try:
            urlsplit(origin).port
        except ValueError:
            parser.error("Invalid gateway port.")
        if origin not in origins:
            origins.append(origin)
    manifest["urlFetchWhitelist"] = [origin + "/api/v1/" for origin in origins]
    manifest["oauthScopes"] = ["https://www.googleapis.com/auth/script.external_request"]
    manifest["dataStudio"]["authType"] = ["PATH_KEY"]
    manifest["dataStudio"]["description"] = "Connect to a reporting gateway with its HTTPS URL and a scoped reporting token. Open a saved dataset from the workspace, explore collections, or write an aggregation."
    installation = "const MLC_GATEWAY_ORIGINS = Object.freeze(" + json.dumps(origins) + ");\n"
else:
    url = args.gateway_url.rstrip("/")
    if not re.fullmatch(r"https://(?:[a-z0-9-]+\.)+run\.app", url):
        parser.error("Use the HTTPS run.app service URL from Terraform.")
    if not args.invoker or not re.fullmatch(r"[a-z][a-z0-9-]+@[a-z0-9-]+\.iam\.gserviceaccount\.com", args.invoker):
        parser.error("Use the reporting service account email from Terraform.")
    manifest["urlFetchWhitelist"] = [
        url + "/api/v1/",
        "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/" + args.invoker + ":generateIdToken",
    ]
    installation = ("const MLC_GATEWAY_URL = " + json.dumps(url) + ";\n" +
                    "const MLC_INVOKER = " + json.dumps(args.invoker) + ";\n")
out.mkdir(parents=True, exist_ok=True)
(out / "appsscript.json").write_text(json.dumps(manifest, indent=2) + "\n")
(out / "Installation.gs").write_text(installation)
(out / "Code.gs").write_text(code)
