"""Offline regression tests for Looker setup. No Google account or reporting key is needed."""
import json
import os
from pathlib import Path
from types import SimpleNamespace
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import urlencode

import setup_check as check

ORIGIN = "https://reports.example.org"
PRIVATE = "https://mlc-sandbox-abc.run.app"
INVOKER = "mlc-reporting@example-project.iam.gserviceaccount.com"
GENERIC = "Generic-deployment_001"
PINNED = "Private-deployment_002"
BASE = "https://lookerstudio.google.com/datasources/create"
CONFIG = {"gatewayOrigin": "https%3A%2F%2Freports.example.org", "connectionId": "%40datasets", "collection": "sales"}
KEY = "mlc_" + "a" * 32 + "." + "b" * 43


def handoff(config=CONFIG, deployment=GENERIC):
    value = config if isinstance(config, str) else json.dumps(config)
    return BASE + "?" + urlencode({"connectorId": deployment, "connectorConfig": value})


class SetupCheckTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.directory = Path(work.name)

    def test_exact_workspace_target(self):
        check.check_link(handoff(), GENERIC, ORIGIN, "sales")
        for url in (
            handoff(deployment=PINNED), handoff(deployment=GENERIC.lower()),
            handoff(dict(CONFIG, gatewayOrigin="https%3A%2F%2Fevil.example.org")),
            handoff(dict(CONFIG, gatewayOrigin=ORIGIN)),
            handoff(dict(CONFIG, connectionId="demo")), handoff(dict(CONFIG, collection="other")),
            handoff(dict(CONFIG, key=KEY)), handoff('{"collection":"other",' + json.dumps(CONFIG)[1:]),
            handoff().replace("lookerstudio.google.com", "lookerstudio.google.com.example.org"),
            handoff() + "&connectorId=" + GENERIC, handoff() + "#secret", handoff() + "&token=" + KEY,
        ):
            with self.assertRaises(check.SetupError) as error:
                check.check_link(url, GENERIC, ORIGIN, "sales")
            self.assertNotIn(KEY, str(error.exception))

    def test_accepts_google_data_studio_direct_link(self):
        official = BASE.replace("lookerstudio.google.com", "datastudio.google.com")
        check.check_link(official + "?connectorId=" + PINNED, PINNED)
        check.check_link(handoff().replace(BASE, official), GENERIC, ORIGIN, "sales")
        with self.assertRaises(check.SetupError):
            check.check_link(handoff().replace("lookerstudio.google.com", "datastudio.google.com.evil.example"),
                             GENERIC, ORIGIN, "sales")

    def test_missing_dataset_scope_is_detected_before_schema(self):
        with patch.object(check, "request", return_value={"connections": ["demo"]}):
            with self.assertRaisesRegex(check.SetupError, "dataset grant"):
                check.probe("reports.example.org", {"X-MLC-Token": KEY}, "sales", {"amount": "NUMBER"})

    def test_pinned_deployment_never_receives_generic_config(self):
        check.check_link(BASE + "?connectorId=" + PINNED, PINNED)
        for link in (BASE + "?connectorId=" + GENERIC, handoff(deployment=PINNED)):
            with self.assertRaises(check.SetupError):
                check.check_link(link, PINNED)

    def test_generated_packages_and_unregistered_origins(self):
        public, pinned = self.directory / "public", self.directory / "private"
        check.package(public, ORIGIN)
        check.package(pinned, PRIVATE, INVOKER)
        check.check_package(public, ORIGIN)
        check.check_package(pinned, PRIVATE, INVOKER)
        for args in ((public, PRIVATE, INVOKER), (pinned, ORIGIN), (pinned, PRIVATE, "other@" + INVOKER.split("@")[1]),
                     (public, ORIGIN + ".invalid")):
            with self.assertRaises(check.SetupError):
                check.check_package(*args)
        path = public / "appsscript.json"
        manifest = json.loads(path.read_text())
        manifest["urlFetchWhitelist"].append("https://other.invalid/api/v1/")
        path.write_text(json.dumps(manifest))
        with self.assertRaises(check.SetupError):
            check.check_package(public, ORIGIN)
        check.package(public, ORIGIN)
        (public / "Installation.gs").write_text("throw 'do not execute';")
        with self.assertRaises(check.SetupError):
            check.check_package(public, ORIGIN)

    def test_missing_dataset_field_and_type_are_distinct(self):
        wanted = {"sales": "NUMBER"}
        check.check_schema({"fields": [{"name": "sales", "type": "NUMBER"}]}, wanted)
        for schema, message in ((None, "dataset"), ({"fields": []}, "field grant"),
                                ({"fields": [{"name": "sales", "type": "TEXT"}]}, "type")):
            with self.assertRaisesRegex(check.SetupError, message):
                check.check_schema(schema, wanted)

    def test_rejects_bad_handoff_before_reading_any_key(self):
        check.package(self.directory, ORIGIN)
        link = self.directory / "link"
        link.write_text(handoff(dict(CONFIG, gatewayOrigin="https%3A%2F%2Fevil.example.org", key=KEY)))
        result = subprocess.run(
            [sys.executable, "-B", check.__file__, "--origin", ORIGIN, "--package", str(self.directory),
             "--link-file", str(link), "--key-file", str(self.directory / "not-present"),
             "--dataset", "sales", "--field", "sales:NUMBER"],
            env={**os.environ, "EXPECTED_CONNECTOR_ID": GENERIC}, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("handoff", result.stderr)
        self.assertNotIn(KEY, result.stdout + result.stderr)
        self.assertNotIn("Traceback", result.stderr)

    def test_unknown_flags_do_not_echo_pasted_credentials(self):
        for extra in (["--token", KEY], ["--sandbox=" + KEY]):
            result = subprocess.run([sys.executable, "-B", check.__file__, *extra],
                                    capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(KEY, result.stdout + result.stderr)

    def test_generic_check_probes_only_the_independently_configured_origin(self):
        check.package(self.directory, ORIGIN)
        link, key = self.directory / "link", self.directory / "credential"
        link.write_text(handoff())
        key.write_text(KEY)
        key.chmod(0o600)
        args = SimpleNamespace(sandbox=False, fixture_orders=False, origin=ORIGIN, package=self.directory, link_file=link, key_file=key,
                               pinned_link_file=None, pinned_package=None, dataset="sales", field=["amount:NUMBER"])
        responses = [{"connections": ["@datasets"]}, {"fields": [{"name": "amount", "type": "NUMBER"}]}]
        with (patch.dict(os.environ, EXPECTED_CONNECTOR_ID=GENERIC),
              patch.object(check, "request", side_effect=responses) as req, patch("builtins.print")):
            check.check(args)
        self.assertEqual([call.args[:3] for call in req.call_args_list], [
            ("reports.example.org", "GET", "/api/v1/connections"),
            ("reports.example.org", "POST", "/api/v1/schema")])
        self.assertEqual(req.call_args.args[4], {"connectionId": "@datasets", "database": "published", "collection": "sales"})

    def test_orders_fixture_checks_exact_rows_and_chart_filters_only_when_requested(self):
        check.package(self.directory, ORIGIN)
        link, key = self.directory / "link", self.directory / "credential"
        link.write_text(handoff(dict(CONFIG, collection="setup-orders")))
        key.write_text(KEY)
        key.chmod(0o600)
        args = SimpleNamespace(sandbox=False, fixture_orders=True, origin=ORIGIN, package=self.directory,
                               link_file=link, key_file=key, pinned_link_file=None, pinned_package=None,
                               dataset=None, field=None)
        fields = {"_id": "TEXT", "amount": "NUMBER", "orderedAt": "YEAR_MONTH_DAY_SECOND"}
        rows = [["order-001", 42, "20261101120000"], ["order-002", 17, "20261102153000"]]
        replies = [{"connections": ["@datasets"]},
                   {"fields": [{"name": k, "type": t} for k, t in fields.items()]},
                   {"fields": list(fields), "rows": rows}, {"fields": list(fields), "rows": rows[:1]}]
        with (patch.dict(os.environ, EXPECTED_CONNECTOR_ID=GENERIC),
              patch.object(check, "request", side_effect=replies) as req, patch("builtins.print")):
            check.check(args)
        self.assertEqual(req.call_count, 4)
        for day, call in zip(("02", "01"), req.call_args_list[2:]):
            self.assertEqual(call.args[:4], ("reports.example.org", "POST", "/api/v1/query", {"X-MLC-Token": KEY}))
            self.assertEqual(call.args[4], {"connectionId": "@datasets", "database": "published",
                                            "collection": "setup-orders", "fields": list(fields), "chartOrder": True,
                                            "dateRange": {"field": "orderedAt", "startDate": "2026-11-01",
                                                          "endDate": "2026-11-" + day}})
        for bad in (dict(replies[2], fields=list(reversed(fields))),
                    dict(replies[2], rows=[["sensitive", 42, "20261101120000"]]), replies[2]):
            with (patch.dict(os.environ, EXPECTED_CONNECTOR_ID=GENERIC),
                  patch.object(check, "request", side_effect=[*replies[:3], bad]),
                  self.assertRaisesRegex(check.SetupError, "fixture") as error):
                check.check(args)
            self.assertNotIn("sensitive", str(error.exception))

    def test_orders_mode_rejects_mixed_inputs_before_network_access(self):
        for extra in (["--sandbox"], ["--dataset", "sales"], ["--field", "sales:NUMBER"]):
            result = subprocess.run([sys.executable, "-B", check.__file__, "--fixture-orders", *extra],
                                    capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("fixture", result.stderr)

    def test_sandbox_follows_generated_link_and_checks_revocation(self):
        public = "https://mlc-console-abc.run.app"
        host = PRIVATE.removeprefix("https://")
        dataset = check.sales_report.DATASET
        url = handoff(dict(CONFIG, gatewayOrigin="https%3A%2F%2Fmlc-console-abc.run.app", collection=dataset))
        discovery = {"connections": ["@datasets"]}
        schema = {"fields": [{"name": name, "type": kind} for name, kind in check.SALES.items()]}
        replies = [{"datasetId": dataset, "url": url}, {"datasets": [{"id": dataset, "grantRevision": "v1"}]},
                   {"secret": KEY, "token": {"id": "a" * 32}},
                   discovery, schema, discovery, schema, None, None]
        args = SimpleNamespace(package=None, pinned_package=None)
        with (patch.dict(os.environ, PROJECT_ID="example-project", OPERATOR_ACCOUNT="test"),
              patch.object(check, "_gcloud", return_value=public),
              patch.object(check, "sandbox_clients", return_value=(host, {"iam": "reporting"}, {"iam": "admin"})),
              patch.object(check, "request", side_effect=replies) as req,
              patch.object(check.sales_report, "verify") as verify, patch("builtins.print") as output):
            check.sandbox(args, GENERIC)
        calls = req.call_args_list
        self.assertEqual(calls[2].args[4]["grants"], [
            {"datasetId": dataset, "fields": check.sales_report.FIELDS, "grantRevision": "v1"}])
        self.assertEqual(calls[4].args[3], {"X-MLC-Token": KEY})
        self.assertEqual(calls[6].args[3], {"X-MLC-Token": KEY, "iam": "reporting"})
        verify.assert_called_once_with("mlc-console-abc.run.app", KEY)
        self.assertEqual(calls[-2].args[:2], (host, "DELETE"))
        self.assertEqual(calls[-1].kwargs["expected"], 401)
        self.assertNotIn(KEY, str(output.call_args_list))

    def test_key_file_must_be_private_and_contains_one_reporting_credential(self):
        path = self.directory / "credential"
        path.write_text(KEY + "\n")
        path.chmod(0o644)
        with self.assertRaises(check.SetupError):
            check.read_key(path)
        path.chmod(0o600)
        self.assertEqual(check.read_key(path), KEY)
        path.write_text(KEY + "\n" + KEY)
        with self.assertRaises(check.SetupError):
            check.read_key(path)

    def test_temporary_grant_revoked_even_on_failed_probe(self):
        issued = {"secret": KEY, "token": {"id": "a" * 32}}
        listed = {"datasets": [{"id": check.sales_report.DATASET, "grantRevision": "v1"}]}
        with patch.object(check, "request", side_effect=[listed, issued, None]) as request:
            with self.assertRaisesRegex(check.SetupError, "probe"):
                with check.temporary_key("gateway.run.app", {"X-MLC-Request": "console"}):
                    raise check.SetupError("probe failed")
        self.assertEqual(request.call_args.args[1:3], ("DELETE", "/api/v1/admin/tokens/" + "a" * 32))
