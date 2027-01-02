#!/usr/bin/env python3
"""Package precompiled binaries and their runtime resources."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

from licenses import generate_notices

ROOT = Path(__file__).resolve().parent.parent
PLATFORMS = ('linux-amd64', 'linux-arm64', 'darwin-arm64')


def set_value(text, key, value, *, indent=0, commented=False):
    prefix = ' ' * indent + ('# ' if commented else '')
    pattern = re.compile(r'^' + re.escape(prefix + key) + r':[^\n#]*(?P<comment>#[^\n]*)?$', re.M)
    matches = list(pattern.finditer(text))
    if len(matches) != 1:
        raise ValueError(f'reference field {key}: expected one match, found {len(matches)}')
    match = matches[0]
    comment = '  ' + match['comment'] if match['comment'] else ''
    return text[:match.start()] + ' ' * indent + key + ': ' + value + comment + text[match.end():]


# Job pods of the Compose example use the cluster container's network.
DOCKER_POD = '''    pod:                               # Jobs reach Compose services by name
      spec: {hostNetwork: true, dnsPolicy: Default}
'''


def docker_config():
    text = (ROOT / 'examples/config.yaml').read_text()
    text = set_value(text, 'listen', '0.0.0.0:8444')
    text = set_value(text, 'api-url', 'https://localhost:8444')
    text = set_value(text, 'secrets-file', '/run/secrets/ordos.yaml', commented=True)
    text = set_value(text, 'worker-api-url', 'https://ordos:8444', commented=True)
    text = set_value(text, 'namespace', 'default', indent=4)
    text, found = re.subn(r'^    # pod:.*\n(?:    #   .*\n)+', DOCKER_POD, text, flags=re.M)
    if found != 1:
        raise ValueError(f'reference field pod: expected one match, found {found}')
    text = set_value(text, 'endpoint', 'http://objects:7070', indent=4)
    return text


def check_binary(path, platform, version=None):
    if not path.is_file() or not os.access(path, os.X_OK):
        raise ValueError(f'missing executable: {path}')
    info = subprocess.check_output(['go', 'version', '-m', str(path)], text=True)
    system, arch = platform.split('-')
    if f'GOOS={system}\n' not in info or f'GOARCH={arch}\n' not in info:
        raise ValueError(f'{path} was not built for {platform}')
    if version is not None and not re.search(r'(?<!\S)main\.version=' + re.escape(version) + r'(?=[\s\"\']|$)', info):
        raise ValueError(f'{path} does not have build version {version}')
    if path.name == 'ordosd':
        tags = re.search(r'^\s*build\s+-tags=(.*)$', info, re.M)
        if not tags or not {'ui', 'native'} <= set(re.split(r'[,\s]+', tags[1].strip('"'))):
            raise ValueError(f'{path} must be built with ui and native tags for distribution')


def check_models(directory, platform):
    manifest = json.loads((directory / 'manifest.json').read_text())
    if manifest['platform'] != platform.replace('-', '_'):
        raise ValueError('model runtime does not match the target platform')
    runtime = 'onnxruntime.dylib' if platform.startswith('darwin-') else 'onnxruntime.so'
    if manifest.get('runtimeFile') != runtime:
        raise ValueError('model runtime file does not match the target platform')
    required = {'model.onnx', 'tokenizer.json', runtime, 'model-license.txt',
                'runtime-license.txt', 'runtime-notices.txt', 'native-notices.txt'}
    missing = required - manifest['files'].keys()
    if missing:
        raise ValueError('missing required model files: ' + ', '.join(sorted(missing)))
    for name, expected in manifest['files'].items():
        if Path(name).name != name or name in ('.', '..', 'manifest.json'):
            raise ValueError('invalid model file name')
        with (directory / name).open('rb') as model_file:
            if name in required and os.fstat(model_file.fileno()).st_size == 0:
                raise ValueError(f'empty required model file: {name}')
            if hashlib.file_digest(model_file, 'sha256').hexdigest() != expected:
                raise ValueError(f'model checksum mismatch: {name}')
    return manifest


def package(platform, version=None):
    source = ROOT / 'build' / platform / 'ordos'
    actual_version = (source / 'VERSION').read_text().strip()
    if version is not None and version != actual_version:
        raise ValueError(f'expected {version}, found {actual_version} in {source}')
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9.+_-]*', actual_version):
        raise ValueError('invalid build version')
    commands = ['ordosd', 'ordos']
    for command in commands:
        check_binary(source / 'bin' / command, platform, actual_version)
    for target in PLATFORMS:
        check_binary(source / 'workers' / target / 'ordosw', target, actual_version)
    manifest = check_models(source / 'models', platform)
    examples = ROOT / 'examples'
    distribution = 'ordosd'
    output = ROOT / 'build/packages'
    output.mkdir(parents=True, exist_ok=True)
    # Collect before publishing either archive: missing licenses fail packaging.
    server_notices = generate_notices(
        [source / 'bin' / command for command in commands]
        + [source / 'workers' / target / 'ordosw' for target in PLATFORMS],
        ui=ROOT / 'ui', design_system=ROOT / 'design-system')
    cli_notices = generate_notices([source / 'bin/ordos'])
    with tempfile.TemporaryDirectory(dir=output) as temporary:
        stage = Path(temporary) / f'{distribution}-{platform}'
        (stage / 'bin').mkdir(parents=True)
        (stage / 'THIRD_PARTY_NOTICES.txt').write_bytes(server_notices)
        for command in commands:
            shutil.copy2(source / 'bin' / command, stage / 'bin' / command)
        shutil.copy2(ROOT / 'LICENSE', stage / 'LICENSE')
        shutil.copy2(ROOT / 'docs/distribution.md', stage / 'README.md')
        (stage / 'examples/docker').mkdir(parents=True)
        for name in ['config.yaml', 'secrets.yaml', 'README.md', 'docker/compose.yaml',
                     'docker/objects.env',
                     'docker/Dockerfile', 'docker/Dockerfile.dockerignore']:
            shutil.copy2(examples / name, stage / 'examples' / name)
        shutil.copytree(examples / 'helm', stage / 'examples/helm')
        (stage / 'examples/docker/config.yaml').write_text(docker_config())
        shutil.copy2(examples / 'secrets.yaml', stage / 'examples/docker/secrets.yaml')
        for target in PLATFORMS:
            (stage / 'workers' / target).mkdir(parents=True)
            shutil.copy2(source / 'workers' / target / 'ordosw', stage / 'workers' / target / 'ordosw')
        (stage / 'models').mkdir()
        for name in ['manifest.json', *manifest['files']]:
            shutil.copy2(source / 'models' / name, stage / 'models' / name)
        publish_archive(stage, output / f'{distribution}-{actual_version}-{platform}.tar.gz')
        cli = Path(temporary) / f'ordos-{platform}'
        (cli / 'bin').mkdir(parents=True)
        (cli / 'THIRD_PARTY_NOTICES.txt').write_bytes(cli_notices)
        shutil.copy2(source / 'bin/ordos', cli / 'bin/ordos')
        shutil.copy2(ROOT / 'LICENSE', cli / 'LICENSE')
        (cli / 'README.md').write_text('Copy bin/ordos into your PATH. Run ordos --help, then ordos login --help to connect to an ordos project.\n')
        publish_archive(cli, output / f'ordos-{actual_version}-{platform}.tar.gz')


def publish_archive(directory, destination):
    temporary = directory.parent / (destination.name + '.tmp')
    with tarfile.open(temporary, 'w:gz') as archive:
        archive.add(directory, arcname=directory.name)
    os.replace(temporary, destination)
    print(f'Archive: {destination}')


def main():
    parser = argparse.ArgumentParser(prog="./run.sh package", description=__doc__)
    parser.add_argument('--platform', choices=PLATFORMS)
    parser.add_argument('--version')
    parser.add_argument('--examples-only', action='store_true', help='regenerate Docker configuration examples')
    args = parser.parse_args()
    if not args.examples_only:
        platform = args.platform or subprocess.check_output(['go', 'env', 'GOOS', 'GOARCH'], text=True).strip().replace('\n', '-')
        if platform not in PLATFORMS:
            parser.error(f'unsupported platform: {platform}')
    if args.examples_only:
        examples = ROOT / 'examples'
        (examples / 'docker/config.yaml').write_text(docker_config())
        shutil.copyfile(examples / 'secrets.yaml', examples / 'docker/secrets.yaml')
    else:
        package(platform, args.version)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        raise SystemExit(str(error)) from error
