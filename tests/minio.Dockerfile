FROM golang:1.26.10-bookworm@sha256:e0c50aecba3a2edfab18924d493cd9210b73c4746fc5fd5b3bb46e0ec7f0465a AS build
RUN CGO_ENABLED=0 go install github.com/minio/minio@RELEASE.2025-09-07T16-13-09Z

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /go/bin/minio /minio
ENTRYPOINT ["/minio"]
