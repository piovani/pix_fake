FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/openfinance ./cmd/openfinance

FROM alpine:3
RUN adduser -D -u 10001 mock
WORKDIR /app
COPY --from=build /out/openfinance ./
USER mock
EXPOSE 8084
CMD ["./openfinance"]
