FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS go
FROM node:22-bookworm-slim@sha256:83f487e0a63425e5b4d146fb5e5be574bcbe1b7b843d3ebafdd95eaf7767a7e5 AS node
FROM rust:1.100.1-bookworm@sha256:ee8a3230f0354f37138a93947f3e75893448215e160623e125340aa2da114b1d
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
