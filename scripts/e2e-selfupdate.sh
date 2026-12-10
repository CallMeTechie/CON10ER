#!/usr/bin/env bash
# End-to-end test of the container self-update (M19) on the local Docker engine.
#
# Builds three server images from this checkout with the test-only build tag
# con10er_insecure_update (the only builds in which the signature check can be
# switched off; release builds never set it), tagged as different versions:
#   0.2.0-e2e.1  installed first
#   0.2.0-e2e.2  update target: must replace the container and keep its data
#   0.2.0-e2e.3  broken (exits on start): the helper must roll back to e2e.2
# The images go to a throw-away local registry, a small fake GitHub API offers
# the releases. Everything runs with the host network; the server listens on
# CON10ER_E2E_PORT (default 18121). All containers, volumes and images are
# removed at the end.
#
# Usage: scripts/e2e-selfupdate.sh   (needs docker, go, python3, curl; web/build
# must exist, e.g. after `make web`)
set -euo pipefail
cd "$(dirname "$0")/.."

PORT=${CON10ER_E2E_PORT:-18121}
REGISTRY_IMAGE=${CON10ER_E2E_REGISTRY_IMAGE:-ghcr.io/distribution/distribution:3.0.0}
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()'; }
REG_PORT=$(free_port)
GH_PORT=$(free_port)
REG=127.0.0.1:$REG_PORT
REPO=$REG/con10er-e2e
NAME=c10-e2e-selfupdate
VOL=c10-e2e-selfupdate-data
WORK=$(mktemp -d)
GH_PID=""
export NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost

cleanup() {
  set +e
  [ -n "$GH_PID" ] && kill "$GH_PID" 2>/dev/null
  for id in $(docker ps -aq --filter "name=$NAME") $(docker ps -aq --filter "label=io.con10er.purpose=self-update"); do
    docker rm -f "$id" >/dev/null 2>&1
  done
  docker rm -f "$NAME-registry" >/dev/null 2>&1
  docker volume rm "$VOL" >/dev/null 2>&1
  docker images --format '{{.Repository}}:{{.Tag}} {{.ID}}' | awk -v r="$REPO" 'index($1, r)==1 {print $2}' | sort -u | xargs -r docker rmi -f >/dev/null 2>&1
  docker images --format '{{.Repository}}@{{.Digest}}' | grep "^$REPO@" | xargs -r docker rmi -f >/dev/null 2>&1
  rm -rf "$WORK"
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; docker logs --tail 30 "$NAME" 2>&1 | sed 's/^/  server: /' >&2 || true; exit 1; }

[ -f internal/webui/dist/index.html ] || cp -R web/build/. internal/webui/dist/

echo "== building test images"
docker run -d --name "$NAME-registry" --network host -e REGISTRY_HTTP_ADDR="$REG" "$REGISTRY_IMAGE" >/dev/null
mkdir -p "$WORK/ctx/data"
for v in 0.2.0-e2e.1 0.2.0-e2e.2 0.2.0-e2e.3; do
  CGO_ENABLED=0 go build -tags con10er_insecure_update -trimpath \
    -ldflags "-s -w -X github.com/callmetechie/con10er/internal/version.Version=$v" \
    -o "$WORK/ctx/con10er-server" ./cmd/con10er-server
  extra=""
  [ "$v" = 0.2.0-e2e.3 ] && extra='ENV CON10ER_LOG_LEVEL=broken'
  cat > "$WORK/ctx/Dockerfile" <<EOF
