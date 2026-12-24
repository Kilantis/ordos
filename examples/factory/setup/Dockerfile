# The init and setup services: Python, Git and the ordos CLI.
FROM python:3.13-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates openssl apache2-utils && \
    rm -rf /var/lib/apt/lists/*
RUN python3 -m pip install --no-cache-dir PyYAML==6.0.3
COPY --from=ordos /opt/ordos/bin/ordos /usr/local/bin/ordos
# Compose mounts setup.py and users.yaml under /opt/factory.
ENTRYPOINT ["python3", "-u", "/opt/factory/setup.py"]
