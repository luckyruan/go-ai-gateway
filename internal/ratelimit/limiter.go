package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

type Limiter struct{ redis *redis.Client }

func New(address string) *Limiter {
	return &Limiter{redis: redis.NewClient(&redis.Options{Addr: address})}
}
func (l *Limiter) Close() error                   { return l.redis.Close() }
func (l *Limiter) Ping(ctx context.Context) error { return l.redis.Ping(ctx).Err() }

var script = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[2]) end
local ttl = redis.call('PTTL', KEYS[1])
return {current <= tonumber(ARGV[1]) and 1 or 0, tonumber(ARGV[1])-current, ttl}
`)

func (l *Limiter) Allow(ctx context.Context, key string, limit int) (bool, int64, time.Duration, error) {
	values, err := script.Run(ctx, l.redis, []string{"rate:" + key}, limit, time.Minute.Milliseconds()).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	remaining := values[1]
	if remaining < 0 {
		remaining = 0
	}
	return values[0] == 1, remaining, time.Duration(values[2]) * time.Millisecond, nil
}
