package runtime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	EmitFunc func(ev protocol.BridgeEvent)
	Runner   interface {
		Name() string
		HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit EmitFunc) error
	}
	sessionLockEntry struct {
		mu   sync.Mutex
		refs int
	}
	SessionLockMap struct {
		mu    sync.Mutex
		locks map[string]*sessionLockEntry
	}
	LimitedBuffer struct {
		mu       sync.Mutex
		buf      bytes.Buffer
		maxBytes int
	}
	ctxKey        int
	CollabContext struct {
		CallerAgentID, CallerAgentName, TeamID, SwarmID, SwarmMember string
		CallDepth                                                    int
	}
	SessionTurnConfig struct {
		Memories            []protocol.BridgeRuntimeMemory
		Env                 map[string]string
		Skills              []protocol.BridgeRuntimeSkill
		MCPServers          []protocol.BridgeRuntimeMCPServer
		SystemPrompt        string
		SystemPromptMode    string
		CollabEnabled       *bool
		CollabAllowedAgents []string
		MaxSteps            int
	}
)

const keyTrace, keyParentRun, keyCollab, keyProfile, keyApprovalBroker, keySessionTurnConfig ctxKey = 1, 2, 3, 4, 5, 6

func If[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}

func WithLock(mu sync.Locker, fn func()) { mu.Lock(); defer mu.Unlock(); fn() }

func ctxGet[T any](ctx context.Context, k ctxKey) (z T) {
	if ctx != nil {
		z, _ = ctx.Value(k).(T)
	}
	return z
}

func WithTraceContext(ctx context.Context, traceID, parentRunID string) context.Context {
	if t := strings.TrimSpace(traceID); t != "" {
		ctx = context.WithValue(ctx, keyTrace, t)
	}
	if p := strings.TrimSpace(parentRunID); p != "" {
		ctx = context.WithValue(ctx, keyParentRun, p)
	}
	return ctx
}

func TraceIDFrom(ctx context.Context) string { return strings.TrimSpace(ctxGet[string](ctx, keyTrace)) }

func ParentRunIDFrom(ctx context.Context) string {
	return strings.TrimSpace(ctxGet[string](ctx, keyParentRun))
}

func CollabFrom(ctx context.Context) CollabContext { return ctxGet[CollabContext](ctx, keyCollab) }

func RuntimeProfileFrom(ctx context.Context) *protocol.BridgeRuntimeProfile {
	return ctxGet[*protocol.BridgeRuntimeProfile](ctx, keyProfile)
}

func WithCollabContext(ctx context.Context, id, name, team string, depth int) context.Context {
	cur := CollabFrom(ctx)
	cur.CallerAgentID, cur.CallerAgentName, cur.TeamID, cur.CallDepth = strings.TrimSpace(id), strings.TrimSpace(name), strings.TrimSpace(team), depth
	return context.WithValue(ctx, keyCollab, cur)
}

func WithSwarmContext(ctx context.Context, swarmID, member string) context.Context {
	if strings.TrimSpace(swarmID) == "" && strings.TrimSpace(member) == "" {
		return ctx
	}
	cur := CollabFrom(ctx)
	cur.SwarmID, cur.SwarmMember = strings.TrimSpace(swarmID), strings.TrimSpace(member)
	return context.WithValue(ctx, keyCollab, cur)
}

func WithRuntimeProfile(ctx context.Context, prof *protocol.BridgeRuntimeProfile) context.Context {
	if prof != nil {
		return context.WithValue(ctx, keyProfile, prof)
	}
	return ctx
}

func WithSessionTurnConfig(ctx context.Context, cfg SessionTurnConfig) context.Context {
	if len(cfg.Memories) == 0 && len(cfg.Env) == 0 && len(cfg.Skills) == 0 && len(cfg.MCPServers) == 0 && strings.TrimSpace(cfg.SystemPrompt) == "" && cfg.CollabEnabled == nil && len(cfg.CollabAllowedAgents) == 0 && cfg.MaxSteps <= 0 {
		return ctx
	}
	return context.WithValue(ctx, keySessionTurnConfig, cfg)
}

func SessionTurnConfigFrom(ctx context.Context) SessionTurnConfig {
	return ctxGet[SessionTurnConfig](ctx, keySessionTurnConfig)
}

func NormalizeSessionKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "default" || strings.Trim(s, ". /\\") == "" {
		return "default"
	}
	cleaned := strings.Trim(strings.Map(func(r rune) rune {
		return If((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.', r, '_')
	}, s), ".")
	if cleaned == s && len(cleaned) <= 64 {
		return cmp.Or(cleaned, "default")
	}
	sum := sha256.Sum256([]byte(s))
	suf, pfx := fmt.Sprintf("-%x", sum[:4]), strings.Trim(cleaned, "._-")
	return cmp.Or(strings.TrimRight(pfx[:min(len(pfx), 64-len(suf))], "._-"), "s") + suf
}

func (m *SessionLockMap) Lock(key string) func() {
	var entry *sessionLockEntry
	WithLock(&m.mu, func() {
		if key = cmp.Or(key, "default"); m.locks == nil {
			m.locks = map[string]*sessionLockEntry{}
		}
		if entry = m.locks[key]; entry == nil {
			entry = &sessionLockEntry{}
			m.locks[key] = entry
		}
		entry.refs++
	})
	entry.mu.Lock()
	var once sync.Once
	return func() {
		once.Do(func() {
			entry.mu.Unlock()
			WithLock(&m.mu, func() {
				entry.refs--
				if entry.refs <= 0 && m.locks[key] == entry {
					delete(m.locks, key)
				}
			})
		})
	}
}

func (m *SessionLockMap) Len() int {
	m.mu.Lock()
	n := len(m.locks)
	m.mu.Unlock()
	return n
}

func EffectiveBaseURL(baseURL, apiProtocol string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return If(apiProtocol == "anthropic-messages", strings.TrimSuffix(strings.TrimSuffix(u, "/messages"), "/v1"), u)
}

func NewLimitedBuffer(maxBytes int) *LimitedBuffer {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	return &LimitedBuffer{maxBytes: maxBytes}
}

func (b *LimitedBuffer) Write(p []byte) (int, error) {
	WithLock(&b.mu, func() {
		if rem := b.maxBytes - b.buf.Len(); rem > 0 {
			_, _ = b.buf.Write(p[:min(len(p), rem)])
		}
	})
	return len(p), nil
}

func (b *LimitedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buf.String() }

func TruncateToolText(s string, maxBytes int) string {
	return If(maxBytes <= 0 || len(s) <= maxBytes, s, s[:min(len(s), max(0, maxBytes))]+"\n... [output truncated]")
}
