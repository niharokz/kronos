#
#       ███╗   ██╗██╗██╗  ██╗ █████╗ ██████╗ ███████╗
#       ████╗  ██║██║██║  ██║██╔══██╗██╔══██╗██╔════╝
#       ██╔██╗ ██║██║███████║███████║██████╔╝███████╗
#       ██║╚██╗██║██║██╔══██║██╔══██║██╔══██╗╚════██║
#       ██║ ╚████║██║██║  ██║██║  ██║██║  ██║███████║
#       ╚═╝  ╚═══╝╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚══════╝
#       DRAFTED BY [https://nih.ar] ON 06-10-2026
#       SOURCE [Dockerfile] LAST MODIFIED ON 29-12-2026
#

# ── Build ────────────────────────────────────────────────────────────────
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
# VERSION is the one version source; vet and tests run on every build.
RUN CGO_ENABLED=0 go vet ./... \
 && CGO_ENABLED=0 go test ./... \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(cat VERSION)" -o /out/kronos ./cmd/kronos

# ── Run ──────────────────────────────────────────────────────────────────
# Alpine (not scratch) so script jobs have /bin/sh and basic tools.
# Add packages your scripts need here, e.g.: RUN apk add --no-cache python3
FROM alpine:3.23
LABEL org.opencontainers.image.title="kronos" \
      org.opencontainers.image.description="Small modular job scheduler for a self-hosted notes vault" \
      org.opencontainers.image.licenses="MIT"
# tzdata: script jobs (date, ls) see .env TZ too; Kronos itself has zone data built in.
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /out/kronos /app/kronos
ENV PATH="/app:${PATH}"
# Non-root by default; compose.yml overrides it with PUID:PGID from .env.
USER 1000:1000
CMD ["kronos", "serve"]
