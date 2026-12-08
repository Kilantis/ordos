"""Exercise build entrypoints without downloading compilers or launching servers."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent


def executable(path, contents):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text('#!/usr/bin/env bash\nset -eu\n' + contents)
    path.chmod(0o755)


class BuildEntrypointsTests(unittest.TestCase):
    def test_serve_builds_dev_and_starts_in_requested_directory(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'tools').mkdir()
            shutil.copy2(ROOT / 'run.sh', root / 'run.sh')
            shutil.copy2(ROOT / 'tools/ordos.sh', root / 'tools/ordos.sh')
            work = root / 'project with spaces'
            work.mkdir()
            executable(root / 'stubs/go', '''
if [ "$1" = env ]; then
  case "$2" in GOOS|GOHOSTOS) echo linux ;; GOARCH|GOHOSTARCH) echo amd64 ;; esac
elif [ "$1" = build ]; then
  while [ "$1" != -o ]; do shift; done
  shift
  mkdir -p "$(dirname "$1")"
  printf '#!/usr/bin/env bash\\npwd\\n' > "$1"
  chmod +x "$1"
else
  exit 2
fi
''')
            env = {**os.environ, 'PATH': str(root / 'stubs') + os.pathsep + os.environ['PATH'],
                   'ORDOS_VERSION': 'test', 'ORDOS_BUILD_CONTAINER': '1'}
            result = subprocess.run([str(root / 'run.sh'), 'ordos', 'serve', str(work)],
                                    env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.strip(), str(work))
            self.assertTrue((root / 'build/linux-amd64/ordos/workers/linux-arm64/ordosw').is_file())

    def test_builder_default_command_reaches_production_packaging(self):
        command = next(line[4:] for line in (ROOT / 'tools/build.Dockerfile').read_text().splitlines()
                       if line.startswith('CMD '))
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copy2(ROOT / 'run.sh', root / 'run.sh')
            (root / 'internal/pages').mkdir(parents=True)
            executable(root / 'stubs/go', 'case "$2" in GOOS|GOHOSTOS) echo linux ;; GOARCH|GOHOSTARCH) echo amd64 ;; esac\n')
            executable(root / 'tools/ordos.sh', 'echo "$*" >> calls\n')
            executable(root / 'ui/run.sh', 'mkdir -p build/ordos/dist\necho UI > build/ordos/dist/index.html\n')
            (root / 'tools/package.py').write_text('from pathlib import Path\nPath("packaged").touch()\n')
            env = {**os.environ, 'PATH': str(root / 'stubs') + os.pathsep + os.environ['PATH'],
                   'ORDOS_BUILD_CONTAINER': '1'}
            result = subprocess.run(json.loads(command), cwd=root, env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / 'calls').read_text().splitlines(), ['native', 'workers', 'build prod'])
            self.assertTrue((root / 'packaged').exists())
            self.assertEqual((root / 'internal/pages/dist/index.html').read_text(), 'UI\n')
