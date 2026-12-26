package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/gateway"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

func NewReqID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "req-" + hex.EncodeToString(b[:])
}

func defaultStr(v, fb string) string { return cmp.Or(strings.TrimSpace(v), fb) }
func isAlreadyExists(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "already exists")
}
func axResource(kind, ns, name string, spec map[string]any) map[string]any {
	return workspace.AXResource(kind, ns, name, spec)
}
func axProfile(img, cpu, mem string) map[string]any { return workspace.AXProfile(img, cpu, mem) }
func isSystemWorkspaceName(n string) bool           { return workspace.IsSystemName(n) }
func validateResourceLimits(cpu, mem string) error  { return workspace.ValidateResourceLimits(cpu, mem) }
func systemWorkspaceNameForResources(baseWS, cpu, mem string) string {
	return workspace.SystemNameForResources(baseWS, cpu, mem)
}
func templateWorkspaceSlug(id string) string { return workspace.TemplateSlug(id) }
func templateDefaultWorkspace(tpl domain.AgentTemplate) string {
	return workspace.TemplateDefaultName(tpl)
}
func isWorkspaceForTemplate(wsName, templateID string) bool {
	return workspace.IsForTemplate(wsName, templateID)
}
func shellDownloadCmd(u, dst string) string         { return workspace.ShellDownloadCmd(u, dst) }
func extractRulePorts(ruleMap map[string]any) []int { return gateway.ExtractRulePorts(ruleMap) }
func hmacHex32(key, msg string) string              { return gateway.HMACHex32(key, msg) }
func normalizeHostname(raw string) string           { return gateway.NormalizeHostname(raw) }
func resolveAuthHeader(mode, name, prefix string, normAuth bool) (string, string) {
	return gateway.ResolveAuthHeader(mode, name, prefix, normAuth)
}

func jsonStrIf(ok bool, v any) string {
	if !ok {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}
func trimNonEmptyStrings(in []string) (out []string) {
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
func dedupeTrimStrings(in []string) (out []string) {
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" && !seen[t] {
			seen[t], out = true, append(out, t)
		}
	}
	return out
}
func strVal(v any) string        { s, _ := v.(string); return s }
func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func strSlice(v any) []string {
	if ss, ok := v.([]string); ok {
		return slices.Clone(ss)
	}
	raw, _ := v.([]any)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func anyInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return max(int64(0), int64(n))
	case int64:
		return max(int64(0), n)
	case int:
		return max(int64(0), int64(n))
	}
	return 0
}
func mapObj(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if m == nil {
			return nil
		}
		m, _ = m[k].(map[string]any)
	}
	return m
}
func mapStr(m map[string]any, keys ...string) string {
	if len(keys) == 0 {
		return ""
	}
	return strVal(mapObj(m, keys[:len(keys)-1]...)[keys[len(keys)-1]])
}
func eachAXItem(resp map[string]any, field string, fn func(m map[string]any, name string)) {
	items, _ := resp[field].([]any)
	for _, item := range items {
		if m := asMap(item); m != nil {
			fn(m, mapStr(m, "metadata", "name"))
		}
	}
}
func mergeUnique(a, b []string) []string { return dedupeTrimStrings(append(slices.Clone(a), b...)) }

