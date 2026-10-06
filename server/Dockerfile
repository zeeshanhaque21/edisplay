FROM golang:1.26-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /edisplayd ./cmd/edisplayd
RUN mkdir /data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /edisplayd /edisplayd
COPY --from=build --chown=65534:65534 /data /data
USER 65534:65534
EXPOSE 8080
VOLUME /data
ENTRYPOINT ["/edisplayd"]
CMD ["-config", "/config/config.yaml"]
