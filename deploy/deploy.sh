#!/usr/bin/env bash
# Build the arm64 image here, ship it over ssh, and (re)start it on the server.
# Re-run to update. config.yaml, .env and data/ on the server are never overwritten.
#   HOST=moonscape@192.168.68.119 DIR=docker/edisplay EDISPLAY_PORT=8096 deploy/deploy.sh
set -euo pipefail
HOST=${HOST:-moonscape@192.168.68.119}
DIR=${DIR:-docker/edisplay}   # relative to the remote home
PORT=${EDISPLAY_PORT:-8096}
PLATFORM=${PLATFORM:-linux/arm64}
cd "$(dirname "$0")/.."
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
    printf 'EDISPLAY_ADMIN_TOKEN=%s\nHA_TOKEN=\nEDISPLAY_PORT=$PORT\nPUID=%s\nPGID=%s\n' \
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
