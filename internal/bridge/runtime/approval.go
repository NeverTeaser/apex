package runtime

import (
	"context"
	"strings"
	"sync"
	"time"
)

type ApprovalDecision struct {
	Approved bool
	Reason   string
}

type ApprovalBroker struct {
	mu      sync.Mutex
	pending map[string]chan ApprovalDecision
}

func NewApprovalBroker() *ApprovalBroker {
	return &ApprovalBroker{pending: map[string]chan ApprovalDecision{}}
}

func WithApprovalBroker(ctx context.Context, b *ApprovalBroker) context.Context {
	if b != nil {
		return context.WithValue(ctx, keyApprovalBroker, b)
	}
	return ctx
}

func ApprovalBrokerFrom(ctx context.Context) *ApprovalBroker {
	return ctxGet[*ApprovalBroker](ctx, keyApprovalBroker)
}

func (b *ApprovalBroker) Request(ctx context.Context, approvalID string, timeout time.Duration, onRegister func()) (ApprovalDecision, error) {
	if b == nil {
		return ApprovalDecision{Approved: true}, nil
	}
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ch := make(chan ApprovalDecision, 1)
	b.mu.Lock()
	b.pending[approvalID] = ch
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, approvalID)
		b.mu.Unlock()
	}()
	if onRegister != nil {
		onRegister()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case dec := <-ch:
		return dec, nil
	case <-timer.C:
		return ApprovalDecision{Approved: false, Reason: "approval timed out"}, nil
	case <-ctx.Done():
		return ApprovalDecision{Approved: false, Reason: ctx.Err().Error()}, ctx.Err()
	}
}

func (b *ApprovalBroker) Resolve(approvalID string, dec ApprovalDecision) bool {
	if b == nil || approvalID == "" {
		return false
	}
	b.mu.Lock()
	ch := b.pending[approvalID]
	if ch != nil {
		delete(b.pending, approvalID)
	}
	b.mu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- dec:
		return true
	default:
		return false
	}
}

var (
	shellApprovalAliases = map[string]bool{
		"run_shell": true, "bash": true, "shell": true, "exec": true, "execute": true, "terminal": true,
	}
	canonicalToolAliases = map[string]string{
		"write": "write_file", "write_file": "write_file",
		"edit": "edit_file", "edit_file": "edit_file", "patch": "edit_file",
		"delete": "delete_file", "delete_file": "delete_file", "rm": "delete_file",
		"read": "read_file", "read_file": "read_file",
		"glob": "list_files", "list_files": "list_files",
		"grep": "grep", "search": "grep",
		"fetch": "web_fetch", "web_fetch": "web_fetch",
	}
	patternToACPKind = map[string]string{
		"run_shell": "execute", "bash": "execute", "shell": "execute", "exec": "execute", "execute": "execute", "terminal": "execute",
		"write": "edit", "write_file": "edit", "edit": "edit", "edit_file": "edit", "patch": "edit",
		"delete": "delete", "delete_file": "delete", "rm": "delete",
		"read": "read", "read_file": "read", "glob": "read", "list_files": "read",
		"grep": "search", "search": "search",
		"fetch": "fetch", "web_fetch": "fetch",
	}
)

// MatchApprovalPolicy evaluates whether a tool invocation matches any configured approval pattern
// across builtin-react and ACP runtimes (e.g. run_shell/bash <-> ACP kind "execute", write_file <-> "edit").
func MatchApprovalPolicy(patterns []string, toolName, toolKind string, isReadOnly bool) bool {
	if len(patterns) == 0 {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	kind := strings.ToLower(strings.TrimSpace(toolKind))
	nameCanon := canonicalToolAliases[name]
	isShellTarget := shellApprovalAliases[name] || shellApprovalAliases[kind]
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		if p == "*" {
			if !isReadOnly {
				return true
			}
			continue
		}
		if p == name || (kind != "" && p == kind) {
			return true
		}
		if prefix, ok := strings.CutSuffix(p, "*"); ok && (strings.HasPrefix(name, prefix) || (kind != "" && strings.HasPrefix(kind, prefix))) {
			return true
		}
		if isShellTarget && shellApprovalAliases[p] {
			return true
		}
		if nameCanon != "" && canonicalToolAliases[p] == nameCanon {
			return true
		}
		if kind != "" && patternToACPKind[p] == kind {
			return true
		}
	}
	return false
}
