"""Collect redistribution texts for the dependencies shipped in an archive."""

import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import tempfile


LICENSE_NAMES = ('LICENSE', 'LICENCE', 'COPYING', 'OFL', 'UNLICENSE')
NOTICE_NAMES = LICENSE_NAMES + ('NOTICE', 'COPYRIGHT', 'PATENTS', 'THIRDPARTY', 'THIRD_PARTY', 'THIRD-PARTY')
# Source files such as license.go or copyright.go match the notice prefixes but are code.
SOURCE_SUFFIXES = {
    '.go', '.js', '.mjs', '.cjs', '.jsx', '.ts', '.mts', '.cts', '.tsx', '.rs', '.c', '.h',
    '.cc', '.cpp', '.hpp', '.py', '.java', '.rb', '.sh', '.s', '.proto',
}


def notice_files(directory):
    """Keep complete texts, including notices for vendored code within a package."""
    directory = Path(directory)
    files = []
    def unreadable(error):
        raise error

    for current, dirs, names in os.walk(directory, onerror=unreadable):
        dirs[:] = sorted(name for name in dirs if name not in ('.git', 'node_modules', 'testdata'))
        for name in sorted(names):
            path = Path(current) / name
            if name.upper().startswith(NOTICE_NAMES) and path.suffix.lower() not in SOURCE_SUFFIXES:
                files.append(path)
    # A nested dependency's license must not stand in for the package's license.
    if not any(p.parent == directory and p.name.upper().startswith(LICENSE_NAMES)
               and p.is_file() and p.read_bytes().strip() for p in files):
        raise ValueError(f'missing required license in {directory}')
    return [(str(p.relative_to(directory)), p.read_bytes()) for p in sorted(files)]


def local_modules():
    """Unpublished modules a build links from a local directory, as
    ORDOS_LOCAL_GO_MODULES names them: path=directory, separated by commas. Their
    notices are read from that directory, such as squo's for the squo build tag."""
    modules = {}
    for entry in filter(None, os.environ.get('ORDOS_LOCAL_GO_MODULES', '').split(',')):
        path, separator, directory = entry.partition('=')
        if not separator or not path or not directory:
            raise ValueError(f'ORDOS_LOCAL_GO_MODULES entry is not path=directory: {entry}')
        modules[path] = directory
    return modules


def binary_modules(binary):
    info = subprocess.check_output(['go', 'version', '-m', str(binary)], text=True)
    lines = info.splitlines()
    version = lines[0].rsplit(': ', 1)[-1] if lines else ''
    if not re.fullmatch(r'go\d+\.\d+(?:\.\d+)?(?:(?:rc|beta)\d+)?', version):
        raise ValueError(f'unsupported Go toolchain in {binary}: {version}')
    modules = []
    pending = None
    for line in lines[1:]:
        fields = line.split()
        if not fields:
            continue
        if fields[0] == 'dep':
            if len(fields) not in (3, 4):
                raise ValueError(f'invalid module metadata in {binary}: {line}')
            pending = tuple(fields[1:])
            modules.append((pending, pending))
        elif fields[0] == '=>':
            if pending is None or len(fields) not in (3, 4):
                raise ValueError(f'unsupported replacement in {binary}: {line}')
            modules[-1] = (pending, tuple(fields[1:]))
            pending = None
        else:
            pending = None
    local = local_modules()
    for original, effective in modules:
        if original == effective and effective[0] in local and effective[1] == '(devel)':
            continue
        if not re.fullmatch(r'v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?', effective[1]):
            raise ValueError(f'unpinned or local Go replacement/module: {original} => {effective}')
    return version, modules


