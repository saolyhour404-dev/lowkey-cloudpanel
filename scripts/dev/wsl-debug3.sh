#!/usr/bin/env bash
env | grep -i proxy || echo "(no proxy env)"
echo "--- listeners ---"
ss -ltnp 2>/dev/null | grep -E ':(8080|8443)[[:space:]]' || echo "(none)"
echo "--- curl verbose ---"
curl -sv -m 5 http://127.0.0.2:8080/api/v1/healthz 2>&1 | tail -n 15
echo "--- localhost / 127.0.0.1 check ---"
curl -s -m 5 -o /dev/null -w '127.0.0.2 -> %{http_code}\n' http://127.0.0.2:8080/api/v1/healthz
