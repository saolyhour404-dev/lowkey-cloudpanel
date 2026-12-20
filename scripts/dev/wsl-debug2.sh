#!/usr/bin/env bash
echo "--- listeners in WSL ---"
ss -ltnp 2>/dev/null | grep -E ':(8080|8443|3000)[[:space:]]' || echo "(none)"
echo "--- curl from WSL ---"
curl -s -m 5 http://127.0.0.1:8080/api/v1/healthz; echo
echo "--- api log lines after curl ---"
tail -n 3 /tmp/lowkey-e2e/logs/api.log
echo "--- login attempt against 127.0.0.1:8080 ---"
curl -s -m 5 -H 'Content-Type: application/json' -d '{"email":"owner@lowkey.test","password":"CorrectHorseBattery99!"}' http://127.0.0.1:8080/api/v1/auth/login | head -c 200; echo
tail -n 3 /tmp/lowkey-e2e/logs/api.log
