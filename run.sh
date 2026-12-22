#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
root=$(pwd -P)
ui=http://127.0.0.1:4533
api=http://127.0.0.1:4633
settings="${XDG_CONFIG_HOME:-$HOME/.config}/crate/stack.env"
stack=./crate-stack/stack

fail() {
  printf 'Crate: %s\n' "$*" >&2
  exit 1
}

case ${1:-start} in
  start|stop|status) action=${1:-start} ;;
  *) fail 'Usage: ./run.sh [start|stop|status]' ;;
esac

for tool in docker openssl curl; do
  command -v "$tool" >/dev/null || fail "Install $tool and try again."
done
docker compose version >/dev/null 2>&1 || fail 'Install Docker Compose v2.'
docker info >/dev/null 2>&1 || fail 'Start Docker and check your Docker permissions.'

if docker container inspect crate-api >/dev/null 2>&1; then
  for mount in music data; do
    source_dir=$(docker inspect -f "{{range .Mounts}}{{if eq .Destination \"/$mount\"}}{{.Source}}{{end}}{{end}}" crate-api)
    expected="$root/$mount"
    if [[ $mount == data ]]; then expected="$root/data/dev"; fi
    [[ $source_dir == "$expected" ]] || fail "The existing crate-api uses a different /$mount directory. Run from its original checkout."
  done
elif [[ $action == start ]]; then
  mkdir -p data/dev music/Crate
  # Pin the Navidrome build that matches this fork's API.
  docker create --name crate-api --user "$(id -u):$(id -g)" \
    --publish 127.0.0.1:4633:4533 --env ND_ENABLEINSIGHTSCOLLECTOR=false \
    --volume "$root/data/dev:/data" --volume "$root/music:/music:ro" \
    deluan/navidrome@sha256:a786679ab61a7cdd22f19c4e5e899cb1eff38534427e07f92e94cb0cc75b830c >/dev/null
else
  fail 'No crate-api container found. Run ./run.sh first.'
fi

case $action in
  stop)
    "$stack" --profile ui stop
    docker stop crate-api
    echo 'Stopped Crate containers. Separately started UI servers are left running.'
    exit ;;
  status)
    docker inspect --format 'crate-api {{.State.Status}}' crate-api
    "$stack" --profile ui ps --all
    exit ;;
esac

if [[ $(docker inspect -f '{{.State.Running}}' crate-api) != true ]]; then
  docker start crate-api
fi

# Keep a host Vite session running when a developer has already started this UI.
profile=(--profile ui)
if [[ -z $("$stack" --profile ui ps -q ui) ]] && curl -s --max-time 3 "$ui/" >/dev/null; then
  curl -fsS --max-time 8 "$ui/src/discover/Home.jsx" | grep 'crate-home' >/dev/null ||
    fail 'Port 4533 is already in use by another application.'
  echo "Using the running Crate UI at $ui"
  profile=()
fi
"$stack" "${profile[@]}" up -d --build --wait --wait-timeout 180

for attempt in {1..60}; do
  if curl -fs --max-time 3 "$api/ping" >/dev/null &&
     curl -fs --max-time 5 "$ui/" >/dev/null &&
     [[ $(curl -s --max-time 3 -o /dev/null -w '%{http_code}' -d '{}' "$ui/crate/status") == 403 ]]; then
    printf '\nCrate is ready at %s/\nMusic folder: %s/music\n' "$ui" "$root"
    echo 'On the first visit, create a Navidrome admin account.'
    echo "Optional Soulseek credentials: $settings (rerun ./run.sh after editing)"
    echo 'Optional AudioMuse setup: http://127.0.0.1:4834/setup'
    exit 0
  fi
  sleep 1
done
fail 'Startup timed out. Check ./run.sh status, docker logs crate-api and ./crate-stack/stack --profile ui logs --tail 30.'
