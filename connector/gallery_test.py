import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import gallery

HERE = Path(__file__).parent
ORIGIN = "https://reports.company.com"
SITE = "https://product.company.com"


class GalleryTest(unittest.TestCase):
    def package(self, entries, site=SITE):
        manifest = json.loads((HERE / "appsscript.json").read_text())
        js = (HERE / "Code.gs").read_text()
        settings, code = gallery.render(manifest, js, entries, site, "Company")
        return manifest, settings, code

    def test_only_approved_origins_and_external_request(self):
        manifest, settings, code = self.package([{"id": "a"*32, "origin": ORIGIN}])
        self.assertEqual(manifest["oauthScopes"], ["https://www.googleapis.com/auth/script.external_request"])
        self.assertEqual(manifest["urlFetchWhitelist"], [ORIGIN + "/api/v1/"])
        meta = manifest["dataStudio"]
        self.assertEqual(meta["authType"], ["PATH_KEY"])
        self.assertEqual(meta["sources"], ["MONGODB"])
        for field in ("companyUrl", "supportUrl", "addOnUrl", "privacyPolicyUrl", "termsOfServiceUrl", "logoUrl"):
            self.assertTrue(meta[field].startswith(SITE + "/"))
        self.assertNotIn("a"*32, settings)
        self.assertNotIn("getOAuthToken", code)
        self.assertNotIn("iamcredentials.", code)
        subprocess.run(["node", "--check"], input=code + settings, text=True, check=True)

    def test_reject_empty_or_unsafe_metadata(self):
        entry = {"id": "1"*32, "origin": ORIGIN}
        for values in ([], [entry, entry], [dict(entry, origin=ORIGIN+"/foo")], [dict(entry, id="bad")]):
            with self.assertRaises(ValueError):
                self.package(values)
        for site in ("http://test.org", "https://localhost", "https://127.0.0.1", "https://host.com?x", SITE+"/sub"):
            with self.assertRaises(ValueError):
                self.package([entry], site)

    def test_legacy_modes_still_package(self):
        for opts,auth in ((["--gateway-origin",ORIGIN],"PATH_KEY"),(["--gateway-url","https://demo.a.run.app","--invoker","service@demo.iam.gserviceaccount.com"],"KEY")):
            with tempfile.TemporaryDirectory() as output:
                subprocess.run(["python3", "-B", HERE/"package.py", *opts, "--output", output], check=True)
                self.assertEqual(json.loads((Path(output)/"appsscript.json").read_text())["dataStudio"]["authType"], [auth])


if __name__ == "__main__":
    unittest.main()
