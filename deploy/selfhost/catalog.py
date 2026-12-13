"""Build the Linux/amd64 catalog without sending the checkout to Docker."""
from functools import cache
from pathlib import Path
import re
import subprocess
import tempfile

RECIPE = Path(__file__).resolve().parents[1] / 'security' / 'catalog.Dockerfile'
SERVER = 'db version v7.0.50'
LEGACY_SERVER = 'db version v7.0.25'
LEGACY_IMAGE = 'mongo:7@sha256:a814f930db8c4514f5fe5dc3e489f58637fb7ee32a7b9bb0b7064d3274e90b8e'
BASE = 'mongo:7@sha256:1a9a2788f42f574f0f937c9c0c981fe84140a2b6bcb2777d9edcb7896ef19b97'


@cache
def image_id():
    """Use one immutable image for provisioning, the running database and cold transfers."""
    recipe = RECIPE.read_bytes()
    if f'FROM {BASE} AS catalog\n'.encode() not in recipe:
        raise SystemExit('Unexpected MongoDB catalog base image.')
    with tempfile.TemporaryDirectory() as directory:
        output = Path(directory) / 'id'
        subprocess.run(['docker', 'build', '--platform', 'linux/amd64', '--quiet', '--iidfile', output, '-'],
                       input=recipe, check=True, stdout=subprocess.DEVNULL)
        image = output.read_text().strip()
    if not re.fullmatch('sha256:[a-f0-9]{64}', image):
        raise SystemExit('Invalid Docker catalog image ID.')
    version = subprocess.check_output(['docker', 'run', '--rm', '--network=none', '--entrypoint',
                                       'mongod', image, '--version'], text=True).splitlines()
    if not version or version[0] != SERVER:
        raise SystemExit('Unexpected catalog database version.')
    return image


if __name__ == '__main__':
    print(image_id())
