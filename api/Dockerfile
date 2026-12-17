FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /ctfbasis ./cmd/server

FROM scratch
COPY --from=builder /ctfbasis /ctfbasis
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --chmod=1777 --from=builder /tmp /tmp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/ctfbasis"]