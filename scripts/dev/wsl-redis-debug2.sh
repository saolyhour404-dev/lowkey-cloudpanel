#!/usr/bin/env bash
IP=$(hostname -I | awk '{print $1}')
echo "ip=$IP"
ss -ltnp 2>/dev/null | grep -E ':6380' || echo "not listening"
redis-cli -h "$IP" -p 6380 PING 2>&1 | head -3
redis-cli -p 6380 PING 2>&1 | head -3
tail -n 5 /tmp/lowkey-e2e-redis.log
