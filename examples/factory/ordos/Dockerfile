# ordos built from this source checkout. The build context is the repository
# root (see ../compose.yaml).
FROM golang:1.26.10-bookworm@sha256:e0c50aecba3a2edfab18924d493cd9210b73c4746fc5fd5b3bb46e0ec7f0465a AS go
FROM node:22-bookworm-slim@sha256:83f487e0a63425e5b4d146fb5e5be574bcbe1b7b843d3ebafdd95eaf7767a7e5 AS node

FROM rust:1.98.1-bookworm@sha256:9a73a5088750b4c95158ab26629c854c3d6fc4b173cb7bc8079ad252d8ed7bfa AS build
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
ARG ORDOS_VERSION=factory
# build/native/downloads, when the checkout has it, saves the model and runtime downloads.
RUN --mount=type=cache,target=/cache \
    platform="linux-$(go env GOARCH)" && \
    ./run.sh build prod --platform "$platform" --version "$ORDOS_VERSION" && \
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
