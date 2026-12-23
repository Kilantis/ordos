# Native search for knowledge and memories

The `ordos_corpus` Rust crate is the native search library that serves both the
knowledge and memory indexes. It builds the static library `libordos_corpus.a`
under `lib/<platform>/`, which the Go bridge in `internal/corpus/native`
links. It wraps Qdrant Edge 0.8.0 and tokenizers 0.22.2 through synchronous
C calls (`ordos_corpus_open`, `ordos_corpus_call`, `ordos_corpus_close`, `ordos_corpus_free`).
Go owns handle lifetimes; Rust owns returned buffers until Go frees them.
Edge stores vectors, graph and payload on disk and uses explicit thread limits.
SQLite remains authoritative; the server checks native hits against current rows.

From the repository root, `./run.sh ordos native` prepares this library and the
E5/ONNX Runtime files. Native library platform directories use underscores,
for example `native/corpus/lib/linux_amd64/`.
It requires Rust 1.100.1, a C/C++ compiler and Python 3 on the builder. Downloads are pinned
by checksum; runtime startup does not download anything. ORT telemetry is disabled before
the library is loaded, including its uploader and device/session files. `Cargo.lock` pins Rust
transitive dependencies. Run `./run.sh ordos test native` after preparation.
Supported builders are Linux amd64, Linux arm64 and macOS arm64. Build Linux
releases on a libc baseline compatible with their destination; a binary linked
on a newer host is not automatically compatible with an older container image.

The bundled model is the original publisher's quantized multilingual E5-small
ONNX export (MIT), 384 dimensions and 512 tokens including its retrieval prefix.
The export filename mentions AVX512 VNNI; ONNX Runtime dispatches CPU kernels.
Do not infer target compatibility from that filename: each supported release
must use its matching runtime, and AMD64 qualification does not test ARM.
Execution and resource checks do not qualify retrieval accuracy against the
full-precision model. Evaluate relevance on the project corpus and target CPU.
The manifest records artifact URLs, revisions, checksums, language coverage,
pooling, prefixes and runtime version. Model updates are distribution releases.

Qdrant Edge and tokenizers use Apache-2.0; ONNX Runtime and its Go binding use MIT.
The distribution includes model/runtime licenses, runtime third-party notices
and license texts from the locked Rust dependency graph and Go runtime binding.
`licenses.json` pins upstream supplements for crates that omit their license text.
For crates offering Apache-2.0 as an alternative but shipping no license file,
the supplement selects the Apache-2.0 text.

The model cache must be on a filesystem that permits loading executable libraries
(`noexec` prevents ONNX Runtime loading). Old `data-directory/models/` cache folders
can be removed while ordosd is stopped; startup reconstructs the required version.
