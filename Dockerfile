FROM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /neuron .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /neuron /neuron
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/neuron"]
