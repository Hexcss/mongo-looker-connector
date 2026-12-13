#!/usr/bin/env python3
"""Read the trusted owner_bootstrap Terraform output from stdin and create the first owner."""
import argparse
import http.client
import json
import os
from pathlib import Path
import re
import subprocess
import sys


class BootstrapError(Exception):
    """Only explicit, credential-free messages may be printed."""


def post(host, path, headers, body, expected):
    connection = http.client.HTTPSConnection(host, timeout=30)
    try:
        connection.request("POST", path, body=json.dumps(body), headers={"Content-Type": "application/json", **headers})
        response = connection.getresponse()
        if response.status != expected:
            service = "Google IAM" if expected == 200 else "Gateway"
            raise BootstrapError(f"{service} returned HTTP {response.status}.")
        return json.loads(response.read(65536))
    finally:
        connection.close()


def create_owner(config, output):
    if not isinstance(config, dict):
        raise ValueError("Bootstrap is disabled.")
    project, operator = config["project"], config["operator"]
    gateway, proof, audience = config["gateway"], config["proof"], config["audience"]
    match = re.fullmatch(r"https://([a-z][a-z0-9-]{1,14}[a-z0-9])-gateway-[0-9]+\.([a-z]+-[a-z]+[0-9]+)\.run\.app", gateway)
    if not match or not re.fullmatch(r"[a-z][a-z0-9-]{4,28}[a-z0-9]", project):
        raise ValueError("Invalid production endpoint.")
    prefix, region = match.groups()
    if (proof != f"{prefix}-proof@{project}.iam.gserviceaccount.com" or
            audience != f"https://mlc-admin.invalid/projects/{project}/locations/{region}/services/{prefix}-gateway"):
        raise ValueError("Invalid proof identity.")

    def token(command):
        return subprocess.check_output(
            ["gcloud", "auth", command, f"--account={operator}", f"--project={project}", "--quiet"],
            text=True, timeout=60, stderr=subprocess.DEVNULL,
        ).strip()

    # Reserve the destination before requesting a one-time credential.
    fd = os.open(output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as dest:
            identity = token("print-identity-token")
            assertion = post("iamcredentials.googleapis.com", f"/v1/projects/-/serviceAccounts/{proof}:generateIdToken",
                             {"Authorization": "Bearer " + token("print-access-token")},
                             {"audience": audience, "includeEmail": True}, 200)["token"]
            password = post(gateway[8:], "/api/v1/admin/bootstrap-owner", {
                "X-Serverless-Authorization": "Bearer " + identity,
                "X-MLC-Admin-Assertion": assertion,
                "X-MLC-Request": "console",
            }, {"email": operator}, 201)["temporaryPassword"]
            if not isinstance(password, str) or not re.fullmatch(r"[A-Za-z0-9_-]{24,72}", password):
                raise BootstrapError("Invalid gateway credential response.")
            dest.write(password + "\n")
            dest.flush()
            os.fsync(dest.fileno())
    except Exception:
        if output.stat().st_size == 0:
            output.unlink()
        raise


def main(args=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--password-file", type=Path, required=True, help="new file outside the repository")
    options = parser.parse_args(args)
    try:
        create_owner(json.load(sys.stdin), options.password_file.expanduser())
    except FileExistsError:
        parser.exit(1, "The password file already exists. Choose a new path.\n")
    except BootstrapError as err:
        parser.exit(1, f"{err}\n")
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError, http.client.HTTPException):
        parser.exit(1, "Bootstrap failed. Check Terraform output, gcloud sign-in and the destination file.\n")
    print("Created the owner. Remove bootstrap_operator and apply the updated permissions now.")


if __name__ == "__main__":
    main()
