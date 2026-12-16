FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /payment-orchestrator .

FROM alpine:3.20
COPY --from=build /payment-orchestrator /payment-orchestrator
EXPOSE 3000
ENTRYPOINT ["/payment-orchestrator"]
