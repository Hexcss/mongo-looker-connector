#!/usr/bin/env python3
"""Check the real public pages and optionally the exact three files for Google review."""
import argparse
import http.client
from html import escape
import json
from pathlib import Path
import re
import sys
import urllib.parse

import gallery

HERE = Path(__file__).parent
PAGES = {
    "/": ['href="/privacy"', 'href="/terms"', 'href="/setup"', 'href="/register"'],
    "/privacy": ["Google API Services User Data Policy", "mailto:", "Reporting credentials"],
    "/terms": ["Terms of use", "mailto:"],
    "/support": ["mailto:", "reporting key"],
    "/setup": ["Google", "Path", "Key"],
    "/register": ["Reporting gateway URL", "Generate DNS record"]
}


def check_package(directory, site):
    expected = {"appsscript.json", "Code.gs", "Installation.gs"}
    if {p.name for p in directory.iterdir()} != expected:
        raise ValueError("Provide the three files from a clean gallery build.")
    manifest = json.loads((directory / "appsscript.json").read_text())
    publisher = manifest["dataStudio"]["company"]
    settings = (directory / "Installation.gs").read_text()
    match = re.search(r"^const MLC_REGISTRATIONS = Object.freeze\((.+)\);$", settings, re.M)
    if not match:
        raise ValueError("Missing gallery registration bindings.")
    names = json.loads(match[1])
    if not publisher or not isinstance(names, dict) or not names or not all(
            gallery.ORIGIN.fullmatch(k) and re.fullmatch("[0-9a-f]{64}", v) for k,v in names.items()):
        raise ValueError("Unexpected gateway bindings.")
    template = json.loads((HERE / "appsscript.json").read_text())
    rendered, code = gallery.render_package(template, (HERE / "Code.gs").read_text(), names, site, publisher)
    if manifest != template or settings != rendered or code != (directory / "Code.gs").read_text():
        raise ValueError("Manifest, public gateway settings or code differ from the expected gallery package.")
    return publisher


def check_page(path, body, preview, publisher):
    html = body.decode("utf-8")
    if 'data-stage="public"' not in html and not (preview and 'data-stage="preview"' in html):
        raise ValueError("The live site must have approved policies and open registration.")
    if not all(text in html for text in ["MongoDB Reporting", *PAGES[path]]):
        raise ValueError(f"Check the content or contact information on {path}.")
    if publisher and escape(publisher) not in html:
        raise ValueError("Check the publisher name on the website and manifest.")


def fetch(site, path):
    with_host = urllib.parse.urlsplit(site).hostname
    conn = http.client.HTTPSConnection(with_host, timeout=12)
    try:
        conn.request("GET", path)
        resp = conn.getresponse()
        body = resp.read(512001)
        if resp.status != 200 or len(body) > 512000:
            raise ValueError(f"Expected a direct HTTPS 200 on {path}, got {resp.status}.")
        return body
    finally:
        conn.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--site-origin", required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--preview", action="store_true", help="Allow drafts and check site only")
    mode.add_argument("--package", type=Path, help="Local gallery build or downloaded versioned deployment")
    args = parser.parse_args()
    site = args.site_origin
    if not gallery.ORIGIN.fullmatch(site):
        parser.error("Use a public HTTPS origin with no path.")
    publisher = check_package(args.package, site) if args.package else ""
    for path in PAGES:
        check_page(path, fetch(site, path), args.preview, publisher)
        print("PASS",path)
    if fetch(site, "/assets/mark.png") != (HERE.parent/"cmd/website/assets/mark.png").read_bytes():
        raise ValueError("The website logo differs from this build.")
    print("PASS brand asset")
    if args.preview:
        print("Website preview only. OAuth and gallery review remain pending.")
    else:
        print("Package and website match. Verify consent with a new account and test the versioned deployment.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, TypeError, KeyError, http.client.HTTPException) as exc:
        sys.exit(f"Review check failed: {exc}")
