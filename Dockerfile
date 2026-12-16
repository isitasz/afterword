FROM golang:1.25-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/afterword ./cmd/afterword

FROM alpine:3.22 AS runtime
RUN apk add --no-cache ca-certificates && addgroup -S afterword && adduser -S -G afterword afterword
WORKDIR /app
COPY --from=build /out/afterword /app/afterword

ENV PORT=10000
EXPOSE 10000

USER afterword
ENTRYPOINT ["/app/afterword"]
