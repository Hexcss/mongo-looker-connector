import json
from pathlib import Path
import tempfile
import unittest

import gallery
import review

SITE = "https://mongo.company.com"
HERE = Path(__file__).parent


class ReviewTest(unittest.TestCase):
    def test_detect_added_scopes_code_and_origin_mismatch(self):
        manifest = json.loads((HERE / "appsscript.json").read_text())
        js = (HERE / "Code.gs").read_text()
        settings, code = gallery.render(manifest, js, [{"origin": "https://reports.company.com", "id": "a"*32}],
                                        SITE, "Company")
        with tempfile.TemporaryDirectory() as folder:
            out = Path(folder)
            (out / "appsscript.json").write_text(json.dumps(manifest))
            (out / "Installation.gs").write_text(settings)
            (out / "Code.gs").write_text(code)
            self.assertEqual(review.check_package(out, SITE), "Company")
            for filename, value in [
                ("appsscript.json", json.dumps(dict(manifest, oauthScopes=["https://www.googleapis.com/auth/iam"]))),
                ("Installation.gs", settings.replace("reports.company.com", "another.company.com")),
                ("Code.gs", code + "\nScriptApp.getOAuthToken()")]:
                with self.subTest(filename=filename):
                    p = out / filename
                    original = p.read_text()
                    p.write_text(value)
                    with self.assertRaises(ValueError):
                        review.check_package(out, SITE)
                    p.write_text(original)

    def test_preflight_separates_preview_and_approved_pages(self):
        html = b'<body data-stage="preview"><a href="/privacy">Privacy</a><a href="/terms">Terms</a><a href="/setup">Setup</a><a href="/register">Register</a>MongoDB Reporting</body>'
        review.check_page("/", html, True, "")
        with self.assertRaises(ValueError):
            review.check_page("/", html, False, "")
        with self.assertRaises(ValueError):
            review.check_page("/support", html, True, "")


if __name__ == "__main__":
    unittest.main()
