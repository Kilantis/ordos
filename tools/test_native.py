import io
from pathlib import Path
import tarfile
import tempfile
import unittest

from native import extract_runtime


class RuntimeArchiveTests(unittest.TestCase):
    def test_extracts_library_and_notices_with_optional_dot_prefix(self):
        for prefix in ("", "./"):
            with self.subTest(prefix=prefix), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                archive = root / "runtime.tar.gz"
                files = {"lib/runtime": b"library", "LICENSE": b"license", "ThirdPartyNotices.txt": b"notices"}
                with tarfile.open(archive, "w:gz") as contents:
                    for name, data in files.items():
                        entry = tarfile.TarInfo(prefix + "runtime/" + name)
                        entry.size = len(data)
                        contents.addfile(entry, io.BytesIO(data))
                extract_runtime(archive, "runtime", "runtime", "onnxruntime", root)
                self.assertEqual((root / "onnxruntime").read_bytes(), b"library")
                self.assertEqual((root / "runtime-license.txt").read_bytes(), b"license")
                self.assertEqual((root / "runtime-notices.txt").read_bytes(), b"notices")
