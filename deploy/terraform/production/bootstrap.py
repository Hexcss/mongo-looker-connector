#!/usr/bin/env python3
"""Read trusted owner_bootstrap Terraform output and create or recover the primary owner."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import subprocess
import sys


class BootstrapError(Exception):
    """Only explicit, credential-free messages may be printed."""


def request(method, host, path, headers, expected, body=None):
    connection = http.client.HTTPSConnection(host, timeout=30)
    try:
        connection.request(method, path, body=json.dumps(body) if body is not None else None,
                           headers={"Content-Type": "application/json", **headers})
        response = connection.getresponse()
        if response.status != expected:
            service = "Google IAM" if host == "iamcredentials.googleapis.com" else "Gateway"
            raise BootstrapError(f"{service} returned HTTP {response.status}.")
        # A team inventory can be much larger than the credential response.
        limit = 4 * 1024 * 1024 if method == "GET" else 65536
        data = response.read(limit + 1)
        if len(data) > limit:
            raise BootstrapError("Response exceeds the owner helper's size limit.")
        return json.loads(data)
    finally:
        connection.close()


def reset_primary(host, headers, operator):
    users = request("GET", host, "/api/v1/admin/users", headers, 200)["users"]
    if not isinstance(users, list) or not all(isinstance(user, dict) for user in users):
        raise BootstrapError("Invalid user inventory.")
    primary = [user for user in users if user.get("primary") is True]
    email = operator.lower()
    account_id = hashlib.sha256(email.encode()).hexdigest()
    if (len(primary) != 1 or primary[0].get("email") != email or primary[0].get("id") != account_id
            or primary[0].get("disabled") is not False or primary[0].get("role") != "owner"):
        raise BootstrapError("The temporary operator must match the one enabled primary owner.")
    revision = primary[0].get("revision")
    if not isinstance(revision, str) or not revision.strip():
        raise BootstrapError("Missing primary owner revision.")
    return request("POST", host, f"/api/v1/admin/users/{account_id}/reset-password",
                   headers, 200, {"revision": revision})


def issue_owner_password(config, output, *, recover=False):
    if not isinstance(config, dict):
        raise ValueError("Bootstrap is disabled.")
    project, operator = config["project"], config["operator"]
    gateway, proof, audience = config["gateway"], config["proof"], config["audience"]
    match = re.fullmatch(r"https://([a-z][a-z0-9-]{1,14}[a-z0-9])-gateway-[0-9]+\.([a-z]+-[a-z]+[0-9]+)\.run\.app", gateway)
    if not match or not re.fullmatch(r"[a-z][a-z0-9-]{4,28}[a-z0-9]", project):
        raise ValueError("Invalid production endpoint.")
    if not re.fullmatch(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}", operator):
        raise ValueError("Invalid operator identity.")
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
    reserved = os.fstat(fd)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as dest:
            identity = token("print-identity-token")
            assertion = request("POST", "iamcredentials.googleapis.com",
                                f"/v1/projects/-/serviceAccounts/{proof}:generateIdToken",
                                {"Authorization": "Bearer " + token("print-access-token")},
                                200, {"audience": audience, "includeEmail": True})["token"]
            headers = {
                "X-Serverless-Authorization": "Bearer " + identity,
                "X-MLC-Admin-Assertion": assertion,
                "X-MLC-Request": "console",
            }
            if recover:
                result = reset_primary(gateway[8:], headers, operator)
            else:
                result = request("POST", gateway[8:], "/api/v1/admin/bootstrap-owner",
                                 headers, 201, {"email": operator})
            password = result["temporaryPassword"]
            if not isinstance(password, str) or not re.fullmatch(r"[A-Za-z0-9_-]{24,72}", password):
                raise BootstrapError("Invalid gateway credential response.")
            dest.write(password + "\n")
            dest.flush()
            os.fsync(dest.fileno())
    except (Exception, KeyboardInterrupt):
        current = output.lstat()
        if os.path.samestat(current, reserved) and current.st_size == 0:
            output.unlink()
        raise


def main(args=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--recover-owner", action="store_true",
                        help="reset only the existing primary owner matching the temporary operator")
    parser.add_argument("--password-file", type=Path, required=True, help="new file outside the repository")
    options = parser.parse_args(args)
    close = "Remove bootstrap_operator and apply the updated permissions now."
    try:
        issue_owner_password(json.load(sys.stdin), options.password_file.expanduser(), recover=options.recover_owner)
    except KeyboardInterrupt:
        parser.exit(1, f"Interrupted. Check audit history before retrying. {close}\n")
    except FileExistsError:
        parser.exit(1, f"The password file already exists. Choose a new path. {close}\n")
    except BootstrapError as err:
        parser.exit(1, f"{err} {close}\n")
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError, http.client.HTTPException):
        parser.exit(1, f"Check Terraform output, gcloud sign-in, audit history and destination file. {close}\n")
    action = "Reset the primary owner's password." if options.recover_owner else "Created the owner."
    print(action, close)


if __name__ == "__main__":
    main()
