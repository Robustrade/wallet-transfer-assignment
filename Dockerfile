FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /wallet-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /wallet-service /wallet-service
EXPOSE 8080
ENTRYPOINT ["/wallet-service"]
