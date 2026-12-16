FROM golang:1.23 AS build
WORKDIR /src
COPY . .
RUN go build -o /gateway ./cmd/gateway

FROM gcr.io/distroless/base
COPY --from=build /gateway /gateway
EXPOSE 8080
ENTRYPOINT ["/gateway"]
