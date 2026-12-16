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
		"glob": "list_files", "list_files": "list_files", "find_files": "list_files", "find": "list_files", "ls": "list_files", "list": "list_files",
		"grep": "grep", "grep_search": "grep", "search": "grep",
		"fetch": "web_fetch", "web_fetch": "web_fetch",
	}
	patternToACPKind = map[string]string{
		"run_shell": "execute", "bash": "execute", "shell": "execute", "exec": "execute", "execute": "execute", "terminal": "execute",
		"write": "edit", "write_file": "edit", "edit": "edit", "edit_file": "edit", "patch": "edit",
		"delete": "delete", "delete_file": "delete", "rm": "delete",
		"read": "read", "read_file": "read", "glob": "read", "list_files": "read", "find_files": "read", "find": "read", "ls": "read", "list": "read",
		"grep": "search", "grep_search": "search", "search": "search",
		"fetch": "fetch", "web_fetch": "fetch",
	}
)

type ToolPermissionAction string

const (
	ToolActionAllow ToolPermissionAction = "allow"
	ToolActionAsk   ToolPermissionAction = "ask"
	ToolActionDeny  ToolPermissionAction = "deny"
)

// NormalizeToolPermissionAction canonicalizes user-supplied action values (allow/ask/deny).
func NormalizeToolPermissionAction(raw string) (ToolPermissionAction, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "allow":
		return ToolActionAllow, true
	case "ask", "approve", "approval":
		return ToolActionAsk, true
	case "deny", "reject", "block":
		return ToolActionDeny, true
	default:
		return "", false
	}
}

// HasRestrictiveToolPolicy reports whether any rule can pause (ask) or reject (deny) a tool call.
func HasRestrictiveToolPolicy(perms map[string]string, approvalTools []string) bool {
	if len(approvalTools) > 0 {
		return true
	}
	for _, raw := range perms {
		if act, ok := NormalizeToolPermissionAction(raw); ok && (act == ToolActionAsk || act == ToolActionDeny) {
			return true
		}
	}
	return false
}

func actionRestrictiveness(a ToolPermissionAction) int {
	switch a {
	case ToolActionDeny:
		return 3
	case ToolActionAsk:
		return 2
	case ToolActionAllow:
		return 1
	default:
		return 0
	}
}

func isToolIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// extractBaseToolName extracts the leading tool identifier from ACP titles such as "write: /workspace/a.txt".
func extractBaseToolName(name string) string {
	if head, _, ok := strings.Cut(name, ":"); ok {
		head = strings.TrimSpace(head)
		if isToolIdent(head) {
			return head
		}
	}
	return name
}

func matchToolPatternTier(pattern, name, baseName, kind, nameCanon string, isShellTarget bool) int {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if p == "" {
		return 0
	}
	if p == "*" {
		return 1
	}
	patCanon := canonicalToolAliases[p]
	// Tier 4: exact tool name, extracted ACP base name, or canonical tool alias.
	if p == name || p == baseName {
		return 4
	}
	if isShellTarget && shellApprovalAliases[p] {
		return 4
	}
	if nameCanon != "" && patCanon == nameCanon {
		return 4
	}
	// Tier 3: ACP kind match (never cross-matches two distinct known canonical tools such as write_file vs edit_file).
	if kind != "" && p == kind {
		return 3
	}
	if kind != "" && patternToACPKind[p] == kind && (nameCanon == "" || patCanon == "" || patCanon == nameCanon) {
		return 3
	}
	// Tier 2: prefix wildcard such as "mcp_*".
	if prefix, ok := strings.CutSuffix(p, "*"); ok && (strings.HasPrefix(name, prefix) || strings.HasPrefix(baseName, prefix) || (kind != "" && strings.HasPrefix(kind, prefix))) {
		return 2
	}
	return 0
}

// EvaluateToolPolicy evaluates per-tool allow/ask/deny permissions combined with legacy approvalTools.
// Precedence: exact/alias (tier 4) > ACP kind (tier 3) > prefix wildcard (tier 2) > global wildcard "*" (tier 1);
// within the same specificity tier, deny > ask > allow. Unmatched tools default to allow.
func EvaluateToolPolicy(perms map[string]string, approvalTools []string, toolName, toolKind string, isReadOnly bool) ToolPermissionAction {
	if len(perms) == 0 && len(approvalTools) == 0 {
		return ToolActionAllow
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	baseName := extractBaseToolName(name)
	kind := strings.ToLower(strings.TrimSpace(toolKind))
	nameCanon := canonicalToolAliases[name]
	if nameCanon == "" {
		nameCanon = canonicalToolAliases[baseName]
	}
	isShellTarget := shellApprovalAliases[name] || shellApprovalAliases[baseName] || shellApprovalAliases[kind]

	bestTier := 0
	var bestAction ToolPermissionAction
	consider := func(pat string, act ToolPermissionAction) {
		tier := matchToolPatternTier(pat, name, baseName, kind, nameCanon, isShellTarget)
		if tier == 0 {
			return
		}
		if tier == 1 && act == ToolActionAsk && isReadOnly {
			return
		}
		if tier > bestTier || (tier == bestTier && actionRestrictiveness(act) > actionRestrictiveness(bestAction)) {
			bestTier = tier
			bestAction = act
		}
	}

	for _, pat := range approvalTools {
		consider(pat, ToolActionAsk)
	}
	for pat, rawAct := range perms {
		if act, ok := NormalizeToolPermissionAction(rawAct); ok {
			consider(pat, act)
		}
	}
	if bestTier == 0 {
		return ToolActionAllow
	}
	return bestAction
}

// MatchApprovalPolicy evaluates whether a tool invocation matches any configured approval pattern
// across builtin-react and ACP runtimes (e.g. run_shell/bash <-> ACP kind "execute", write_file <-> "edit").
func MatchApprovalPolicy(patterns []string, toolName, toolKind string, isReadOnly bool) bool {
	return EvaluateToolPolicy(nil, patterns, toolName, toolKind, isReadOnly) == ToolActionAsk
}
