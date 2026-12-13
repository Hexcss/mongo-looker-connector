import hashlib
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import release_image


class ReleaseImageTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "mongo-looker-connector-linux-amd64.tar.gz"
        self.checksums = self.path.with_name("SHA256SUMS")
        self.tag = "mongo-looker-connector:0.13.0"
        self.layer = b"layer"
        self.diff = "sha256:" + hashlib.sha256(self.layer).hexdigest()
        self.config = {
            "os": "linux", "architecture": "amd64",
            "config": {"Entrypoint": ["/gateway"], "User": "65532:65532"},
            "rootfs": {"type": "layers", "diff_ids": [self.diff]},
        }
        self.manifest = [{"RepoTags": [self.tag], "Config": "config.json", "Layers": ["layer.tar"]}]
        self.local = {
            "Id": "sha256:" + "a" * 64, "Os": "linux", "Architecture": "amd64",
            "Config": self.config["config"], "RootFS": {"Layers": [self.diff]},
        }

    def archive(self):
        with tarfile.open(self.path, "w:gz") as out:
            for name, value in {
                "config.json": json.dumps(self.config).encode(),
                "layer.tar": self.layer,
                "manifest.json": json.dumps(self.manifest).encode(),
                "index.json": b"unrelated OCI tag",
                "repositories": b"unrelated legacy tag",
            }.items():
                member = tarfile.TarInfo(name)
                member.size = len(value)
                out.addfile(member, io.BytesIO(value))
        digest = hashlib.sha256(self.path.read_bytes()).hexdigest()
        self.checksums.write_text(f"{digest}  {self.path.name}\n")
        return digest

    @patch("release_image.subprocess.run")
    def test_import_only_the_selected_image_under_a_content_specific_tag(self, run):
        digest = self.archive()
        calls = []

        def docker(args, **kwargs):
            calls.append(args)
            if "load" in args:
                with tarfile.open(fileobj=kwargs["stdin"], mode="r:") as loaded:
                    image, = json.load(loaded.extractfile("manifest.json"))
                    self.assertEqual(image["RepoTags"], ["mlc-selfhost:release-" + digest])
                    self.assertEqual(json.load(loaded.extractfile(image["Config"])), self.config)
                    self.assertEqual(loaded.extractfile(image["Layers"][0]).read(), self.layer)
                    self.assertEqual(set(loaded.getnames()), {"manifest.json", image["Config"], *image["Layers"]})
            return subprocess.CompletedProcess(args, 0, stdout=json.dumps([self.local]))

        run.side_effect = docker
        self.assertEqual(release_image.load_release(self.path, self.checksums), (self.local["Id"], "0.13.0"))
        self.assertEqual([args[2] for args in calls], ["load", "inspect"])
        self.assertEqual(calls[-1][-1], "mlc-selfhost:release-" + digest)

    @patch("release_image.subprocess.run")
    def test_candidate_tag_preserves_the_full_prerelease(self, run):
        run.return_value.stdout = json.dumps([self.local])
        self.manifest[0]["RepoTags"] = ["mongo-looker-connector:1.0.0-rc.1"]
        self.archive()
        self.assertEqual(release_image.load_release(self.path, self.checksums), (self.local["Id"], "1.0.0-rc.1"))

    @patch("release_image.subprocess.run")
    def test_invalid_candidate_tags_never_reach_docker(self, run):
        for version in ("01.0.0-rc.1", "1.0.0-rc", "1.0.0-rc.01", "1.0.0-rc.A", "1.0.0-rc.1-dev"):
            self.manifest[0]["RepoTags"] = ["mongo-looker-connector:" + version]
            self.archive()
            with self.subTest(version=version), self.assertRaises(release_image.ReleaseError):
                release_image.load_release(self.path, self.checksums)
        run.assert_not_called()

    @patch("release_image.subprocess.run")
    def test_require_exactly_one_trusted_checksum_before_docker(self, run):
        digest = self.archive()
        line = self.checksums.read_text()
        for value in ("", line + line, f"{digest}  other.tar.gz\n", f"{'0'*64}  {self.path.name}\n"):
            with self.subTest(value=value), self.assertRaises(release_image.ReleaseError):
                self.checksums.write_text(value)
                release_image.load_release(self.path, self.checksums)
        run.assert_not_called()

    @patch("release_image.subprocess.run")
    def test_bad_tar_and_unavailable_docker(self, run):
        self.path.write_bytes(b"not an image")
        digest = hashlib.sha256(self.path.read_bytes()).hexdigest()
        self.checksums.write_text(f"{digest} *{self.path.name}\n")
        with self.assertRaises(release_image.ReleaseError):
            release_image.load_release(self.path, self.checksums)
        run.assert_not_called()
        self.archive()
        run.side_effect = subprocess.CalledProcessError(1, ["docker"], stderr=b"private diagnostics")
        with self.assertRaises(release_image.ReleaseError) as failure:
            release_image.load_release(self.path, self.checksums)
        self.assertNotIn("private diagnostics", str(failure.exception))

    @patch("release_image.subprocess.run")
    def test_wrong_release_shape_never_reaches_docker(self, run):
        base = self.manifest[0]
        for manifest in ([], [base, base], [dict(base, RepoTags=["other:0.13.0"])],
                         [dict(base, RepoTags=[self.tag, "other:latest"])],
                         [dict(base, RepoTags=["mongo-looker-connector:latest"])],
                         [dict(base, Layers=["missing.tar"])], [dict(base, Config="missing.json")]):
            with self.subTest(manifest=manifest), self.assertRaises(release_image.ReleaseError):
                self.manifest = manifest
                self.archive()
                release_image.load_release(self.path, self.checksums)
        self.manifest = [base]
        for field, value in (("architecture", "arm64"), ("os", "windows"), ("config", {}),
                             ("config", {"Entrypoint": ["/other"], "User": "65532:65532"})):
            with self.subTest(field=field), patch.dict(self.config, {field: value}), self.assertRaises(release_image.ReleaseError):
                self.archive()
                release_image.load_release(self.path, self.checksums)
        run.assert_not_called()

    @patch("release_image.subprocess.run")
    def test_resolve_legacy_image_and_reject_mismatch(self, run):
        run.return_value.stdout = json.dumps([self.local])
        self.assertEqual(release_image.inspect_image("mlc-selfhost:local"), self.local["Id"])
        self.archive()
        self.local["RootFS"]["Layers"] = ["sha256:" + "0" * 64]
        run.return_value.stdout = json.dumps([self.local])
        with self.assertRaises(release_image.ReleaseError):
            release_image.load_release(self.path, self.checksums)
        for field, value in (("Architecture", "arm64"), ("Id", "not-an-id"), ("Config", {})):
            with self.subTest(field=field), self.assertRaises(release_image.ReleaseError):
                run.return_value.stdout = json.dumps([dict(self.local, **{field: value})])
                release_image.inspect_image("mlc-selfhost:local")


if __name__ == "__main__":
    unittest.main()