def go_notices(binaries):
    versions, modules = set(), set()
    for binary in binaries:
        version, dependencies = binary_modules(binary)
        versions.add(version)
        modules.update(dependencies)
    sections = []
    # Isolate downloads from workspace replacements and the current go.mod.
    with tempfile.TemporaryDirectory() as directory:
        env = dict(os.environ, GOWORK='off', GOFLAGS='')
        env.pop('GOROOT', None)
        for version in sorted(versions):
            settings = json.loads(subprocess.check_output(
                ['go', 'env', '-json', 'GOROOT', 'GOVERSION'], cwd=directory,
                env=dict(env, GOTOOLCHAIN=version), text=True))
            if settings['GOVERSION'] != version:
                raise ValueError(f'Go toolchain mismatch: expected {version}, got {settings["GOVERSION"]}')
            license_path = Path(settings['GOROOT']) / 'LICENSE'
            content = license_path.read_bytes()
            if not content.strip():
                raise ValueError(f'empty Go toolchain license: {license_path}')
            sections.append((f'Go toolchain {version}', [('LICENSE', content)]))
        local = local_modules()
        for original, effective in sorted(modules):
            path, version, *checksum = effective
            if path in local and version == '(devel)':
                sections.append((f'Go module {path} (local {local[path]})', notice_files(local[path])))
                continue
            result = json.loads(subprocess.check_output(
                ['go', 'mod', 'download', '-json', f'{path}@{version}'],
                cwd=directory, env=env, text=True))
            if (result.get('Error') or result.get('Path') != path
                    or result.get('Version') != version or not result.get('Dir')):
                raise ValueError(f'cannot obtain pinned Go module {path}@{version}: {result}')
            if checksum and result.get('Sum') != checksum[0]:
                raise ValueError(f'Go module checksum mismatch: {path}@{version}')
            label = f'Go module {original[0]}@{original[1]}'
            if original != effective:
                label += f' => {path}@{version}'
            sections.append((label, notice_files(result['Dir'])))
    return sections


def npm_notices(ui):
    ui = Path(ui)
    lock = json.loads((ui / 'package-lock.json').read_text())
    if lock.get('lockfileVersion') not in (2, 3) or not isinstance(lock.get('packages'), dict):
        raise ValueError('npm notices require a version 2 or 3 package lock')
    sections = []
    for location, metadata in sorted(lock['packages'].items()):
        if not location or metadata.get('dev'):
            continue
        relative = PurePosixPath(location)
        if (relative.is_absolute() or '..' in relative.parts
                or not location.startswith('node_modules/') or metadata.get('link')):
            raise ValueError(f'unsupported npm package location: {location}')
        version = metadata.get('version')
        if not version:
            raise ValueError(f'missing locked npm version: {location}')
        directory = ui / location
        installed = json.loads((directory / 'package.json').read_text())
        name = metadata.get('name', location.rsplit('node_modules/', 1)[-1])
        if installed.get('version') != version or installed.get('name') != name:
            raise ValueError(f'installed npm package differs from lock: {location}@{version}')
        sections.append((f'npm package {name}@{version} ({location})', notice_files(directory)))
    return sections


def design_system_notices(directory):
    """The design system embedded in the interface ships its own license and notice."""
    directory = Path(directory)
    files = []
    for name in ('LICENSE', 'NOTICE'):
        path = directory / name
        if not path.is_file():
            raise ValueError(f'missing design system {name} in {directory}')
        files.append((name, path.read_bytes()))
    try:
        source = (directory / 'SOURCE').read_text()
    except FileNotFoundError:
        raise ValueError(f'{directory} was not copied by ./run.sh design-system sync') from None
    origin = next((line.removeprefix('origin: ') for line in source.splitlines() if line.startswith('origin: ')), None)
    if not origin:
        raise ValueError(f'{directory}/SOURCE does not name its origin')
    return [(f'Sienna design system ({origin})', files)]


def generate_notices(binaries, ui=None, design_system=None):
    """Return bytes so original license text encodings and line endings survive."""
    sections = go_notices(binaries)
    if design_system is not None:
        sections.extend(design_system_notices(design_system))
    if ui is not None:
        sections.extend(npm_notices(ui))
    output = [b'THIRD-PARTY NOTICES\n\n']
    for label, files in sections:
        output.append(f'=== {label} ===\n\n'.encode())
        for name, content in files:
            output.extend([f'--- {name} ---\n'.encode(), content, b'\n\n'])
    return b''.join(output)
