import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
import zipfile
from unittest.mock import patch

import licenses


class NoticeTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)

    def write(self, name, content):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content if isinstance(content, bytes) else content.encode())
        return path

    def npm_fixture(self):
        packages = {
            '': {'name': 'interface'},
            'node_modules/@fontsource-variable/inter': {'version': '5.3.0'},
            'node_modules/library': {'version': '1.2.3'},
            'node_modules/library/node_modules/nested': {'version': '2.0.0'},
            'node_modules/dev-only': {'version': '1.0.0', 'dev': True},
        }
        self.write('package-lock.json', json.dumps({'lockfileVersion': 3, 'packages': packages}))
        for location, metadata in packages.items():
            if not location or metadata.get('dev'):
                continue
            name = location.rsplit('node_modules/', 1)[-1]
            self.write(location + '/package.json', json.dumps({'name': name, 'version': metadata['version']}))
            self.write(location + '/LICENSE', f'Full license for {name}\nCopyright owner\n')
        return packages

    def test_npm_production_nested_and_font_texts(self):
        self.npm_fixture()
        text = b'Copyright font author\r\nFull OFL terms\r\n\xff'
        self.write('node_modules/@fontsource-variable/inter/OFL.txt', text)
        self.write('node_modules/library/NOTICE', 'Complete attribution\n')
        self.write('node_modules/library/vendor/COPYING', 'Vendored license\n')
        sections = licenses.npm_notices(self.root)
        self.assertEqual(len(sections), 3)
        with patch('licenses.go_notices', return_value=[]):
            result = licenses.generate_notices([], self.root)
        self.assertIn(text, result)
        self.assertIn(b'Complete attribution\n', result)
        self.assertIn(b'Vendored license\n', result)
        self.assertNotIn(b'dev-only', result)
        self.assertEqual(result.count(b'Full license for nested\n'), 1)

    def test_design_system_license_and_notice(self):
        self.write('design-system/LICENSE', 'Apache License text\n')
        self.write('design-system/NOTICE', 'Sienna\nCopyright Kilantis\n')
        self.write('design-system/SOURCE', 'origin: 0123abc\ncontent: 0\n')
        with patch('licenses.go_notices', return_value=[]):
            result = licenses.generate_notices([], design_system=self.root / 'design-system')
        self.assertIn(b'=== Sienna design system (0123abc) ===', result)
        self.assertIn(b'Apache License text\n', result)
        self.assertIn(b'Copyright Kilantis\n', result)
        (self.root / 'design-system/NOTICE').unlink()
        with patch('licenses.go_notices', return_value=[]), self.assertRaisesRegex(ValueError, 'NOTICE'):
            licenses.generate_notices([], design_system=self.root / 'design-system')

    def test_npm_missing_license_or_package_fails(self):
        self.npm_fixture()
        target = self.root / 'node_modules/library/LICENSE'
        target.unlink()
        self.write('node_modules/library/NOTICE', 'Notice alone is insufficient')
        self.write('node_modules/library/vendor/LICENSE', 'Not the parent license')
        with self.assertRaisesRegex(ValueError, 'missing required license'):
            licenses.npm_notices(self.root)
        target.write_text('License')
        (target.parent / 'package.json').unlink()
        with self.assertRaises(FileNotFoundError):
            licenses.npm_notices(self.root)

    def test_unreadable_notice_directory_fails(self):
        self.write('LICENSE', 'Root license')
        self.write('vendor/NOTICE', 'Required vendor attribution')
        scandir = os.scandir

        def unreadable(path):
            if Path(path) == self.root / 'vendor':
                raise PermissionError('cannot read vendor notices')
            return scandir(path)

        with patch('licenses.os.scandir', side_effect=unreadable):
            with self.assertRaisesRegex(PermissionError, 'vendor notices'):
                licenses.notice_files(self.root)

    def test_source_files_and_testdata_are_not_notices(self):
        self.write('LICENSE.md', 'Root license')
        self.write('vendor/COPYING.txt', 'Vendored license')
        self.write('license.go', 'package spec')
        self.write('pkg/spec/license_test.go', 'package spec')
        self.write('copyright/copyright.js', 'export {}')
        self.write('testdata/LICENSE', 'Fixture license')
        self.write('internal/testdata/NOTICE', 'Fixture notice')
        names = [name for name, _ in licenses.notice_files(self.root)]
        self.assertEqual(names, ['LICENSE.md', 'vendor/COPYING.txt'])

    def test_source_file_does_not_stand_in_for_license(self):
        self.write('license.go', 'package spec')
        with self.assertRaisesRegex(ValueError, 'missing required license'):
            licenses.notice_files(self.root)

    def test_npm_installed_version_and_name_must_match(self):
        self.npm_fixture()
        for metadata in ({'name': 'library', 'version': '9.0.0'},
                         {'name': 'different', 'version': '1.2.3'}):
            self.write('node_modules/library/package.json', json.dumps(metadata))
            with self.assertRaisesRegex(ValueError, 'differs from lock'):
                licenses.npm_notices(self.root)

    def test_unsupported_npm_locks_and_links_fail(self):
        for lock in ({'lockfileVersion': 1},
                     {'lockfileVersion': 3, 'packages': {'node_modules/link': {'link': True}}},
                     {'lockfileVersion': 3, 'packages': {'node_modules/../../outside': {'version': '1.0.0'}}}):
            self.write('package-lock.json', json.dumps(lock))
            with self.assertRaises(ValueError):
                licenses.npm_notices(self.root)

    def test_go_uses_binary_modules_pinned_replacements_and_toolchains(self):
        self.write('toolchain/LICENSE', 'Go license\nCopyright Go authors\n')
        self.write('module/LICENSE', 'Module full license\r\n')
        self.write('module/NOTICE', 'Module notice\n')
        self.write('module/vendor/COPYRIGHT', 'Vendor copyright\n')
        metadata = ('binary: go1.26.7\n\tpath\texample/main\n'
                    '\tmod\texample/main\t(devel)\n'
                    '\tdep\texample/original\tv1.0.0\n'
                    '\t=>\texample/replacement\tv2.0.0\th1:checksum\n'
                    '\tbuild\tGOOS=linux\n')
        calls = []

        def command(args, **kwargs):
            calls.append((args, kwargs))
            if args[1:3] == ['version', '-m']:
                return metadata
            if args[1] == 'env':
                self.assertEqual(kwargs['env']['GOTOOLCHAIN'], 'go1.26.7')
                return json.dumps({'GOVERSION': 'go1.26.7', 'GOROOT': str(self.root / 'toolchain')})
            self.assertEqual(args, ['go', 'mod', 'download', '-json', 'example/replacement@v2.0.0'])
            self.assertEqual(kwargs['env']['GOWORK'], 'off')
            return json.dumps({'Path': 'example/replacement', 'Version': 'v2.0.0',
                               'Sum': 'h1:checksum', 'Dir': str(self.root / 'module')})

        with patch('licenses.subprocess.check_output', side_effect=command):
            result = licenses.generate_notices(['server', 'worker'])
        self.assertEqual(sum(args[1] == 'mod' for args, _ in calls), 1)
        self.assertIn(b'Go toolchain go1.26.7', result)
        self.assertIn(b'example/original@v1.0.0 => example/replacement@v2.0.0', result)
        self.assertIn(b'Module full license\r\n', result)
        self.assertIn(b'Module notice\n', result)
        self.assertIn(b'Vendor copyright\n', result)
        self.assertNotIn(b'example/main', result)

    def test_go_rejects_local_replacements_and_unversioned_modules(self):
        for dependency in ('\tdep\texample/a\t(devel)\n',
                           '\tdep\texample/a\tv1.0.0\n\t=>\t../local\t(devel)\n',
                           '\t=>\texample/a\tv1.0.0\n'):
            with patch('licenses.subprocess.check_output', return_value='binary: go1.26.7\n' + dependency):
                with self.assertRaises(ValueError):
                    licenses.binary_modules('binary')

    def test_go_reads_listed_local_modules_from_their_directory(self):
        self.write('toolchain/LICENSE', 'Go license')
        self.write('local/LICENSE', 'Local module license')
        self.write('local/NOTICE', 'Local module notice')
        metadata = 'binary: go1.26.7\n\tdep\texample/local\t(devel)\n'
        toolchain = json.dumps({'GOVERSION': 'go1.26.7', 'GOROOT': str(self.root / 'toolchain')})
        listed = {'ORDOS_LOCAL_GO_MODULES': f'example/local={self.root / "local"}'}
        with patch.dict('os.environ', listed), \
                patch('licenses.subprocess.check_output', side_effect=[metadata, toolchain]):
            sections = licenses.go_notices(['binary'])
        self.assertEqual(sections[1][1], [('LICENSE', b'Local module license'), ('NOTICE', b'Local module notice')])
        with patch.dict('os.environ', {'ORDOS_LOCAL_GO_MODULES': 'example/other=/elsewhere'}), \
                patch('licenses.subprocess.check_output', return_value=metadata):
            with self.assertRaises(ValueError):
                licenses.binary_modules('binary')

    def test_go_rejects_toolchain_or_module_mismatch(self):
        self.write('toolchain/LICENSE', 'Go license')
        self.write('module/LICENSE', 'Module license')
        dependency = ('example/a', 'v1.0.0', 'h1:expected')
        toolchain = {'GOVERSION': 'go1.26.7', 'GOROOT': str(self.root / 'toolchain')}
        module = {'Path': 'example/a', 'Version': 'v1.0.0', 'Sum': 'h1:expected',
                  'Dir': str(self.root / 'module')}
        with patch('licenses.binary_modules', return_value=('go1.26.7', [(dependency, dependency)])):
            for field, value in [('Sum', 'h1:wrong'), ('Version', 'v1.0.1'),
                                 ('Path', 'example/b'), ('Error', 'download failed'), ('Dir', '')]:
                with patch('licenses.subprocess.check_output', side_effect=[json.dumps(toolchain), json.dumps(dict(module, **{field: value}))]):
                    with self.assertRaises(ValueError):
                        licenses.go_notices(['binary'])
            with patch('licenses.subprocess.check_output', return_value=json.dumps(dict(toolchain, GOVERSION='go1.27.1'))):
                with self.assertRaisesRegex(ValueError, 'toolchain mismatch'):
                    licenses.go_notices(['binary'])

    @unittest.skipUnless(shutil.which('go'), 'Go is required for the offline binary fixture')
    def test_real_go_binary_and_offline_module_download(self):
        proxy = self.root / 'proxy'
        prefix = 'proxy/example.com/dependency/@v/v1.0.0'
        module = 'module example.com/dependency\n\ngo 1.20\n'
        self.write(prefix + '.mod', module)
        self.write(prefix + '.info', '{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}')
        with zipfile.ZipFile(self.root / (prefix + '.zip'), 'w') as archive:
            for name, text in {'go.mod': module,
                               'dependency.go': 'package dependency\nfunc Value() string { return "fixture" }\n',
                               'LICENSE': 'Offline dependency license\nCopyright fixture author\n',
                               'NOTICE': 'Offline dependency attribution\n'}.items():
                archive.writestr('example.com/dependency@v1.0.0/' + name, text)
        self.write('app/go.mod', 'module example.com/app\n\ngo 1.20\n\nrequire (\nexample.com/dependency v1.0.0\nexample.com/tool-only v1.0.0\n)\n')
        self.write('app/main.go', 'package main\nimport "example.com/dependency"\nfunc main() { println(dependency.Value()) }\n')
        environment = dict(os.environ, GOPROXY=proxy.as_uri(), GOSUMDB='off',
                           GOTOOLCHAIN='local', GOWORK='off', GOFLAGS='',
                           GOPRIVATE='', GONOPROXY='', GONOSUMDB='',
                           GOMODCACHE=str(self.root / 'cache'))
        binary = self.root / 'app-binary'
        subprocess.run(['go', 'build', '-buildvcs=false', '-mod=mod', '-o', str(binary), '.'],
                       cwd=self.root / 'app', env=environment, check=True, capture_output=True)
        with patch.dict(os.environ, environment, clear=True):
            result = licenses.generate_notices([binary])
        self.assertIn(b'Go module example.com/dependency@v1.0.0', result)
        self.assertIn(b'Offline dependency license\nCopyright fixture author\n', result)
        self.assertIn(b'Offline dependency attribution\n', result)
        self.assertIn(b'Go toolchain go', result)
        self.assertNotIn(b'Go module example.com/app', result)
        self.assertNotIn(b'example.com/tool-only', result)


if __name__ == '__main__':
    unittest.main()
