#!/usr/bin/env bash
# Probe CSRF enforcement with curl.
B=http://127.0.0.1:8080
J=/tmp/lk-cookies.txt
rm -f $J
curl -s -c $J -H 'Content-Type: application/json' -d '{"email":"owner@lowkey.test","password":"CorrectHorseBattery99!"}' $B/api/v1/auth/login >/dev/null
echo "cookies:"; grep -c lk_ $J
echo -n "POST without CSRF: "; curl -s -o /dev/null -w '%{http_code}\n' -b $J -H 'Content-Type: application/json' -d '{"name":"csrf-test-2"}' $B/api/v1/projects
CSRF=$(grep lk_csrf $J | awk '{print $7}')
echo -n "POST with CSRF: "; curl -s -o /dev/null -w '%{http_code}\n' -b $J -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{"name":"csrf-test-3"}' $B/api/v1/projects
echo -n "POST with wrong CSRF: "; curl -s -o /dev/null -w '%{http_code}\n' -b $J -H "X-CSRF-Token: wrong" -H 'Content-Type: application/json' -d '{"name":"csrf-test-4"}' $B/api/v1/projects
