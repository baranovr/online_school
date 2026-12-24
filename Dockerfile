FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && mkdir -p /out/data/files

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
# Каталог для загрузок принадлежит пользователю nonroot (uid 65532), чтобы приложение могло писать в том.
COPY --from=build --chown=65532:65532 /out/data /data
ENV ADDR=:8080 FILES_DIR=/data/files
EXPOSE 8080
ENTRYPOINT ["/server"]
