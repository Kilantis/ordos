FROM golang:1.26.10-bookworm@sha256:e0c50aecba3a2edfab18924d493cd9210b73c4746fc5fd5b3bb46e0ec7f0465a AS go
FROM node:22-bookworm-slim@sha256:83f487e0a63425e5b4d146fb5e5be574bcbe1b7b843d3ebafdd95eaf7767a7e5 AS node
FROM rust:1.98.1-bookworm@sha256:9a73a5088750b4c95158ab26629c854c3d6fc4b173cb7bc8079ad252d8ed7bfa
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local /usr/local
RUN apt-get update && apt-get install -y --no-install-recommends python3 cmake && \
    rm -rf /var/lib/apt/lists/*
ENV PATH="/usr/local/go/bin:${PATH}" \
    CARGO_HOME=/cache/cargo \
    GOPATH=/cache/go \
    GOCACHE=/cache/go-cache \
    NPM_CONFIG_CACHE=/cache/npm-cache
WORKDIR /src
CMD ["./run.sh", "build", "prod"]
