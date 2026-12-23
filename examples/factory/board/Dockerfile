# ordos-board built from source. The source comes from the named build context
# "source" (see ../compose.yaml): a Git URL or a local checkout.
FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS go
FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS node

FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
COPY --from=node /usr/local /usr/local
RUN apt-get update && apt-get install -y --no-install-recommends python3 && \
    rm -rf /var/lib/apt/lists/*
ENV GOPATH=/cache/go GOCACHE=/cache/go-cache NPM_CONFIG_CACHE=/cache/npm-cache
WORKDIR /src
COPY --from=source --exclude=**/node_modules --exclude=build --exclude=ordos-board --exclude=data . .
ARG ORDOS_BOARD_VERSION=factory
RUN --mount=type=cache,target=/cache \
    platform="linux-$(go env GOARCH)" && \
    ./run.sh build prod --platform "$platform" --version "$ORDOS_BOARD_VERSION" && \
    mkdir /out && cp -R "build/$platform/ordos-board/bin" /out/bin && \
    cp LICENSE NOTICE /out/ && \
    (tar -xzOf build/packages/ordos-board-*-"$platform".tar.gz --wildcards '*/THIRD_PARTY_NOTICES.txt' >/out/THIRD_PARTY_NOTICES.txt || true)

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /out/bin/ordos-board /opt/ordos-board/bin/
COPY --from=build /out/LICENSE /out/NOTICE /out/THIRD_PARTY_NOTICES.txt /opt/ordos-board/
ENV PATH="/opt/ordos-board/bin:${PATH}"
RUN ordos-board --version
WORKDIR /var/lib/ordos-board
ENTRYPOINT ["ordos-board"]
