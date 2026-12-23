# The init and setup services: Python, Git and the ordos CLI.
FROM python:3.13-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates openssl apache2-utils && \
    rm -rf /var/lib/apt/lists/*
COPY --from=ordos /opt/ordos/bin/ordos /usr/local/bin/ordos
# compose.yaml mounts setup.py at /opt/factory/setup.py.
ENTRYPOINT ["python3", "-u", "/opt/factory/setup.py"]
