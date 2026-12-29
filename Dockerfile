# 1. Build the screens as plain files.
FROM node:24-alpine AS screens
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY app app
COPY components components
COPY lib lib
COPY scripts scripts
COPY next.config.ts tsconfig.json ./
RUN npm run build

# 2. Build the Go server as one program.
FROM golang:1.27-alpine AS server
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server .

# 3. The final image has only the program, the screens, and git for opening pull requests.
FROM alpine:3.22
RUN apk add --no-cache git ca-certificates && adduser -D -u 10001 pilot
COPY --from=server /server /usr/local/bin/server
COPY --from=screens /app/out /screens
ENV SCREENS=/screens ADDR=0.0.0.0:8080
USER pilot
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=20s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["server"]
