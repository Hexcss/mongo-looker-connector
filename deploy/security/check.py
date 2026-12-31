"""Verify the standalone archive and its dependencies before release."""
import argparse
from collections import Counter
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "deploy/selfhost"))

import catalog
from release_image import ReleaseError, load_release

TRIVY = "0.77.0"
TRIVY_SHA256 = "c9504e6ff8184b91e8e7266c84ad8538f76347f1e5488e07cb083855883cd9a6"
GOVULNCHECK = "v1.11.0"


def digest(path):
    with path.open("rb") as source:
        checksum = hashlib.sha256()
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            checksum.update(chunk)
    return checksum.hexdigest()


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def install_tools(work):
    package = work / "trivy.tar.gz"
    run("curl", "--fail", "--silent", "--show-error", "--location", "--retry", "3",
        "--proto", "=https", "--output", package,
        f"https://github.com/aquasecurity/trivy/releases/download/v{TRIVY}/trivy_{TRIVY}_Linux-64bit.tar.gz")
    if digest(package) != TRIVY_SHA256:
        raise ValueError("Unexpected Trivy archive checksum")
    run("tar", "-xzf", package, "-C", work, "trivy")
    run("go", "install", f"golang.org/x/vuln/cmd/govulncheck@{GOVULNCHECK}", env=dict(os.environ, GOBIN=str(work)))


def assess(target, report, image_id):
    """Fail closed on missing coverage, mismatched images and severe advisories."""
    kind, required = {
        "gateway": ("gobinary", {"stdlib"}),
        "catalog": ("ubuntu", {
            "mongodb-org-server", "mongodb-mongosh", "libc6", "libssl3", "libcurl4",
            "libgssapi-krb5-2", "libkrb5-3", "libk5crypto3", "libkrb5support0",
            "libgcc-s1", "libtinfo6", "libgnutls30", "jq", "libjq1", "tar", "gzip",
            "librtmp1", "libpcre2-8-0", "libzstd1",
        }),
        "frontend": ("npm", {"react"}),
    }[target]
    if report["SchemaVersion"] != 2:
        raise ValueError("Unsupported Trivy report schema")
    if target != "frontend" and (not image_id or report["Metadata"]["ImageID"] != image_id):
        raise ValueError(f"{target} scan did not cover the expected image")
    # A reduced runtime must retain scanner coverage of its linked libraries.
    packages = {p["Name"] for result in report["Results"] if result["Type"] == kind
                for p in result.get("Packages", []) if p.get("Version")}
    if missing := required - packages:
        raise ValueError(f"Missing {target} package inventory for {sorted(missing)}")
    counts = Counter()
    fixed = 0
    for result in report["Results"]:
        for finding in result.get("Vulnerabilities", []):
            severity = finding["Severity"]
            if severity not in ("UNKNOWN", "LOW", "MEDIUM", "HIGH", "CRITICAL"):
                raise ValueError("Unknown scanner severity")
            counts[severity] += 1
            if severity in ("HIGH", "CRITICAL"):
                fixed += bool(finding.get("FixedVersion"))
    blocked = counts["HIGH"] + counts["CRITICAL"]
    if blocked:
        raise ValueError(f"{target} HIGH or CRITICAL findings: {fixed} fixable, {blocked-fixed} without a fix")
    return dict(counts)


def catalog_advisories(report):
    """Report each affected package separately, even for a shared advisory."""
    rows = [v for result in report["Results"] for v in result.get("Vulnerabilities", [])]
    return {
        "unique_advisories": len({v["VulnerabilityID"] for v in rows}),
        "with_fixed_version": sum(bool(v.get("FixedVersion")) for v in rows),
        "by_package": dict(sorted(Counter(v["PkgName"] for v in rows).items())),
    }


def scan(work, output, name, image_id):
    raw = output / f"{name}.trivy.json"
    sbom = output / f"{name}.cdx.json"
    args = ("image", "--image-src", "docker", image_id) if image_id else ("fs", "--include-dev-deps", "frontend")
    trivy = work / "trivy"
    # Local scanner preferences must never suppress findings in a release check.
    env = {key: value for key, value in os.environ.items() if not key.startswith("TRIVY_")}
    run(trivy, *args, "--no-progress", "--disable-telemetry", "--ignorefile=", "--offline-scan",
        "--scanners", "vuln", "--list-all-pkgs", "--format", "json", "--output", raw, cwd=work, env=env)
    report = json.loads(raw.read_text())
    counts = assess(name, report, image_id)
    print(f"{name} package findings: {counts or 'none'}", flush=True)
    # Keep local registry aliases and extra tags out of the publishable inventory.
    if image_id:
        report["Metadata"].pop("RepoTags", None)
        report["Metadata"].pop("RepoDigests", None)
        raw.write_text(json.dumps(report))
    run(trivy, "convert", "--scanners", "vuln", "--format", "cyclonedx",
        "--output", sbom, raw, cwd=work, env=env)
    if not json.loads(sbom.read_text())["components"]:
        raise ValueError(f"Empty {name} CycloneDX inventory")
    return counts


def verify(archive, output, work):
    output.mkdir(mode=0o700)
    # Use one private copy for verification and the published evidence digest.
    candidate = work / archive.name
    shutil.copyfile(archive, candidate)
    gateway, version = load_release(candidate, archive.with_name("SHA256SUMS"))
    if version != (ROOT / "VERSION").read_text().strip():
        raise ValueError("Archive and checkout versions differ")
    database = catalog.image_id()
    container = subprocess.check_output(["docker", "create", gateway], text=True).strip()
    try:
        run("docker", "cp", f"{container}:/gateway", work / "gateway")
    finally:
        run("docker", "rm", "-v", container, stdout=subprocess.DEVNULL)

    install_tools(work)
    run("go", "mod", "verify", cwd=ROOT)
    with (output / "go-modules.txt").open("x") as inventory:
        run("go", "list", "-mod=readonly", "-m", "all", cwd=ROOT, stdout=inventory)
    run(work / "govulncheck", "-version")
    run(work / "govulncheck", "./...", cwd=ROOT)
    run(work / "govulncheck", "-mode=binary", work / "gateway")
    frontend = work / "frontend"
    frontend.mkdir()
    for file in ("package.json", "package-lock.json"):
        shutil.copyfile(ROOT / "frontend" / file, frontend / file)
    run("npm", "audit", "--package-lock-only", "--ignore-scripts", "--include=dev", "--audit-level=high", cwd=frontend)
    findings = {name: scan(work, output, name, image) for name, image in (
        ("gateway", gateway), ("catalog", database), ("frontend", None))}
    result = {
        "version": version, "checked_at": datetime.now(timezone.utc).isoformat(),
        "archive_sha256": digest(candidate), "gateway_image": gateway, "catalog_image": database,
        "catalog_recipe_sha256": digest(catalog.RECIPE), "frontend_lock_sha256": digest(frontend / "package-lock.json"),
        "govulncheck": GOVULNCHECK, "trivy": TRIVY, "trivy_findings": findings,
        "catalog_advisories": catalog_advisories(json.loads((output / "catalog.trivy.json").read_text())),
    }
    (output / "checks.json").write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path, help="Gateway archive next to its trusted SHA256SUMS")
    parser.add_argument("output", type=Path, help="New directory for private reports and publishable inventories")
    args = parser.parse_args()
    try:
        with tempfile.TemporaryDirectory() as directory:
            verify(args.archive.resolve(), args.output.resolve(), Path(directory))
    except (OSError, ValueError, ReleaseError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"Security checks failed: {error}\n")