FROM gcr.io/distroless/static-debian12:nonroot
COPY con10er-server /usr/local/bin/con10er-server
COPY --chown=nonroot:nonroot data /data
ENV CON10ER_DATA_DIR=/data CON10ER_LISTEN=127.0.0.1:$PORT
$extra
USER nonroot:nonroot
HEALTHCHECK --interval=3s --timeout=3s --start-period=5s --retries=3 CMD ["/usr/local/bin/con10er-server", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/con10er-server"]
EOF
  docker build -q -t "$REPO:$v" "$WORK/ctx" >/dev/null
  docker push -q "$REPO:$v" >/dev/null
  docker rmi "$REPO:$v" >/dev/null
done

echo "== fake GitHub releases on :$GH_PORT"
mkdir -p "$WORK/gh"
cat > "$WORK/gh/serve.py" <<'EOF'
import http.server, json, os, sys
root = sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/repos/CallMeTechie/CON10ER/releases"):
            body = open(os.path.join(root, "releases.json"), "rb").read()
        elif self.path.endswith("/CHANGELOG.md"):
            v = self.path.split("/")[-2].lstrip("v")
            body = f"# Changelog\n\n## [{v}] – 2026-12-10\n\n### Behoben\n\n- Testeintrag für {v}\n".encode()
        else:
            self.send_response(404); self.end_headers(); return
        self.send_response(200); self.end_headers(); self.wfile.write(body)
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
EOF
release() { # versions...
  python3 - "$WORK/gh/releases.json" "$@" <<'EOF'
import json, sys
out = [{"tag_name": "v" + v, "name": v, "draft": False, "prerelease": False, "published_at": "2026-12-10T10:00:00Z",
        "html_url": "https://example.invalid/" + v, "body": "", "assets": []} for v in sys.argv[2:]]
json.dump(out, open(sys.argv[1], "w"))
EOF
}
release 0.2.0-e2e.1 0.2.0-e2e.2
python3 "$WORK/gh/serve.py" "$GH_PORT" "$WORK/gh" &
GH_PID=$!

echo "== starting $REPO:0.2.0-e2e.1"
docker run -d --name "$NAME" --network host --read-only --tmpfs /tmp --security-opt no-new-privileges:true --cap-drop ALL \
  --group-add "$(stat -c %g /var/run/docker.sock)" -v "$VOL:/data" -v /var/run/docker.sock:/var/run/docker.sock \
  --restart unless-stopped --label io.con10er.e2e=selfupdate \
  -e CON10ER_UPDATE_INSECURE_SKIP_VERIFY=true -e CON10ER_UPDATE_API_URL="http://127.0.0.1:$GH_PORT" \
  -e CON10ER_REGISTRY_ALLOW_PRIVATE=true -e CON10ER_REGISTRY_PLAIN_HTTP="$REG" -e CON10ER_LOG_FORMAT=text \
  -e CON10ER_PUBLIC_URL="http://127.0.0.1:$PORT" "$REPO:0.2.0-e2e.1" >/dev/null

B="http://127.0.0.1:$PORT"
J="$WORK/cookies"
api() {
  local out code
  out=$(curl -s -w '\n%{http_code}' -b "$J" -c "$J" -H "Origin: $B" -H 'Content-Type: application/json' "$@") || return 1
  code=${out##*$'\n'}
  out=${out%$'\n'*}
  if [ "${code:0:1}" != 2 ]; then echo "HTTP $code for $*: $out" >&2; return 1; fi
  printf '%s' "$out"
}
for _ in $(seq 1 60); do curl -sf "$B/healthz" >/dev/null 2>&1 && break; sleep 1; done
TOKEN=$(docker logs "$NAME" 2>&1 | grep -o "setup_token=[A-Za-z0-9_-]*" | head -1 | cut -d= -f2 || true)
[ -n "$TOKEN" ] || fail "no setup token"
api -X POST "$B/api/v1/auth/setup" -d "{\"setupToken\":\"$TOKEN\",\"username\":\"admin\",\"password\":\"E2E-Passwort-2026\"}" >/dev/null
version() { curl -sf "$B/api/v1/system/info" -b "$J" | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])' 2>/dev/null || true; }
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

echo "== check and update to 0.2.0-e2e.2"
# The test versions are pre-releases (semver "-e2e.N").
api -X PUT "$B/api/v1/system/updates/settings" -d '{"channel":"prerelease","autoCheck":false,"notify":true}' >/dev/null
st=$(api -X POST "$B/api/v1/system/updates/check")
echo "$st" | field 'd["installType"], d.get("latest",{}).get("version"), d.get("verification"), d["canUpdate"], d.get("lastCheckError"), d.get("cannotUpdateReason")'
[ "$(echo "$st" | field 'd["canUpdate"]')" = True ] || fail "update not possible: $(echo "$st" | field 'd.get("cannotUpdateReason")')"
OLD_ID=$(docker inspect -f '{{.Id}}' "$NAME")
api -X POST "$B/api/v1/system/updates/apply" -d '{"version":"0.2.0-e2e.2","backup":false}' >/dev/null
for _ in $(seq 1 120); do [ "$(version)" = 0.2.0-e2e.2 ] && break; sleep 2; done
[ "$(version)" = 0.2.0-e2e.2 ] || fail "server did not come back with 0.2.0-e2e.2"
NEW_ID=$(docker inspect -f '{{.Id}}' "$NAME")
[ "$OLD_ID" != "$NEW_ID" ] || fail "container was not replaced"
[ "$(docker inspect -f '{{.HostConfig.RestartPolicy.Name}} {{index .Config.Labels "io.con10er.e2e"}}' "$NAME")" = "unless-stopped selfupdate" ] || fail "configuration not kept"
sleep 3
st=$(api "$B/api/v1/system/updates")
[ "$(echo "$st" | field 'd["history"][0]["status"]+" "+d["history"][0]["toVersion"]')" = "succeeded 0.2.0-e2e.2" ] || fail "history: $(echo "$st" | field 'd["history"]')"
for _ in $(seq 1 30); do [ "$(docker ps -aq --filter "name=$NAME" | wc -l)" = 2 ] && break; sleep 2; done
left=$(docker ps -aq --filter "name=$NAME" | wc -l)
[ "$left" = 2 ] || fail "expected server and registry only, found $left containers: $(docker ps -a --filter "name=$NAME" --format '{{.Names}}')"
api "$B/api/v1/auth/me" >/dev/null || fail "session lost: the data volume was not kept"
echo "   ok: replaced, same settings and data, history succeeded"

echo "== broken release 0.2.0-e2e.3 must roll back"
release 0.2.0-e2e.1 0.2.0-e2e.2 0.2.0-e2e.3
api -X POST "$B/api/v1/system/updates/check" >/dev/null
api -X POST "$B/api/v1/system/updates/apply" -d '{"version":"0.2.0-e2e.3","backup":false}' >/dev/null
status=""
for _ in $(seq 1 150); do
  status=$(api "$B/api/v1/system/updates" 2>/dev/null | field 'd["history"][0]["status"]+" "+d["history"][0]["toVersion"]' 2>/dev/null || true)
  [ "$status" = "rolled_back 0.2.0-e2e.3" ] && break
  sleep 2
done
[ "$status" = "rolled_back 0.2.0-e2e.3" ] || fail "no rollback recorded (last: $status)"
[ "$(version)" = 0.2.0-e2e.2 ] || fail "old version not running after rollback"
echo "   ok: rolled back to 0.2.0-e2e.2: $(api "$B/api/v1/system/updates" | field 'd["history"][0].get("message","")')"
echo "PASS"
