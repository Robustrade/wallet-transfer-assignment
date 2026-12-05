FROM golang:1.25-bookworm AS source
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
FROM source AS build
RUN CGO_ENABLED=0 go build -trimpath -o /out/wallet-api ./main
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/wallet-api /wallet-api
EXPOSE 8080
ENTRYPOINT ["/wallet-api"]
