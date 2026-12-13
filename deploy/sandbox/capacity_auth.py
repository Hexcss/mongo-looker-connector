"""Access only the digest-pinned, IAM-private sandbox rehearsal gateway."""
import json
import os

from console import _gcloud
from rehearsal import GATEWAY, Target, require
from report_smoke import request


def check_limits(template):
    limits = template.get("metadata", {}).get("annotations", {})
    require(limits.get("autoscaling.knative.dev/maxScale") == "1"
            and template.get("spec", {}).get("containerConcurrency") == 4,
            "The rehearsal burst requires one gateway instance with four request slots.")


def rehearsal_clients(*, burst=False):
    project, region = os.environ["PROJECT_ID"], os.getenv("TF_VAR_region", "europe-west1")
    require(project == "mongo-looker-connector", "Use the disposable sandbox deployment.")
    target = Target(project, region, os.environ["TF_VAR_image_uri"])

    def cloud(*args):
        return _gcloud(project, os.environ["OPERATOR_ACCOUNT"], *args)

    service = json.loads(cloud("run", "services", "describe", GATEWAY, f"--region={region}", "--format=json"))
    host = target.service(service, GATEWAY, False)
    if burst:
        check_limits(service["spec"]["template"])
    request(host, "GET", "/health", {}, expected=(401, 403))
    transport = {"X-Serverless-Authorization": "Bearer " + cloud("auth", "print-identity-token")}
    build = request(host, "GET", "/version", transport)
    require(build["version"] == os.environ["EXPECTED_VERSION"] and build["revision"]
            and (not os.getenv("EXPECTED_REVISION") or build["revision"] == os.environ["EXPECTED_REVISION"]),
            "Unexpected rehearsal build.")
    proof = request("iamcredentials.googleapis.com", "POST",
                    f"/v1/projects/-/serviceAccounts/{target.email}:generateIdToken",
                    {"Authorization": "Bearer " + cloud("auth", "print-access-token")},
                    {"audience": target.audience, "includeEmail": True})
    admin = {**transport, "X-MLC-Admin-Assertion": proof["token"], "X-MLC-Request": "console"}
    return host, transport, admin
