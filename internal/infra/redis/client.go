package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	keyPrefixLock    = "apex:lock:sess:"
	keyPrefixCache   = "apex:cache:"
	keyPrefixStream  = "apex:run:stream:"
	channelCacheInvl = "apex:cache:inval"
	channelRunCancel = "apex:run:cancel:"
)

var (
	releaseLockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)
	renewLockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)
)

// Client wraps go-redis for hot-path distributed locks, non-sensitive metadata caches,
// run event stream buffering, and cache invalidation pub/sub. Never store plaintext API keys here.
type Client struct {
	rdb *goredis.Client
}

func Open(ctx context.Context, rawURL string) (*Client, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("empty REDIS_URL")
	}
	opts, err := goredis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	if opts.PoolSize <= 0 {
		opts.PoolSize = 64
	}
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = 5 * time.Second
	}
	rdb := goredis.NewClient(opts)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Client{rdb: rdb}, nil
}

func NewFromClient(rdb *goredis.Client) *Client {
	if rdb == nil {
		return nil
	}
	return &Client{rdb: rdb}
}

func (c *Client) Raw() *goredis.Client {
	if c == nil {
		return nil
	}
	return c.rdb
}

func (c *Client) Ping(ctx context.Context) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis client unavailable")
	}
	return c.rdb.Ping(ctx).Err()
}

func (c *Client) Close() error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.Close()
}

func randomToken() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// AcquireSessionLock acquires a distributed per-session mutex with background watchdog renewal.
// It retries until ctx expires so concurrent calls to the same session serialize cleanly across replicas.
func (c *Client) AcquireSessionLock(ctx context.Context, lockKey string, ttl time.Duration) (func(), error) {
	if c == nil || c.rdb == nil {
		return func() {}, nil
	}
	if ttl < 5*time.Second {
		ttl = 30 * time.Second
	}
	fullKey, tok := keyPrefixLock+strings.TrimSpace(lockKey), randomToken()
	backoff := 25 * time.Millisecond
	for {
		ok, err := c.rdb.SetNX(ctx, fullKey, tok, ttl).Result()
		if err != nil {
			return nil, fmt.Errorf("acquire redis lock %s: %w", lockKey, err)
		}
		if ok {
			break
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		if backoff < 250*time.Millisecond {
			backoff *= 2
		}
	}

	stopRenew := make(chan struct{})
	renewBase := context.WithoutCancel(ctx)
	go func() {
		ticker := time.NewTicker(ttl / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stopRenew:
				return
			case <-ticker.C:
				rctx, cancel := context.WithTimeout(renewBase, 2*time.Second)
				_, _ = renewLockScript.Run(rctx, c.rdb, []string{fullKey}, tok, ttl.Milliseconds()).Result()
				cancel()
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			close(stopRenew)
			rctx, cancel := context.WithTimeout(renewBase, 2*time.Second)
			defer cancel()
			_, _ = releaseLockScript.Run(rctx, c.rdb, []string{fullKey}, tok).Result()
		})
	}, nil
}

// GetJSON reads a non-sensitive cached JSON payload from Redis.
func (c *Client) GetJSON(ctx context.Context, key string, dst any) (bool, error) {
	if c == nil || c.rdb == nil {
		return false, nil
	}
	raw, err := c.rdb.Get(ctx, keyPrefixCache+key).Bytes()
	if errors.Is(err, goredis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, err
	}
	return true, nil
}

// SetJSON writes a non-sensitive cached JSON payload into Redis with bounded TTL.
func (c *Client) SetJSON(ctx context.Context, key string, v any, ttl time.Duration) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, keyPrefixCache+key, raw, ttl).Err()
}

// DeleteCache deletes a cache key and broadcasts an invalidation notice to peer replicas.
func (c *Client) DeleteCache(ctx context.Context, key string) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	pipe := c.rdb.Pipeline()
	pipe.Del(ctx, keyPrefixCache+key)
	pipe.Publish(ctx, channelCacheInvl, key)
	_, err := pipe.Exec(ctx)
	return err
}

