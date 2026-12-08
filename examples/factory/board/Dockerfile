# ordos-board built from source. The source comes from the named build context
# "source" (see ../compose.yaml): a Git URL or a local checkout.
FROM golang:1.26.10-bookworm@sha256:e0c50aecba3a2edfab18924d493cd9210b73c4746fc5fd5b3bb46e0ec7f0465a AS go
FROM node:22-bookworm-slim@sha256:83f487e0a63425e5b4d146fb5e5be574bcbe1b7b843d3ebafdd95eaf7767a7e5 AS node

FROM golang:1.26.10-bookworm@sha256:e0c50aecba3a2edfab18924d493cd9210b73c4746fc5fd5b3bb46e0ec7f0465a AS build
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
