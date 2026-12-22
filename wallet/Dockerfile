# The wallet as a container: the API, the worker and the operations commands. docker-entrypoint.sh picks what runs.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/...

FROM alpine:3
RUN adduser -D -u 10001 wallet
WORKDIR /app
COPY --from=build /out/ /usr/local/bin/
COPY --chmod=0755 docker-entrypoint.sh /usr/local/bin/
USER wallet
EXPOSE 9090 9091 9092
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["api"]
