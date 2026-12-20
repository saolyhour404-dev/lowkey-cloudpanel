#!/usr/bin/env bash
set -u
docker rm -f exectest >/dev/null 2>&1 || true
docker run -d --name exectest --entrypoint sleep redis:7-bookworm 300 >/dev/null
sleep 1
ID=$(curl -s --unix-socket /var/run/docker.sock -X POST -H 'Content-Type: application/json' \
  -d '{"AttachStdout":true,"AttachStderr":true,"Tty":false,"Cmd":["echo","hello-exec"]}' \
  http://docker/containers/exectest/exec | python3 -c 'import sys,json; print(json.load(sys.stdin)["Id"])')
echo "exec id: $ID"
echo "--- start raw response (first 200 bytes, hex) ---"
timeout 5 curl -s --unix-socket /var/run/docker.sock -i -N -X POST -H 'Connection: Upgrade' -H 'Upgrade: tcp' -H 'Content-Type: application/json' \
  -d '{"Detach":false,"Tty":false}' "http://docker/exec/$ID/start" | head -c 200 | xxd | head -12
echo "--- exec inspect ---"
curl -s --unix-socket /var/run/docker.sock "http://docker/exec/$ID/json"; echo
docker rm -f exectest >/dev/null 2>&1 || true
