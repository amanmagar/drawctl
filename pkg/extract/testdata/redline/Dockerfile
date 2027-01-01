FROM golang:1.23 AS builder
WORKDIR /src
COPY . .
RUN go build -o /out/app ./cmd/checkout

FROM gcr.io/distroless/static:nonroot AS runtime
COPY --from=builder /out/app /app
EXPOSE 8080
ENTRYPOINT ["/app"]
