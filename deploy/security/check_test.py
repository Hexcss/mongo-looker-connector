"""Release policy tests using the fields present in Trivy's JSON report."""
import unittest

from check import assess, catalog_advisories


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

    def test_catalog_requires_runtime_library_and_backup_coverage(self):
        names = ("mongodb-org-server", "mongodb-mongosh", "libc6", "libssl3", "libcurl4",
                 "libgssapi-krb5-2", "libkrb5-3", "libk5crypto3", "libkrb5support0",
                 "libgcc-s1", "libtinfo6", "libgnutls30", "jq", "libjq1", "tar", "gzip",
                 "librtmp1", "libpcre2-8-0", "libzstd1")
        result = {"Type": "ubuntu", "Packages": [{"Name": n, "Version": "1"} for n in names]}
        self.report["Results"] = [result]
        self.assertEqual(assess("catalog", self.report, self.image), {})
        for package in result["Packages"]:
            with self.subTest(package=package["Name"]), self.assertRaises(ValueError):
                assess("catalog", dict(self.report, Results=[dict(result, Packages=[
                    p for p in result["Packages"] if p != package])]), self.image)

    def test_block_high_even_without_a_fix_and_even_in_another_target(self):
        for severity in ("CRITICAL", "HIGH"):
            for fixed in ("2.0.0", ""):
                self.report["Results"][1:] = [{"Type": "npm", "Vulnerabilities": [
                    {"Severity": severity, "FixedVersion": fixed, "VulnerabilityID": "test", "PkgName": "a"}
                ]}]
                with self.assertRaises(ValueError):
                    assess("gateway", self.report, self.image)

    def test_catalog_advisories_distinguish_affected_packages_and_available_fixes(self):
        report = {"Results": [{"Vulnerabilities": [
            {"VulnerabilityID": "one", "PkgName": "a", "FixedVersion": "1"},
            {"VulnerabilityID": "one", "PkgName": "b", "FixedVersion": "2"},
            {"VulnerabilityID": "two", "PkgName": "b"},
        ]}, {}]}
        self.assertEqual(catalog_advisories(report), {
            "unique_advisories": 2, "with_fixed_version": 2, "by_package": {"a": 1, "b": 2}})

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
