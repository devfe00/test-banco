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
# O token vem da variável KVDB_TOKEN (nunca coloque o token na imagem).
ENTRYPOINT ["/kvdbd", "-addr=:8080", "-data=/data"]
