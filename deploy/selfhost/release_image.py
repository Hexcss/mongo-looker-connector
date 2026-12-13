"""Import a single gateway image from a Docker save archive and trusted SHA256SUMS."""

import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import zlib


class ReleaseError(RuntimeError):
    """Installer-safe error without image contents or Docker diagnostics."""


_LIMIT = 128 * 1024 * 1024
_IMAGE_ID = re.compile(r"sha256:[0-9a-f]{64}")
_NUMBER = r"(?:0|[1-9][0-9]*)"
RELEASE_VERSION = re.compile(rf"{_NUMBER}\.{_NUMBER}\.{_NUMBER}(?:-rc\.{_NUMBER})?")
_TAG = re.compile(rf"mongo-looker-connector:({RELEASE_VERSION.pattern})")


def _validate(system, architecture, config):
    if system != "linux" or architecture != "amd64":
        raise ReleaseError("Expected a Linux/amd64 gateway image.")
    if (config.get("Entrypoint") != ["/gateway"] or config.get("Cmd")
            or config.get("User") != "65532:65532"):
        raise ReleaseError("Unexpected gateway image configuration.")


def _docker(*args, stdin=None):
    try:
        return subprocess.run(["docker", "image", *args], stdin=stdin, check=True, capture_output=True).stdout
    except (OSError, subprocess.CalledProcessError):
        raise ReleaseError(f"Docker image {args[0]} failed. Check Docker access and the local image.") from None


def _inspect(ref, expected_layers=None):
    try:
        image, = json.loads(_docker("inspect", "--", ref))
        _validate(image["Os"], image["Architecture"], image["Config"])
        if not _IMAGE_ID.fullmatch(image["Id"]):
            raise ReleaseError("Docker returned an invalid image ID.")
        if expected_layers is not None and image["RootFS"]["Layers"] != expected_layers:
            raise ReleaseError("Loaded image differs from the verified release.")
        return image["Id"]
    except (ValueError, KeyError, TypeError, AttributeError):
        raise ReleaseError("Invalid Docker image metadata.") from None


def inspect_image(ref: str) -> str:
    """Resolve an installed gateway, including a v0.12.0 Compose build, without pulling."""
    return _inspect(ref)


def _verified_archive(archive, checksums):
    expected = []
    with checksums.open(encoding="utf-8") as lines:
        for line in lines:
            entry = re.fullmatch(r"([0-9a-fA-F]{64}) [ *](.+)", line.rstrip("\n"))
            if entry and entry[2] == archive.name:
                expected.append(entry[1].lower())
    if len(expected) != 1:
        raise ReleaseError("SHA256SUMS must contain exactly one entry for the archive basename.")

    # Validate a bounded snapshot. Never reopen the path after checking the digest.
    with archive.open("rb") as source:
        data = source.read(_LIMIT + 1)
    if len(data) > _LIMIT:
        raise ReleaseError("Release archive exceeds 128 MiB.")
    if hashlib.sha256(data).hexdigest() != expected[0]:
        raise ReleaseError("Release archive checksum mismatch.")
    return io.BytesIO(data), "mlc-selfhost:release-" + expected[0]


def _copy_image(source, target, tag):
    # Docker save can mix repositories, OCI tags and a Docker manifest. Import only
    # the declared config and layers under a content-specific local name.
    members = {}
    size = 0
    for member in source:
        if member.isdir():
            continue
        size += member.size
        if not member.isfile() or member.name in members or size > _LIMIT:
            raise ReleaseError("Unexpected or oversized release archive entry.")
        members[member.name] = member

    def read(name):
        return source.extractfile(members[name])

    manifest, = json.load(read("manifest.json"))
    original, = manifest["RepoTags"]
    match = _TAG.fullmatch(original)
    if not match:
        raise ReleaseError("Expected the mongo-looker-connector:X.Y.Z or X.Y.Z-rc.N release tag.")
    config = json.load(read(manifest["Config"]))
    _validate(config["os"], config["architecture"], config["config"])
    layers = config["rootfs"]["diff_ids"]
    if (not isinstance(layers, list) or not isinstance(manifest["Layers"], list)
            or not layers or len(layers) != len(manifest["Layers"])
            or sum(members[name].size for name in manifest["Layers"]) > _LIMIT
            or not all(_IMAGE_ID.fullmatch(item) for item in layers)):
        raise ReleaseError("Invalid gateway image layers.")

    names = [f"layer-{i}.tar" for i in range(len(layers))]
    entry = {"Config": "config.json", "Layers": names, "RepoTags": [tag]}
    with tarfile.open(fileobj=target, mode="w") as out:
        for src, dst in [(manifest["Config"], "config.json"), *zip(manifest["Layers"], names)]:
            info = tarfile.TarInfo(dst)
            info.size = members[src].size
            out.addfile(info, read(src))
        data = json.dumps([entry]).encode()
        info = tarfile.TarInfo("manifest.json")
        info.size = len(data)
        out.addfile(info, io.BytesIO(data))
    return match[1], layers


def load_release(archive: Path, checksums: Path) -> tuple[str, str]:
    """Return a local immutable image ID and the version from the verified manifest."""
    try:
        snapshot, tag = _verified_archive(archive, checksums)
        with tempfile.TemporaryFile() as temp:
            mode = "r:gz" if snapshot.getbuffer()[:2] == b"\x1f\x8b" else "r:"
            with tarfile.open(fileobj=snapshot, mode=mode) as source:
                version, layers = _copy_image(source, temp, tag)
            temp.seek(0)
            _docker("load", stdin=temp)
        return _inspect(tag, layers), version
    except (OSError, EOFError, ValueError, AttributeError, KeyError, TypeError, tarfile.TarError, zlib.error):
        raise ReleaseError("Cannot read the gateway release archive or SHA256SUMS.") from None
