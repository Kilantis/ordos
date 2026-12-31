# ordos built from this source checkout. The build context is the repository
# root (see ../compose.yaml).
#
# With SQUO_SOURCE=squo, the build context named squo holds squo's sources and
# ordosd links squo; ORDOS_BUILD_TAGS then names squo,squo_external
# (tests/factory/perf/build-squo.sh). The default squo stage is empty.
ARG SQUO_SOURCE=no-squo
FROM scratch AS no-squo
FROM ${SQUO_SOURCE} AS squo

FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS go
FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS node

FROM rust:1.100.1-bookworm@sha256:ee8a3230f0354f37138a93947f3e75893448215e160623e125340aa2da114b1d AS build
COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local /usr/local
RUN apt-get update && apt-get install -y --no-install-recommends python3 cmake && \
    rm -rf /var/lib/apt/lists/*
ENV PATH="/usr/local/go/bin:${PATH}" \
    CARGO_HOME=/cache/cargo \
    GOPATH=/cache/go \
    GOCACHE=/cache/go-cache \
    NPM_CONFIG_CACHE=/cache/npm-cache \
    ORDOS_BUILD_CONTAINER=1
WORKDIR /src
COPY . .
COPY --from=squo / /squo
ARG ORDOS_VERSION=factory
ARG ORDOS_BUILD_TAGS=
# build/native/downloads, when the checkout has it, saves the model and runtime downloads.
# squo's static library, when its sources are present, links through a Go workspace;
# the notices of its unpublished Go module come from its sources (tools/licenses.py).
RUN --mount=type=cache,target=/cache \
    platform="linux-$(go env GOARCH)" && \
    if [ -f /squo/Cargo.toml ]; then \
        CARGO_TARGET_DIR=/cache/squo-target cargo build --release --locked \
            --manifest-path /squo/Cargo.toml -p squo-c && \
        cp /cache/squo-target/release/libsquo_c.a /squo/libsquo_c.a && \
        go work init . /squo/go && \
        export CGO_LDFLAGS=/squo/libsquo_c.a ORDOS_LOCAL_GO_MODULES=code.kilantis.com/squo=/squo/go; \
    fi && \
    ORDOS_BUILD_TAGS="$ORDOS_BUILD_TAGS" ./run.sh build prod --platform "$platform" --version "$ORDOS_VERSION" && \
    mkdir /out && tar -xzf "build/packages/ordosd-$ORDOS_VERSION-$platform.tar.gz" -C /out && \
    mv "/out/ordosd-$platform" /out/ordosd

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ordosd/bin/ /opt/ordos/bin/
COPY --from=build /out/ordosd/workers /opt/ordos/workers/
COPY --from=build /out/ordosd/models /opt/ordos/models/
COPY --from=build /out/ordosd/LICENSE /out/ordosd/THIRD_PARTY_NOTICES.txt /opt/ordos/
ENV PATH="/opt/ordos/bin:${PATH}"
RUN ordosd --version
WORKDIR /var/lib/ordos
ENTRYPOINT ["ordosd"]
