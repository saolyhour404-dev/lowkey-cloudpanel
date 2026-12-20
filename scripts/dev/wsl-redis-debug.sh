#!/usr/bin/env bash
echo "--- redis-cli EVAL test ---"
redis-cli -n 1 EVAL 'if redis.call("EXISTS", KEYS[1]) == 1 then return 0 end redis.call("HSET", KEYS[1], "msg", ARGV[1], "state", "pending", "pending_since", ARGV[3]) redis.call("LPUSH", KEYS[2], ARGV[2]) return 1' 2 'asynq:{default}:t:test123' 'asynq:{default}:pending' '{"hello":"world"}' 'taskid123' '1766220000000000000'
redis-cli -n 1 DEL 'asynq:{default}:t:test123' >/dev/null
redis-cli -n 1 LRANGE 'asynq:{default}:pending' 0 -1
echo "--- redis log tail ---"
tail -n 15 /var/log/redis/redis-server.log 2>/dev/null || sudo -n tail -n 15 /var/log/redis/redis-server.log 2>/dev/null || echo "(log not readable)"
echo "--- redis config ---"
redis-cli CONFIG GET maxmemory-policy
redis-cli INFO server | grep -E 'redis_version|os:|multiplexing' | head -5
