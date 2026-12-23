FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
RUN CGO_ENABLED=0 go install github.com/minio/minio@RELEASE.2025-09-07T16-13-09Z

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /go/bin/minio /minio
ENTRYPOINT ["/minio"]
