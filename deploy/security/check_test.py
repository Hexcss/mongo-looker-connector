"""Release policy tests using the fields present in Trivy's JSON report."""
import unittest

from check import assess


class ScanPolicyTest(unittest.TestCase):
    def setUp(self):
        self.image = "sha256:" + "1" * 64
        self.report = {
            "SchemaVersion": 2, "ArtifactType": "container_image", "Metadata": {"ImageID": self.image},
            "Results": [{"Type": "gobinary", "Packages": [{"Name": "stdlib", "Version": "v1.26.12"}]}],
        }

    def test_exact_image_and_inventory_required(self):
        for wrong in ("sha256:" + "2" * 64, None):
            with self.assertRaises(ValueError):
                assess("gateway", self.report, wrong)
        with self.assertRaises(ValueError):
            assess("catalog", self.report, self.image)
        self.report["Results"][0]["Packages"] = []
        with self.assertRaises(ValueError):
            assess("gateway", self.report, self.image)

    def test_block_high_even_without_a_fix_and_even_in_another_target(self):
        for severity in ("CRITICAL", "HIGH"):
            for fixed in ("2.0.0", ""):
                self.report["Results"][1:] = [{"Type": "npm", "Vulnerabilities": [
                    {"Severity": severity, "FixedVersion": fixed, "VulnerabilityID": "test", "PkgName": "a"}
                ]}]
                with self.assertRaises(ValueError):
                    assess("gateway", self.report, self.image)

    def test_malformed_findings_fail(self):
        self.report["Results"][0]["Vulnerabilities"] = [{"Severity": "typo"}]
        with self.assertRaises(ValueError):
            assess("gateway", self.report, self.image)

    def test_frontend_inventory_and_nonblocking_findings_retained(self):
        report = {"SchemaVersion": 2, "ArtifactType": "filesystem", "Results": [
            {"Type": "npm", "Packages": [{"Name": "react", "Version": "19.2.4"}],
             "Vulnerabilities": [{"Severity": "MEDIUM", "FixedVersion": "2.0.0"}, {"Severity": "LOW"}]}
        ]}
        self.assertEqual(assess("frontend", report, None), {"MEDIUM": 1, "LOW": 1})
        report["Results"] = []
        with self.assertRaises(ValueError):
            assess("frontend", report, None)


if __name__ == "__main__":
    unittest.main()
