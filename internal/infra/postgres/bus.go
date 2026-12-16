package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/NeverTeaser/apex/internal/service"
)

var pgIdentRegexp = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// ClusterBus implements service.ClusterBus over PostgreSQL LISTEN/NOTIFY
// so multiple Apex control-plane replicas share bridge presence, downlinks, and live run events.
type ClusterBus struct {
	store       *Store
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

func NewClusterBus(store *Store, channel string, logger *slog.Logger) (*ClusterBus, error) {
	if store == nil || store.dsn == "" {
		return nil, fmt.Errorf("postgres store with DSN is required for HA bus")
	}
	if channel == "" {
		channel = "apex_ha_bus"
	}
	if !pgIdentRegexp.MatchString(channel) {
		return nil, fmt.Errorf("invalid postgres LISTEN channel %q", channel)
	}
	if logger == nil {
		logger = slog.Default()
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return &ClusterBus{
		store:      store,
		channel:    channel,
		instanceID: "hub-" + hex.EncodeToString(b[:]),
		log:        logger,
	}, nil
}

func (b *ClusterBus) InstanceID() string { return b.instanceID }

// SetOnConnected registers a callback fired whenever LISTEN attaches (initial connect and reconnects).
func (b *ClusterBus) SetOnConnected(fn func()) {
	b.mu.Lock()
	b.onConnected = fn
	b.mu.Unlock()
}

// Status reports live connectivity, reconnect count, and last error for readiness checks and SystemInfo.
func (b *ClusterBus) Status() service.ClusterBusStatus {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return service.ClusterBusStatus{
		Mode:       "postgres",
		Enabled:    true,
		Ready:      b.connected,
		InstanceID: b.instanceID,
		Channel:    b.channel,
		Reconnects: b.reconnects,
		LastError:  b.lastErr,
	}
}

// Verify checks that PostgreSQL accepts a dedicated session connection supporting LISTEN/NOTIFY.
// Call this at startup so HA_MODE=postgres fails fast instead of silently degrading to local mode.
func (b *ClusterBus) Verify(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, b.store.dsn)
	if err != nil {
		b.setError(fmt.Errorf("pgx connect: %w", err))
		return fmt.Errorf("pgx connect: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = conn.Close(closeCtx)
		cancel()
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+b.channel); err != nil {
		b.setError(fmt.Errorf("LISTEN %s: %w", b.channel, err))
		return fmt.Errorf("LISTEN %s: %w", b.channel, err)
	}
	if _, err := conn.Exec(ctx, "UNLISTEN "+b.channel); err != nil {
		b.setError(fmt.Errorf("UNLISTEN %s: %w", b.channel, err))
		return fmt.Errorf("UNLISTEN %s: %w", b.channel, err)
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
	if len(raw) > 7800 {
		return fmt.Errorf("pg_notify payload too large (%d bytes)", len(raw))
	}
	_, err = b.store.db.ExecContext(ctx, `SELECT pg_notify($1, $2)`, b.channel, string(raw))
	return err
}

func (b *ClusterBus) Start(ctx context.Context, onMessage func(service.ClusterEnvelope)) error {
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := b.listenLoop(ctx, onMessage)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b.log.Warn("postgres HA bus disconnected; reconnecting", "channel", b.channel, "backoff", backoff, "error", err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, 5*time.Second)
	}
}

func (b *ClusterBus) listenLoop(ctx context.Context, onMessage func(service.ClusterEnvelope)) error {
	conn, err := pgx.Connect(ctx, b.store.dsn)
	if err != nil {
		b.setError(fmt.Errorf("pgx connect: %w", err))
		return fmt.Errorf("pgx connect: %w", err)
	}
	defer func() {
		b.mu.Lock()
		b.connected = false
		b.mu.Unlock()
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = conn.Close(closeCtx)
		cancel()
	}()

	if _, err := conn.Exec(ctx, "LISTEN "+b.channel); err != nil {
		b.setError(fmt.Errorf("LISTEN %s: %w", b.channel, err))
		return fmt.Errorf("LISTEN %s: %w", b.channel, err)
	}
	b.mu.Lock()
	if b.everStarted {
		b.reconnects++
	}
	b.everStarted = true
	b.connected = true
	b.lastErr = ""
	onConn := b.onConnected
	b.mu.Unlock()
	b.log.Info("postgres HA bus listening", "channel", b.channel, "instance_id", b.instanceID)
	if onConn != nil {
		go onConn()
	}

	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.setError(err)
			}
			return err
		}
		var env service.ClusterEnvelope
		if uerr := json.Unmarshal([]byte(n.Payload), &env); uerr != nil {
			b.log.Warn("ignore malformed HA bus notification", "error", uerr)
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
