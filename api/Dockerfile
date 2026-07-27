FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go get github.com/docker/go-connections@v0.5.0 && go mod tidy
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /ctfbasis ./cmd/server

FROM scratch
COPY --from=builder /ctfbasis /ctfbasis
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --chmod=1777 --from=builder /tmp /tmp
EXPOSE 8080
ENTRYPOINT ["/ctfbasis"]