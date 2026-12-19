FROM golang:1.27.1-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o lvhub ./cmd/lvhub

FROM alpine:3.19
RUN apk add --no-cache ca-certificates tzdata
ENV TZ=Asia/Kolkata
WORKDIR /app
COPY --from=builder /app/lvhub /usr/local/bin/lvhub
COPY --from=builder /app/internal/storage/migrations /app/internal/storage/migrations
COPY --from=builder /app/internal/api/static /app/internal/api/static
COPY --from=builder /app/config.yaml /app/config.yaml
EXPOSE 8080
CMD ["lvhub", "serve"]
