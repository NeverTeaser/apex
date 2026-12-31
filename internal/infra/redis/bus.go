package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/service"
)

// ClusterBus implements service.ClusterBus over Redis Pub/Sub without PostgreSQL's 8KB payload cap.
type ClusterBus struct {
	client      *Client
	channel     string
	instanceID  string
	log         *slog.Logger
	mu          sync.RWMutex
	connected   bool
	everStarted bool
	reconnects  int64
	lastErr     string
	onConnected func()
}

func NewClusterBus(client *Client, channel string, logger *slog.Logger) (*ClusterBus, error) {
	if client == nil || client.Raw() == nil {
		return nil, fmt.Errorf("redis client is required for HA bus")
	}
	if channel == "" {
		channel = "apex:ha:bus"
	}
	if logger == nil {
		logger = slog.Default()
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return &ClusterBus{
		client:     client,
		channel:    channel,
		instanceID: "hub-" + hex.EncodeToString(b[:]),
		log:        logger,
	}, nil
}

func (b *ClusterBus) InstanceID() string { return b.instanceID }

func (b *ClusterBus) MaxPayloadBytes() int { return 4 << 20 }

func (b *ClusterBus) SetOnConnected(fn func()) {
	b.mu.Lock()
	b.onConnected = fn
	b.mu.Unlock()
}

func (b *ClusterBus) Status() service.ClusterBusStatus {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return service.ClusterBusStatus{
		Mode:       "redis",
		Enabled:    true,
		Ready:      b.connected,
		InstanceID: b.instanceID,
		Channel:    b.channel,
		Reconnects: b.reconnects,
		LastError:  b.lastErr,
	}
}

func (b *ClusterBus) Verify(ctx context.Context) error {
	if err := b.client.Ping(ctx); err != nil {
		b.setError(err)
		return fmt.Errorf("redis verify ping: %w", err)
	}
	ps := b.client.Raw().Subscribe(ctx, b.channel)
	_, err := ps.Receive(ctx)
	_ = ps.Close()
	if err != nil {
		b.setError(err)
		return fmt.Errorf("redis verify subscribe %s: %w", b.channel, err)
	}
	b.mu.Lock()
	b.lastErr = ""
	b.mu.Unlock()
	return nil
}

func (b *ClusterBus) setError(err error) {
	b.mu.Lock()
	b.connected = false
	if err != nil {
		b.lastErr = err.Error()
	}
	b.mu.Unlock()
}

func (b *ClusterBus) Publish(ctx context.Context, env service.ClusterEnvelope) error {
	if env.Origin == "" {
		env.Origin = b.instanceID
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return b.client.Raw().Publish(ctx, b.channel, raw).Err()
}

func (b *ClusterBus) Start(ctx context.Context, onMessage func(service.ClusterEnvelope)) error {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			b.setError(nil)
			return nil
		default:
		}
		err := b.listenOnce(ctx, onMessage)
		select {
		case <-ctx.Done():
			b.setError(nil)
			return nil
		default:
		}
		b.setError(err)
		b.log.Warn("redis HA bus disconnected; retrying", "channel", b.channel, "backoff", backoff, "error", err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if backoff < 15*time.Second {
			backoff *= 2
		}
	}
}

func (b *ClusterBus) listenOnce(ctx context.Context, onMessage func(service.ClusterEnvelope)) error {
	ps := b.client.Raw().Subscribe(ctx, b.channel)
	defer ps.Close()
	if _, err := ps.Receive(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	if b.everStarted {
		b.reconnects++
	}
	b.everStarted = true
	b.connected = true
	b.lastErr = ""
	cb := b.onConnected
	b.mu.Unlock()
	if cb != nil {
		go cb()
	}
	ch := ps.Channel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ch:
			if !ok {
				return fmt.Errorf("redis pubsub channel closed")
			}
			var env service.ClusterEnvelope
			if err := json.Unmarshal([]byte(msg.Payload), &env); err != nil {
				continue
			}
			if env.Origin == b.instanceID {
				continue
			}
			if onMessage != nil {
				onMessage(env)
			}
		}
	}
}