// SubscribeInvalidations listens for cache invalidation keys published by peer replicas.
func (c *Client) SubscribeInvalidations(ctx context.Context, onKey func(string)) {
	if c == nil || c.rdb == nil || onKey == nil {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		ps := c.rdb.Subscribe(ctx, channelCacheInvl)
		ch := ps.Channel()
	loop:
		for {
			select {
			case <-ctx.Done():
				_ = ps.Close()
				return
			case msg, ok := <-ch:
				if !ok {
					break loop
				}
				if k := strings.TrimSpace(msg.Payload); k != "" {
					onKey(k)
				}
			}
		}
		_ = ps.Close()
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// PublishCancel notifies peer replicas to cancel an active in-process harness run.
func (c *Client) PublishCancel(ctx context.Context, runID string) error {
	if c == nil || c.rdb == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	return c.rdb.Publish(ctx, channelRunCancel+strings.TrimSpace(runID), "cancel").Err()
}

// SubscribeCancels listens across replicas for remote cancel broadcasts (apex:run:cancel:*).
func (c *Client) SubscribeCancels(ctx context.Context, onRunID func(string)) {
	if c == nil || c.rdb == nil || onRunID == nil {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		ps := c.rdb.PSubscribe(ctx, channelRunCancel+"*")
		ch := ps.Channel()
	loop:
		for {
			select {
			case <-ctx.Done():
				_ = ps.Close()
				return
			case msg, ok := <-ch:
				if !ok {
					break loop
				}
				if rid, has := strings.CutPrefix(msg.Channel, channelRunCancel); has && strings.TrimSpace(rid) != "" {
					onRunID(strings.TrimSpace(rid))
				}
			}
		}
		_ = ps.Close()
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// ListPush appends an item to a Redis list (used by the pre-warmed sandbox pool).
func (c *Client) ListPush(ctx context.Context, key, val string) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.RPush(ctx, key, val).Err()
}

// ListPop atomically pops the head item from a Redis list.
func (c *Client) ListPop(ctx context.Context, key string) (string, bool, error) {
	if c == nil || c.rdb == nil {
		return "", false, nil
	}
	v, err := c.rdb.LPop(ctx, key).Result()
	if errors.Is(err, goredis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

// ListLen returns the current length of a Redis list.
func (c *Client) ListLen(ctx context.Context, key string) (int64, error) {
	if c == nil || c.rdb == nil {
		return 0, nil
	}
	return c.rdb.LLen(ctx, key).Result()
}

// ListRange returns all current items in a Redis list.
func (c *Client) ListRange(ctx context.Context, key string) ([]string, error) {
	if c == nil || c.rdb == nil {
		return nil, nil
	}
	return c.rdb.LRange(ctx, key, 0, -1).Result()
}

// AppendRunStream appends a hot run event into a bounded Redis Stream for reconnect replay.
func (c *Client) AppendRunStream(ctx context.Context, runID string, seq int, payload []byte, ttl time.Duration) error {
	if c == nil || c.rdb == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	key := keyPrefixStream + strings.TrimSpace(runID)
	pipe := c.rdb.Pipeline()
	pipe.XAdd(ctx, &goredis.XAddArgs{
		Stream: key,
		MaxLen: 2048,
		Approx: true,
		Values: map[string]any{"seq": seq, "p": payload},
	})
	pipe.Expire(ctx, key, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

// ReadRunStream reads hot run event payloads from Redis Stream with seq > afterSeq.
func (c *Client) ReadRunStream(ctx context.Context, runID string, afterSeq, limit int) ([][]byte, error) {
	if c == nil || c.rdb == nil || strings.TrimSpace(runID) == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 2048 {
		limit = 2048
	}
	key := keyPrefixStream + strings.TrimSpace(runID)
	msgs, err := c.rdb.XRangeN(ctx, key, "-", "+", int64(limit)).Result()
	if err != nil {
		return nil, err
	}
	out := make([][]byte, 0, len(msgs))
	for _, m := range msgs {
		seq := 0
		switch v := m.Values["seq"].(type) {
		case string:
			seq, _ = strconv.Atoi(strings.TrimSpace(v))
		case int64:
			seq = int(v)
		case int:
			seq = v
		}
		if seq <= afterSeq {
			continue
		}
		switch p := m.Values["p"].(type) {
		case string:
			if p != "" {
				out = append(out, []byte(p))
			}
		case []byte:
			if len(p) > 0 {
				out = append(out, p)
			}
		}
	}
	return out, nil
}
