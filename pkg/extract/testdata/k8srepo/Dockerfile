# Multi-stage Dockerfile fixture
FROM golang:1.23 AS builder
WORKDIR /src
COPY . .
RUN go build -o /out/gateway ./cmd/gateway

FROM gcr.io/distroless/static:nonroot AS runtime
COPY --from=builder /out/gateway /app/gateway
EXPOSE 8080 9090/udp
ENTRYPOINT ["/app/gateway"]
CMD ["--serve"]
