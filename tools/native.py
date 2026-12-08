#!/usr/bin/env python3
"""Prepare the pinned native library and offline embedding assets for this builder."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tarfile
import tempfile
import urllib.request

ROOT = Path(__file__).resolve().parent.parent
MODEL_REVISION = "614241f622f53c4eeff9890bdc4f31cfecc418b3"
MODEL_BASE = f"https://huggingface.co/intfloat/multilingual-e5-small/resolve/{MODEL_REVISION}/"
RUNTIME_VERSION = "1.29.0"
TARGETS = {
    ("Linux", "x86_64"): ("linux_amd64", "linux-x64", "x86_64-unknown-linux-gnu", "c3fddc4f139a045b0c4902c57410f0694f1c2fdf9b6939fbe38b1aeae7cd14ba"),
    ("Linux", "aarch64"): ("linux_arm64", "linux-aarch64", "aarch64-unknown-linux-gnu", "e1799098ebc054b370f6176a450f158720f297818c613e5dc99b92e2ec82346f"),
    ("Darwin", "arm64"): ("darwin_arm64", "osx-arm64", "aarch64-apple-darwin", "d0706fc34f315d8c88639d0a8c81f2e09e815f282cabed3493c06a054352cf92"),
}


def digest(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def download(url, checksum, cache):
    dest = cache / checksum
    if dest.is_file() and digest(dest) == checksum:
        return dest
    temporary = dest.with_suffix(".partial")
    try:
        print(f"Downloading {url}", flush=True)
        with urllib.request.urlopen(url, timeout=120) as source, temporary.open("wb") as output:
            shutil.copyfileobj(source, output)
        if digest(temporary) != checksum:
            raise RuntimeError(f"checksum mismatch for {url}")
        temporary.replace(dest)
    finally:
        temporary.unlink(missing_ok=True)
    return dest


def notices(cache):
    native = ROOT / "native/corpus"
    metadata = json.loads(subprocess.check_output(
        ["cargo", "metadata", "--locked", "--format-version", "1"], cwd=native))
    supplements = json.loads((native / "licenses.json").read_text())
    output = []
    for package in sorted(metadata["packages"], key=lambda p: (p["name"], p["version"])):
        if package["source"] is None:
            continue
        name = package["name"] + "@" + package["version"]
        directory = Path(package["manifest_path"]).parent
        texts = []
        for path in sorted(directory.iterdir()):
            if path.is_file() and path.name.upper().startswith(("LICENSE", "LICENCE", "COPYING", "NOTICE", "COPYRIGHT")):
                texts.append((path.name, path.read_text()))
        for source in supplements.get(name, []):
            text = download(source["url"], source["sha256"], cache).read_text()
            texts.append((source["url"], text))
        if not texts:
            raise RuntimeError(f"missing license text for {name}; update native/corpus/licenses.json")
        output.extend([name, package["license"] or "", package["repository"] or "", ", ".join(package["authors"])])
        for source, text in texts:
            output.extend([source, text, ""])
    binding = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", "github.com/yalue/onnxruntime_go"], cwd=ROOT))
    output.extend([binding["Path"] + "@" + binding["Version"],
                   (Path(binding["Dir"]) / "LICENSE").read_text()])
    return "\n".join(output)


def extract_runtime(archive, directory, library, runtime_file, destination):
    with tarfile.open(archive) as contents:
        for member, name in [("lib/" + library, runtime_file), ("LICENSE", "runtime-license.txt"), ("ThirdPartyNotices.txt", "runtime-notices.txt")]:
            path = directory + "/" + member
            try:
                entry = contents.getmember(path)
            except KeyError:
                entry = contents.getmember("./" + path)
            if not entry.isfile():
                raise RuntimeError(f"unexpected archive member {entry.name}")
            with contents.extractfile(entry) as source, (destination / name).open("wb") as output:
                shutil.copyfileobj(source, output)


def assets(target, runtime, runtime_checksum):
    cache = ROOT / "build/native/downloads"
    cache.mkdir(parents=True, exist_ok=True)
    parent = ROOT / "internal/corpus/embedding"
    temporary = Path(tempfile.mkdtemp(prefix="assets-", dir=parent))
    try:
        sources = {
            "model.onnx": (MODEL_BASE + "onnx/model_qint8_avx512_vnni.onnx", "dd476dd0c2514e9b9be83aeb3853fac0763e0bdf4a71645407587d77c48a2d88"),
            "tokenizer.json": (MODEL_BASE + "onnx/tokenizer.json", "0b44a9d7b51c3c62626640cda0e2c2f70fdacdc25bbbd68038369d14ebdf4c39"),
            "model-license.txt": ("https://raw.githubusercontent.com/microsoft/unilm/ca43e4cd19445a536f133bf2bc25b573b2f0c7c5/LICENSE", "904dc4d8749877f1dba1cda48200d2462dccbeb7c134d5e4ef6fa75e0198c8fe"),
        }
        for name, (url, checksum) in sources.items():
            shutil.copyfile(download(url, checksum, cache), temporary / name)
        archive_name = f"onnxruntime-{runtime}-{RUNTIME_VERSION}"
        runtime_url = f"https://github.com/microsoft/onnxruntime/releases/download/v{RUNTIME_VERSION}/{archive_name}.tgz"
        archive = download(runtime_url, runtime_checksum, cache)
        mac = target.startswith("darwin_")
        library = f"libonnxruntime.{RUNTIME_VERSION}.dylib" if mac else f"libonnxruntime.so.{RUNTIME_VERSION}"
        runtime_file = "onnxruntime.dylib" if mac else "onnxruntime.so"
        extract_runtime(archive, archive_name, library, runtime_file, temporary)
        (temporary / "native-notices.txt").write_text(notices(cache))
        manifest = {
            "model": "intfloat/multilingual-e5-small",
            "revision": MODEL_REVISION,
            "dimensions": 384,
            "maxTokens": 512,
            "maxInputBytes": 16384,
            "pooling": "masked-mean-l2",
            "queryPrefix": "query: ",
            "documentPrefix": "passage: ",
            "overlapTokens": 32,
            "languages": "af am ar as az be bg bn br bs ca cs cy da de el en eo es et eu fa fi fr fy ga gd gl gu ha he hi hr hu hy id is it ja jv ka kk km kn ko ku ky la lo lt lv mg mk ml mn mr ms my ne nl no nb nn om or pa pl ps pt ro ru sa sd si sk sl so sq sr su sv sw ta te th tl tr ug uk ur uz vi xh yi zh".split(),
            "tokenizers": "0.22.2",
            "runtime": RUNTIME_VERSION,
            "runtimeFile": runtime_file,
            "platform": target,
            "sources": {name: {"url": url, "sha256": checksum} for name, (url, checksum) in sources.items()},
            "runtimeSource": {"url": runtime_url, "sha256": runtime_checksum},
            "files": {p.name: digest(p) for p in sorted(temporary.iterdir())},
        }
        (temporary / "manifest.json").write_text(json.dumps(manifest, sort_keys=True, indent=2) + "\n")
        dest = parent / "assets"
        if dest.exists():
            shutil.rmtree(dest)
        temporary.rename(dest)
        print(f"Prepared {target} assets", flush=True)
    finally:
        if temporary.exists():
            shutil.rmtree(temporary)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--assets-only", action="store_true", help="prepare model/runtime without compiling Rust")
    args = parser.parse_args()
    try:
        target, runtime, rust_target, checksum = TARGETS[(platform.system(), platform.machine())]
    except KeyError:
        parser.error("supported builders: Linux amd64/arm64 and macOS arm64")
    assets(target, runtime, checksum)
    if args.assets_only:
        return
    env = os.environ.copy()
    env["CARGO_TARGET_DIR"] = str(ROOT / "build/native")
    env.setdefault("CARGO_BUILD_JOBS", "4")
    subprocess.run(["cargo", "build", "--release", "--locked", "--target", rust_target,
                    "--manifest-path", str(ROOT / "native/corpus/Cargo.toml")], env=env, cwd=ROOT / "native/corpus", check=True)
    dest = ROOT / "native/corpus/lib" / target
    dest.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(ROOT / "build/native" / rust_target / "release/libordos_corpus.a", dest / "libordos_corpus.a")


if __name__ == "__main__":
    main()
