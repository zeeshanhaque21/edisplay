#!/usr/bin/env bash
# Build the arm64 image here, ship it over ssh, and (re)start it on the server.
# Re-run to update. config.yaml, .env and data/ on the server are never overwritten.
# Settings come from .env in the repo root (see .env.example): EDISPLAY_SERVER_USER,
# EDISPLAY_SERVER_HOST, EDISPLAY_SERVER_DIR, EDISPLAY_PORT, EDISPLAY_BASE_URL, TIMEZONE.
# Any of them can be overridden from the environment for a single run.
set -euo pipefail
cd "$(dirname "$0")/.."
ENV_FILE=${EDISPLAY_ENV_FILE:-.env}
[ -f "$ENV_FILE" ] || ENV_FILE="$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null | xargs -I{} dirname {})/.env"
if [ -f "$ENV_FILE" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|\#*) continue ;; esac
    case "$line" in *=*) ;; *) continue ;; esac
    key=${line%%=*}; val=${line#*=}; val=${val%% \#*}
    case "$val" in \"*\") val=${val#\"}; val=${val%\"} ;; esac
    [ -n "${!key+x}" ] || export "$key=$val"
  done < "$ENV_FILE"
fi
: "${EDISPLAY_SERVER_USER:?set EDISPLAY_SERVER_USER in .env}" "${EDISPLAY_SERVER_HOST:?set EDISPLAY_SERVER_HOST in .env}"
HOST=${HOST:-$EDISPLAY_SERVER_USER@$EDISPLAY_SERVER_HOST}
DIR=${DIR:-${EDISPLAY_SERVER_DIR:-docker/edisplay}}   # relative to the remote home
PORT=${EDISPLAY_PORT:-8096}
BASE_URL=${EDISPLAY_BASE_URL:-http://$EDISPLAY_SERVER_HOST:$PORT}
TZ_NAME=${TIMEZONE:-UTC}
PLATFORM=${PLATFORM:-linux/arm64}
VERSION=$(git describe --tags --always --dirty 2>/dev/null || date +%Y%m%d%H%M)

echo "== build $VERSION for $PLATFORM"
docker buildx build --platform "$PLATFORM" -t edisplay:latest -t "edisplay:$VERSION" \
  --build-arg "VERSION=$VERSION" --load server

echo "== ship image"
docker save edisplay:latest | ssh "$HOST" docker load

echo "== install files"
ssh "$HOST" "mkdir -p $DIR/data"
scp -q deploy/compose.yaml "$HOST:$DIR/compose.yaml"
if ssh "$HOST" "test -f $DIR/config.yaml"; then echo "config.yaml: kept"; else
  scp -q deploy/config.yaml "$HOST:$DIR/config.yaml" && echo "config.yaml: installed the default"; fi
ssh "$HOST" "cd $DIR
  if [ -f .env ]; then echo '.env: kept'; else
    umask 077
    printf 'EDISPLAY_ADMIN_TOKEN=%s\nHA_TOKEN=\nEDISPLAY_PORT=$PORT\nEDISPLAY_BASE_URL=$BASE_URL\nTIMEZONE=$TZ_NAME\nPUID=%s\nPGID=%s\n' \
      \"\$(head -c 24 /dev/urandom | base64 | tr -d '=+/')\" \"\$(id -u)\" \"\$(id -g)\" > .env
    echo '.env: created with a new admin token'
  fi
  docker compose up -d
  docker compose ps"

echo "== wait for health"
for _ in $(seq 1 20); do
  s=$(ssh "$HOST" "docker inspect -f '{{.State.Health.Status}}' edisplay" 2>/dev/null || true)
  [ "$s" = healthy ] && { echo "edisplay is healthy on port $PORT"; exit 0; }
  sleep 2
done
echo "not healthy after 40s:" >&2; ssh "$HOST" "docker logs --tail 20 edisplay" >&2; exit 1
