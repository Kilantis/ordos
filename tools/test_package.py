import io
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import package


def model_fixture(directory):
    files = {}
    for name in ('model.onnx', 'tokenizer.json', 'onnxruntime.so', 'model-license.txt',
                 'runtime-license.txt', 'runtime-notices.txt', 'native-notices.txt'):
        content = name.encode()
        (directory / name).write_bytes(content)
        files[name] = hashlib.sha256(content).hexdigest()
    manifest = {'platform': 'linux_amd64', 'runtimeFile': 'onnxruntime.so', 'files': files}
    (directory / 'manifest.json').write_text(json.dumps(manifest))
    return manifest


class DistributionTests(unittest.TestCase):
    def test_docker_examples_match_references(self):
        root = package.ROOT / 'examples'
        self.assertEqual((root / 'docker/config.yaml').read_text(), package.docker_config())
        self.assertEqual((root / 'docker/secrets.yaml').read_bytes(), (root / 'secrets.yaml').read_bytes())

    def test_reject_wrong_platform_binary(self):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / 'ordos'
            binary.write_bytes(b'placeholder')
            binary.chmod(0o700)
            with patch('package.subprocess.check_output', return_value='build\tGOOS=darwin\nbuild\tGOARCH=arm64\n'):
                with self.assertRaisesRegex(ValueError, 'not built for linux-amd64'):
                    package.check_binary(binary, 'linux-amd64')
                package.check_binary(binary, 'darwin-arm64')

    def test_reject_server_without_production_features(self):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / 'ordosd'
            binary.write_bytes(b'placeholder')
            binary.chmod(0o700)
            metadata = 'build\tGOOS=linux\nbuild\tGOARCH=amd64\n'
            for flags in ['', 'build\t-tags=ui\n', 'build\t-tags=native\n']:
                with self.subTest(flags=flags), patch('package.subprocess.check_output', return_value=metadata + flags):
                    with self.assertRaisesRegex(ValueError, 'ui and native'):
                        package.check_binary(binary, 'linux-amd64')
            with patch('package.subprocess.check_output', return_value=metadata + 'build\t-tags=ui,native\n'):
                package.check_binary(binary, 'linux-amd64')

    def test_reject_incomplete_model_manifest(self):
        with tempfile.TemporaryDirectory() as directory:
            models = Path(directory)
            manifest = model_fixture(models)
            for name in manifest['files']:
                incomplete = {**manifest, 'files': {key: value for key, value in manifest['files'].items() if key != name}}
                (models / 'manifest.json').write_text(json.dumps(incomplete))
                with self.subTest(missing=name), self.assertRaisesRegex(ValueError, 'missing required model files'):
                    package.check_models(models, 'linux-amd64')
            (models / 'manifest.json').write_text(json.dumps(manifest))
            self.assertEqual(package.check_models(models, 'linux-amd64'), manifest)
            (models / 'tokenizer.json').write_bytes(b'changed')
            with self.assertRaisesRegex(ValueError, 'checksum mismatch: tokenizer.json'):
                package.check_models(models, 'linux-amd64')

    def test_reject_wrong_runtime_empty_resources_and_unsafe_manifest_names(self):
        with tempfile.TemporaryDirectory() as directory:
            models = Path(directory)
            manifest = model_fixture(models)
            manifest['runtimeFile'] = 'onnxruntime.dylib'
            (models / 'manifest.json').write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, 'runtime file'):
                package.check_models(models, 'linux-amd64')
            manifest = model_fixture(models)
            (models / 'model-license.txt').write_bytes(b'')
            manifest['files']['model-license.txt'] = hashlib.sha256(b'').hexdigest()
            (models / 'manifest.json').write_text(json.dumps(manifest))
            with self.assertRaisesRegex(ValueError, 'empty required model file'):
                package.check_models(models, 'linux-amd64')
            for name in ('../outside', 'manifest.json'):
                manifest = model_fixture(models)
                manifest['files'][name] = '0' * 64
                (models / 'manifest.json').write_text(json.dumps(manifest))
                with self.subTest(name=name), self.assertRaisesRegex(ValueError, 'invalid model file name'):
                    package.check_models(models, 'linux-amd64')

    def test_archive_replacement_does_not_include_old_files(self):
        import tarfile
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            stage = root / 'ordosd-linux-amd64'
            stage.mkdir()
            (stage / 'old').write_text('previous release')
            destination = root / 'ordosd.tar.gz'
            with patch('sys.stdout', new_callable=io.StringIO):
                package.publish_archive(stage, destination)
                (stage / 'old').unlink()
                (stage / 'new').write_text('next release')
                package.publish_archive(stage, destination)
            with tarfile.open(destination) as archive:
                self.assertNotIn('ordosd-linux-amd64/old', archive.getnames())
                self.assertEqual(archive.extractfile('ordosd-linux-amd64/new').read(), b'next release')

    def test_server_and_cli_archives_keep_installation_files_out(self):
        import shutil
        import tarfile
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copytree(package.ROOT / 'examples', root / 'examples')
            (root / 'examples/docker/data').mkdir()
            (root / 'examples/docker/data/private').write_text('installation state')
            (root / 'examples/docker/.env').write_text('local settings')
            (root / 'docs').mkdir()
            (root / 'docs/distribution.md').write_text('instructions')
            (root / 'LICENSE').write_text('license')
            source = root / 'build/linux-amd64/ordos'
            (source / 'bin').mkdir(parents=True)
            (source / 'VERSION').write_text('1.2.3')
            for name in ['ordos', 'ordosd']:
                (source / 'bin' / name).write_bytes(name.encode())
            for target in package.PLATFORMS:
                (source / 'workers' / target).mkdir(parents=True)
                (source / 'workers' / target / 'ordosw').write_bytes(target.encode())
            (source / 'models').mkdir()
            model_fixture(source / 'models')
            with patch('package.ROOT', root), patch('package.check_binary'), patch('sys.stdout', new_callable=io.StringIO), patch('package.generate_notices', side_effect=[b'server notices', b'cli notices']) as notices:
                package.package('linux-amd64')
            self.assertEqual(notices.call_args_list[0].args[0],
                             [source / 'bin/ordosd', source / 'bin/ordos'] +
                             [source / 'workers' / target / 'ordosw' for target in package.PLATFORMS])
            self.assertEqual(notices.call_args_list[0].kwargs, {'ui': root / 'ui', 'design_system': root / 'design-system'})
            self.assertEqual(notices.call_args_list[1].args, ([source / 'bin/ordos'],))
            self.assertEqual(notices.call_args_list[1].kwargs, {})
            archives = root / 'build/packages'
            self.assertEqual(sorted(p.name for p in archives.iterdir()), ['ordos-1.2.3-linux-amd64.tar.gz', 'ordosd-1.2.3-linux-amd64.tar.gz'])
            with tarfile.open(archives / 'ordosd-1.2.3-linux-amd64.tar.gz') as archive:
                names = archive.getnames()
                self.assertEqual(archive.extractfile('ordosd-linux-amd64/THIRD_PARTY_NOTICES.txt').read(), b'server notices')
                self.assertIn('ordosd-linux-amd64/workers/darwin-arm64/ordosw', names)
                self.assertIn('ordosd-linux-amd64/examples/docker/compose.yaml', names)
                self.assertFalse(any('/data' in name or name.endswith('/.env') for name in names))
            with tarfile.open(archives / 'ordos-1.2.3-linux-amd64.tar.gz') as archive:
                self.assertIn('ordos-linux-amd64/bin/ordos', archive.getnames())
                self.assertEqual(archive.extractfile('ordos-linux-amd64/THIRD_PARTY_NOTICES.txt').read(), b'cli notices')
                self.assertFalse(any('/models' in name or '/workers' in name for name in archive.getnames()))
            with patch('package.ROOT', root), patch('package.check_binary'), patch('package.generate_notices', side_effect=[b'server', ValueError('missing license')]), patch('package.publish_archive') as publish:
                with self.assertRaisesRegex(ValueError, 'missing license'):
                    package.package('linux-amd64')
                publish.assert_not_called()
