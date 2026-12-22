FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /duskshine-server ./cmd/duskshine-server

FROM gcr.io/distroless/static
COPY --from=build /duskshine-server /duskshine-server
VOLUME /data
ENTRYPOINT ["/duskshine-server"]
