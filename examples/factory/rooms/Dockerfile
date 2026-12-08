# The Rooms deployer: follows the main branch of the rooms repository in Gitea,
# builds each new commit and runs it on :8080. See deploy.sh.
FROM node:24-bookworm-slim AS node
FROM golang:1.27-bookworm
COPY --from=node /usr/local /usr/local
RUN apt-get update && apt-get install -y --no-install-recommends git curl ca-certificates && \
    rm -rf /var/lib/apt/lists/* && \
    useradd --create-home --uid 10001 rooms && mkdir -p /srv/rooms && chown rooms:rooms /srv/rooms
COPY deploy.sh /usr/local/bin/deploy.sh
ENV GOPATH=/srv/rooms/cache/go GOCACHE=/srv/rooms/cache/go-build \
    NPM_CONFIG_CACHE=/srv/rooms/cache/npm GOTOOLCHAIN=local CGO_ENABLED=0
USER rooms
WORKDIR /srv/rooms
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s CMD curl -fsS http://127.0.0.1:8080/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/deploy.sh"]
