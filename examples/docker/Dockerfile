FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*
COPY bin/ordosd bin/ordos /opt/ordos/bin/
COPY workers /opt/ordos/workers/
COPY models /opt/ordos/models/
COPY LICENSE THIRD_PARTY_NOTICES.txt /opt/ordos/
ENV PATH="/opt/ordos/bin:${PATH}"
RUN /opt/ordos/bin/ordosd --version
WORKDIR /var/lib/ordos
ENTRYPOINT ["ordosd"]
