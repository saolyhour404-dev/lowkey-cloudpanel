#!/usr/bin/env bash
# Starts a temporary listener on 0.0.0.0:8899 in WSL for connectivity testing.
nohup python3 -m http.server 8899 --bind 0.0.0.0 --directory /tmp >/tmp/lk-nettest.log 2>&1 &
echo $! > /tmp/lk-nettest.pid
sleep 1
hostname -I | awk '{print $1}'
