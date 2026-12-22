FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/notification ./cmd/notification

FROM alpine:3
RUN adduser -D -u 10001 mock
WORKDIR /app
COPY --from=build /out/notification ./
USER mock
EXPOSE 8083
CMD ["./notification"]
