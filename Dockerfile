# Imagem do servidor kvdbd. Rode com UM volume persistente montado em /data.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/kvdbd ./cmd/kvdbd

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/kvdbd /kvdbd
VOLUME ["/data"]
EXPOSE 8080
ENV KVDB_ADDR=:8080
ENV KVDB_DATA_DIR=/data
# O token vem de KVDB_TOKEN na hora de rodar (nunca na imagem).
ENTRYPOINT ["/kvdbd"]