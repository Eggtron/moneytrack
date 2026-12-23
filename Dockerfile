FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /moneytrack .

FROM alpine:3.22
RUN adduser -D -u 1000 app && mkdir /data && chown app /data
COPY --from=build /moneytrack /usr/local/bin/moneytrack
USER app
ENV DATA_DIR=/data PORT=8080 TRUST_PROXY=true TZ=Europe/Berlin
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["moneytrack", "health"]
CMD ["moneytrack", "serve"]
