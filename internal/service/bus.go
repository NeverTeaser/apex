package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	haKindBridgeOnline  = "bridge_online"
	haKindBridgeOffline = "bridge_offline"
	haKindBridgeSyncReq = "bridge_sync_req"
	haKindDownlink      = "downlink"
	haKindRunEvent      = "run_event"
	haKindRunEventRef   = "run_event_ref"
	haKindRunTerminal   = "run_terminal"

	haMaxInlinePayloadBytes = 6500
	haRemoteBridgeTTL       = 45 * time.Second
)

// ClusterEnvelope is the compact JSON message broadcast over the multi-replica HA bus.
type ClusterEnvelope struct {
	Kind      string                    `json:"k"`
	Origin    string                    `json:"o"`
	Atespace  string                    `json:"ns,omitempty"`
	Task      string                    `json:"t,omitempty"`
	Runner    string                    `json:"rn,omitempty"`
	RunID     string                    `json:"r,omitempty"`
	Seq       int                       `json:"s,omitempty"`
	Status    string                    `json:"st,omitempty"`
	Timestamp time.Time                 `json:"ts,omitempty"`
	Event     *protocol.BridgeEvent     `json:"ev,omitempty"`
	Downlink  *protocol.DownlinkMessage `json:"dl,omitempty"`
}

