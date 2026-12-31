#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: $0 <gnome|kde> <x11|wayland> [image-tag]" >&2
  exit 2
}

if (($# < 2 || $# > 3)); then
  usage
fi

DE="$1"
SESSION="$2"
IMAGE_TAG="${3:-conf-e2e-${DE}}"

case "$DE" in
  gnome|kde) ;;
  *)
    echo "error: invalid desktop environment '$DE' (expected gnome or kde)" >&2
    usage
    ;;
esac

case "$SESSION" in
  x11|wayland) ;;
  *)
    echo "error: invalid session type '$SESSION' (expected x11 or wayland)" >&2
    usage
    ;;
esac

CONTAINER_NAME="conf-e2e-${DE}-${SESSION}-$$"

cleanup() {
  local rc=$?
  set +e
  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
  exit "$rc"
}
trap cleanup EXIT

echo "=== Booting systemd container ${CONTAINER_NAME} (${DE}/${SESSION}, image=${IMAGE_TAG}) ==="
docker run -d \
  --name "$CONTAINER_NAME" \
  --privileged \
  --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
  --tmpfs /run \
  --tmpfs /run/lock \
  --tmpfs /tmp:rw,exec,mode=1777 \
  "$IMAGE_TAG" >/dev/null

# Wait up to ~30s for user@1000.service systemd instance to reach running or degraded.
READY=0
LAST_STATUS=""
for ((i = 1; i <= 60; i++)); do
  LAST_STATUS="$(docker exec -u tester -e XDG_RUNTIME_DIR=/run/user/1000 "$CONTAINER_NAME" \
    systemctl --user is-system-running 2>/dev/null || true)"
  if [[ "$LAST_STATUS" == "running" || "$LAST_STATUS" == "degraded" ]]; then
    READY=1
    break
  fi
  sleep 0.5
done

if ((READY != 1)); then
  echo "error: timed out waiting for systemd --user (last status: '${LAST_STATUS}')" >&2
  echo "--- systemctl --failed ---" >&2
  docker exec "$CONTAINER_NAME" systemctl --failed --no-pager >&2 || true
  echo "--- journalctl -u user@1000.service ---" >&2
  docker exec "$CONTAINER_NAME" journalctl -u user@1000.service --no-pager -n 100 >&2 || true
  echo "--- docker logs ${CONTAINER_NAME} ---" >&2
  docker logs "$CONTAINER_NAME" >&2 || true
  exit 1
fi

echo "=== systemd --user ready (status=${LAST_STATUS}); running E2E suite ==="
docker exec -u tester \
  -e HOME=/home/tester \
  -e XDG_RUNTIME_DIR=/run/user/1000 \
  -e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus \
  -e CONF_BIN=/usr/local/bin/conf \
  -e CONF_E2E_DE="$DE" \
  -e CONF_E2E_SESSION="$SESSION" \
  -e CONF_E2E_SYSTEMD=1 \
  -e CONF_E2E_STRICT=1 \
  -e LIBGL_ALWAYS_SOFTWARE=1 \
  "$CONTAINER_NAME" \
  /src/tests/e2e/run-systemd.sh