func errWrap(s error, f string, a ...any) error {
	return fmt.Errorf("%w: "+f, append([]any{s}, a...)...)
}
func errInvalid(f string, a ...any) error        { return errWrap(errInv, f, a...) }
func errForbid(f string, a ...any) error         { return errWrap(errFbd, f, a...) }
func errNotFound(f string, a ...any) error       { return errWrap(errNF, f, a...) }
func errUnavail(f string, a ...any) error        { return errWrap(errUna, f, a...) }
func invalidIf(c bool, f string, a ...any) error { return rejectf(c, errInv, f, a...) }
func forbidIf(c bool, f string, a ...any) error  { return rejectf(c, errFbd, f, a...) }
func errUp(err error) error                      { return rejectf(err != nil, domain.ErrUpstream, "%v", err) }
func wrapUp[T any](v T, err error) (z T, _ error) {
	if err != nil {
		return z, errUp(err)
	}
	return v, nil
}
func rejectf(c bool, s error, f string, a ...any) error {
	if !c {
		return nil
	}
	return errWrap(s, f, a...)
}
func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
func pick[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}
func ptrOr[T any](p *T, def T) T {
	if p != nil {
		return *p
	}
	return def
}
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
func nonZeroTime(t, fb time.Time) time.Time { return pick(t.IsZero(), fb, t) }
func maxTime(a, b time.Time) time.Time      { return pick(b.After(a), b, a) }
func clipStr(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	end := n
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
func mapSetIf(m map[string]any, k string, ok bool, v any) {
	if ok {
		m[k] = v
	}
}
func appendIf[T any](s *[]T, ok bool, v T) {
	if ok {
		*s = append(*s, v)
	}
}
func (s *HubService) warnErr(msg string, err error, kv ...any) {
	if err != nil {
		s.log.Warn(msg, append(kv, "error", err)...)
	}
}
func (s *HubService) tenantScope(ctx context.Context, atespace, minRole string, needMeta bool) (string, error) {
	if needMeta && s.meta == nil {
		return "", errUnavail("PostgreSQL 未启用")
	}
	ns := s.activeTenantOf(ctx, atespace)
	if minRole == "" {
		return ns, nil
	}
	return ns, s.RequireTenantAccess(ctx, ns, minRole)
}
func (s *HubService) taskScope(ctx context.Context, atespace, taskName string, manage bool) (string, error) {
	ns := s.activeTenantOf(ctx, atespace)
	return ns, pick(manage, s.requireTaskManage, s.requireTaskAccess)(ctx, ns, taskName)
}
func withTenant[T any](ctx context.Context, s *HubService, ns, role string, needMeta bool, fn func(string) (T, error)) (z T, _ error) {
	if ns, err := s.tenantScope(ctx, ns, role, needMeta); err != nil {
		return z, err
	} else {
		return fn(ns)
	}
}
func withTask[T any](ctx context.Context, s *HubService, ns, task string, manage bool, fn func(string) (T, error)) (z T, _ error) {
	if ns, err := s.taskScope(ctx, ns, task, manage); err != nil {
		return z, err
	} else {
		return fn(ns)
	}
}
func withTimeout(parent context.Context, d time.Duration, fn func(context.Context)) {
	ctx, cancel := context.WithTimeout(parent, d)
	defer cancel()
	fn(ctx)
}
func (s *HubService) requireAdminMeta(ctx context.Context, msg string) error {
	return firstErr(s.requireMeta(""), forbidIf(!domain.IsAdmin(ctx), "%s", defaultStr(msg, "需要平台管理员权限")))
}
func (s *HubService) putScopedSecret(ctx context.Context, tenantScope, name, key, val string) error {
	if s.secrets == nil {
		return errUnavail("secret store unavailable")
	}
	if sm, ok := s.secrets.(scopedSecretManager); ok {
		return errUp(sm.UpsertScopedCredentialSecret(ctx, "default", name, key, val, tenantScope))
	}
	return errUp(s.secrets.UpsertCredentialSecret(ctx, "default", name, key, val))
}
func (s *HubService) ensureSecretScopeLabel(ctx context.Context, name, tenantScope string) error {
	sm, ok := s.secrets.(scopedSecretManager)
	if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(tenantScope) == "" {
		return nil
	}
	err := sm.EnsureCredentialSecretLabel(ctx, "default", strings.TrimSpace(name), tenantScope)
	if err != nil {
		s.warnErr("sync credential secret scope label failed", err, "secret", name, "scope", tenantScope)
		return errForbid("无权绑定凭证 Secret %q：%v", name, err)
	}
	return nil
}
func (s *HubService) ensureTenantCredentialPolicy(ctx context.Context, atespace string) {
	sm, ok := s.secrets.(scopedSecretManager)
	ns := strings.TrimSpace(atespace)
	if !ok || ns == "" {
		return
	}
	s.warnErr("sync k8s-credential-provider namespace policy failed", sm.EnsureTenantCredentialPolicy(ctx, ns, []string{"ax-system", "default"}), "atespace", ns)
}

// SyncTenantCredentialPolicies idempotently reconciles scope labels on default/model secrets and
// ensures every existing tenant atespace is authorized in k8s-credential-provider-namespace-policy.
func (s *HubService) SyncTenantCredentialPolicies(ctx context.Context) {
	if _, ok := s.secrets.(scopedSecretManager); !ok {
		return
	}
	if defSec := strings.TrimSpace(s.cfg.DefaultSecret); defSec != "" {
		_ = s.ensureSecretScopeLabel(ctx, defSec, "shared")
	}
	s.ensureTenantCredentialPolicy(ctx, defaultStr(s.cfg.DefaultAtespace, "default"))
	if s.meta == nil {
		return
	}
	if tenants, err := s.meta.ListTenants(ctx); err == nil {
		for _, tn := range tenants {
			s.ensureTenantCredentialPolicy(ctx, tn.Slug)
		}
	}
	if models, err := s.meta.ListModelConfigs(ctx); err == nil {
		for _, m := range models {
			if strings.TrimSpace(m.SecretName) == "" {
				continue
			}
			scope := pick(m.IsShared || strings.TrimSpace(m.TenantID) == "", "shared", m.TenantID)
			_ = s.ensureSecretScopeLabel(ctx, m.SecretName, scope)
		}
	}
}

func (s *HubService) EnsureCoreDNSEgressZone(ctx context.Context) {
	ensurer, ok := s.secrets.(coreDNSZoneEnsurer)
	if !ok || ensurer == nil {
		return
	}
	zone := s.EgressAliasDomain()
	s.warnErr("sync CoreDNS egress alias zone failed", ensurer.EnsureCoreDNSEgressZone(ctx, zone), "zone", zone)
}
func mustGet[T any](ctx context.Context, id string, get func(context.Context, string) (*T, error), notFoundMsg string) (*T, error) {
	if item, err := get(ctx, strings.TrimSpace(id)); err != nil {
		return nil, errUp(err)
	} else if item == nil {
		return nil, errNotFound("%s", notFoundMsg)
	} else {
		return item, nil
	}
}
func deleteChecked(deleted bool, err error, notFoundMsg string, after func()) error {
	if err = firstErr(errUp(err), rejectf(!deleted, errNF, "%s", notFoundMsg)); err == nil && after != nil {
		after()
	}
	return err
}
func deleteOwned[T any](ctx context.Context, s *HubService, id, notFoundMsg, forbidMsg string, get func(context.Context, string) (*T, error), canEdit func(context.Context, T) bool, del func(context.Context, string) (bool, error), checkDeleted bool, after func()) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if item, err := mustGet(ctx, id, get, notFoundMsg); err != nil {
		return err
	} else if canEdit != nil && !canEdit(ctx, *item) {
		return errForbid("%s", forbidMsg)
	}
	deleted, err := del(ctx, id)
	return deleteChecked(!checkDeleted || deleted, err, notFoundMsg, after)
}
func prepareUpsert[T any](ctx context.Context, rawID, prefix string, randBytes int, get func(context.Context, string) (*T, error), canEdit func(context.Context, T) bool, forbidMsg string) (string, *T, error) {
	if id := strings.TrimSpace(rawID); id != "" {
		ex, _ := get(ctx, id)
		return id, ex, forbidIf(ex != nil && canEdit != nil && !canEdit(ctx, *ex), "%s", forbidMsg)
	}
	h, _ := randomHexBytes(randBytes)
	return prefix + h, nil, nil
}
func saveAndReload[T any](ctx context.Context, id string, item T, upsert func(context.Context, T) error, get func(context.Context, string) (*T, error), after func()) (z T, _ error) {
	if err := upsert(ctx, item); err != nil {
		return z, errUp(err)
	}
	if after != nil {
		after()
	}
	saved, _ := get(ctx, id)
	return ptrOr(saved, item), nil
}
func preserveOwner(ctx context.Context, prevID, prevName string) (string, string) {
	if prevID != "" {
		return prevID, prevName
	}
	return domain.OwnerFromContext(ctx)
}

func generateUniqueSlugID(primary, fallback, prefix string, exists func(string) bool) string {
	tail := strings.TrimSpace(primary)
	if idx := strings.LastIndex(tail, "/"); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	base := defaultStr(sanitizeSlugOptional(tail, 34), defaultStr(sanitizeSlugOptional(primary, 34), sanitizeSlugOptional(fallback, 34)))
	base = strings.Trim(base, "-")
	if !templateIDRegexp.MatchString(base) {
		h, _ := randomHexBytes(4)
		base = prefix + "-" + h
	}
	if exists == nil || !exists(base) {
		return base
	}
	short := strings.TrimRight(clipStr(base, 36), "-")
	if len(short) == 0 {
		short = prefix
	}
	for range 8 {
		h, _ := randomHexBytes(2)
		cand := short + "-" + h
		if templateIDRegexp.MatchString(cand) && !exists(cand) {
			return cand
		}
	}
	h, _ := randomHexBytes(4)
	return prefix + "-" + h
}