// ClusterBusStatus summarizes the runtime health of the multi-replica HA event bus.
type ClusterBusStatus struct {
	Mode       string `json:"mode"`
	Enabled    bool   `json:"enabled"`
	Ready      bool   `json:"ready"`
	InstanceID string `json:"instance_id,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Reconnects int64  `json:"reconnects,omitempty"`
	LastError  string `json:"last_error,omitempty"`
}

// ClusterBus abstracts cross-replica pub/sub (e.g. PostgreSQL LISTEN/NOTIFY).
// Single-replica deployments leave bus == nil for zero fast-path overhead.
type ClusterBus interface {
	InstanceID() string
	Publish(ctx context.Context, env ClusterEnvelope) error
	Start(ctx context.Context, onMessage func(ClusterEnvelope)) error
}

// ClusterBusVerifier is optionally implemented by ClusterBus backends that validate
// session-level pub/sub connectivity (e.g. PG LISTEN/NOTIFY) before traffic starts.
type ClusterBusVerifier interface {
	Verify(ctx context.Context) error
}

// ClusterBusReporter is optionally implemented by ClusterBus backends exposing live readiness.
type ClusterBusReporter interface {
	Status() ClusterBusStatus
}

// ClusterBusPayloadLimit is optionally implemented by ClusterBus backends that allow payloads larger than PG NOTIFY's 8KB limit (e.g. Redis).
type ClusterBusPayloadLimit interface {
	MaxPayloadBytes() int
}

// ClusterBusReconnectHook is optionally implemented to re-sync bridge presence on reconnect.
type ClusterBusReconnectHook interface {
	SetOnConnected(fn func())
}

type remoteBridgeState struct {
	Runner     string
	InstanceID string
	LastSeen   time.Time
}

type runEventLoader func(ctx context.Context, runID string, seq int) (*domain.RunEventRecord, error)

// WithClusterBus enables multi-replica HA synchronization on this SessionHub.
func (h *SessionHub) WithClusterBus(bus ClusterBus, loader runEventLoader) {
	h.mu.Lock()
	h.bus = bus
	h.eventLoader = loader
	if h.remoteBridges == nil {
		h.remoteBridges = map[string]remoteBridgeState{}
	}
	h.mu.Unlock()
}

// ClusterBusStatus reports the current HA bus mode, attachment, and live readiness.
func (h *SessionHub) ClusterBusStatus(configuredMode string) ClusterBusStatus {
	mode := cmp.Or(configuredMode, "local")
	var bus ClusterBus
	if h != nil {
		bus = h.clusterBus()
	}
	if bus == nil {
		return ClusterBusStatus{
			Mode:    mode,
			Enabled: false,
			Ready:   mode == "local",
		}
	}
	if rep, ok := bus.(ClusterBusReporter); ok {
		st := rep.Status()
		st.Mode = cmp.Or(st.Mode, mode)
		st.Enabled = true
		st.InstanceID = cmp.Or(st.InstanceID, bus.InstanceID())
		return st
	}
	return ClusterBusStatus{
		Mode:       mode,
		Enabled:    true,
		Ready:      true,
		InstanceID: bus.InstanceID(),
	}
}

// StartClusterSync runs the HA bus listener and periodic local bridge presence heartbeats.
func (h *SessionHub) StartClusterSync(ctx context.Context) {
	bus := h.clusterBus()
	if bus == nil {
		return
	}
	if hook, ok := bus.(ClusterBusReconnectHook); ok {
		hook.SetOnConnected(func() {
			h.broadcastLocalBridges()
			h.publishBus(ClusterEnvelope{Kind: haKindBridgeSyncReq})
		})
	}
	// Request immediate presence announcements from peer replicas on boot.
	h.publishBus(ClusterEnvelope{Kind: haKindBridgeSyncReq})

	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.broadcastLocalBridges()
				h.pruneStaleRemoteBridges()
			}
		}
	}()

	_ = bus.Start(ctx, h.handleClusterEnvelope)
}

func (h *SessionHub) clusterBus() ClusterBus {
	h.mu.RLock()
	bus := h.bus
	h.mu.RUnlock()
	return bus
}

func (h *SessionHub) publishBus(env ClusterEnvelope) {
	bus := h.clusterBus()
	if bus == nil {
		return
	}
	if env.Origin == "" {
		env.Origin = bus.InstanceID()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = bus.Publish(ctx, env)
}

func (h *SessionHub) broadcastLocalBridges() {
	h.mu.RLock()
	var list [][3]string
	for _, s := range h.bridges {
		list = append(list, [3]string{s.Atespace, s.Task, s.Runner})
	}
	h.mu.RUnlock()
	for _, b := range list {
		h.publishBus(ClusterEnvelope{Kind: haKindBridgeOnline, Atespace: b[0], Task: b[1], Runner: b[2]})
	}
}

func (h *SessionHub) pruneStaleRemoteBridges() {
	cutoff := time.Now().Add(-haRemoteBridgeTTL)
	h.mu.Lock()
	for k, rb := range h.remoteBridges {
		if rb.LastSeen.Before(cutoff) {
			delete(h.remoteBridges, k)
		}
	}
	h.mu.Unlock()
}

func (h *SessionHub) publishDownlinkViaBus(atespace, task string, msg protocol.DownlinkMessage) error {
	bus := h.clusterBus()
	if bus == nil {
		return fmt.Errorf("sandbox bridge for %s is offline", sessionKey(atespace, task))
	}
	env := ClusterEnvelope{
		Kind:     haKindDownlink,
		Origin:   bus.InstanceID(),
		Atespace: cmp.Or(atespace, "default"),
		Task:     task,
		Downlink: &msg,
	}
	maxBytes := 7500
	if lim, ok := bus.(ClusterBusPayloadLimit); ok && lim.MaxPayloadBytes() > 0 {
		maxBytes = lim.MaxPayloadBytes()
	}
	if raw, err := json.Marshal(env); err == nil && len(raw) > maxBytes {
		return fmt.Errorf("cross-replica downlink payload exceeds bus limit (%d > %d bytes)", len(raw), maxBytes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return bus.Publish(ctx, env)
}

// EmitRunEvent publishes both live bridge events and persisted RunEventRecords locally,
// and emits a single HA bus message (falling back to a compact DB pointer for >6.5KB events).
func (h *SessionHub) EmitRunEvent(ev protocol.BridgeEvent, seq int, ts time.Time) {
	h.publishEventLocal(ev)
	var rec *domain.RunEventRecord
	if ev.ReqID != "" && ev.Type != protocol.EventToolExecDone {
		r := domain.RunEventRecord{Seq: seq, RunID: ev.ReqID, EventType: ev.Type, Event: ev, CreatedAt: ts}
		rec = &r
		h.publishRunRecordLocal(r)
	}
	bus := h.clusterBus()
	if bus == nil {
		return
	}
	env := ClusterEnvelope{
		Kind:      haKindRunEvent,
		RunID:     ev.ReqID,
		Seq:       seq,
		Timestamp: ts,
		Event:     &ev,
	}
	inlineCap := haMaxInlinePayloadBytes
	if lim, ok := bus.(ClusterBusPayloadLimit); ok && lim.MaxPayloadBytes() > 0 {
		inlineCap = lim.MaxPayloadBytes()
	}
	if raw, err := json.Marshal(env); err == nil && len(raw) > inlineCap && rec != nil && seq > 0 {
		// Exceeds safe PG NOTIFY threshold; broadcast lightweight pointer so peer replicas reload from PG.
		env = ClusterEnvelope{
			Kind:      haKindRunEventRef,
			RunID:     ev.ReqID,
			Seq:       seq,
			Timestamp: ts,
		}
	}
	h.publishBus(env)
}

func (h *SessionHub) handleClusterEnvelope(env ClusterEnvelope) {
	bus := h.clusterBus()
	if bus != nil && env.Origin != "" && env.Origin == bus.InstanceID() {
		return
	}
	switch env.Kind {
	case haKindBridgeSyncReq:
		h.broadcastLocalBridges()

	case haKindBridgeOnline:
		key := sessionKey(env.Atespace, env.Task)
		h.mu.Lock()
		if h.remoteBridges == nil {
			h.remoteBridges = map[string]remoteBridgeState{}
		}
		h.remoteBridges[key] = remoteBridgeState{Runner: env.Runner, InstanceID: env.Origin, LastSeen: time.Now()}
		waiters := h.waiters[key]
		delete(h.waiters, key)
		h.mu.Unlock()
		for _, ch := range waiters {
			close(ch)
		}

	case haKindBridgeOffline:
		key := sessionKey(env.Atespace, env.Task)
		h.mu.Lock()
		if cur, ok := h.remoteBridges[key]; ok && (env.Origin == "" || cur.InstanceID == env.Origin) {
			delete(h.remoteBridges, key)
		}
		h.mu.Unlock()

	case haKindDownlink:
		if env.Downlink == nil {
			return
		}
		// Only the replica holding the local bridge delivers the downlink.
		_ = h.dispatchLocal(env.Atespace, env.Task, *env.Downlink)

	case haKindRunEvent:
		if env.Event == nil {
			return
		}
		ev := *env.Event
		h.publishEventLocal(ev)
		if ev.ReqID != "" && ev.Type != protocol.EventToolExecDone {
			h.publishRunRecordLocal(domain.RunEventRecord{
				Seq:       env.Seq,
				RunID:     ev.ReqID,
				EventType: ev.Type,
				Event:     ev,
				CreatedAt: nonZeroTime(env.Timestamp, time.Now().UTC()),
			})
		}

	case haKindRunEventRef:
		if env.RunID == "" || env.Seq <= 0 {
			return
		}
		h.mu.RLock()
		loader := h.eventLoader
		h.mu.RUnlock()
		if loader == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		rec, err := loader(ctx, env.RunID, env.Seq)
		cancel()
		if err != nil || rec == nil {
			return
		}
		h.publishEventLocal(rec.Event)
		h.publishRunRecordLocal(*rec)

	case haKindRunTerminal:
		if env.RunID != "" {
			h.markRunTerminalLocal(env.RunID, env.Status)
		}
	}
}
