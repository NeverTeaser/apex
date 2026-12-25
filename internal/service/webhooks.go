package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

var (
	defaultWebhookEvents = []string{domain.WebhookEventCompleted, domain.WebhookEventFailed, domain.WebhookEventCanceled}
	//nolint:misspell // accept both US and UK spellings as webhook event aliases
	webhookEventAliases = map[string]string{
		"completed": domain.WebhookEventCompleted, domain.WebhookEventCompleted: domain.WebhookEventCompleted,
		"failed": domain.WebhookEventFailed, domain.WebhookEventFailed: domain.WebhookEventFailed,
		"canceled": domain.WebhookEventCanceled, "cancelled": domain.WebhookEventCanceled, domain.WebhookEventCanceled: domain.WebhookEventCanceled,
		"approval": domain.WebhookEventApprovalRequested, domain.WebhookEventApprovalRequested: domain.WebhookEventApprovalRequested,
	}
	safeOutboundTransport      = newSafeOutboundTransport()
	noRedirectPolicy           = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defaultWebhookHTTPClient   = &http.Client{Timeout: 15 * time.Second, Transport: safeOutboundTransport, CheckRedirect: noRedirectPolicy}
	defaultDiscoveryHTTPClient = &http.Client{Timeout: 20 * time.Second, Transport: safeOutboundTransport, CheckRedirect: noRedirectPolicy}
)

func SafeOutboundTransport() *http.Transport { return safeOutboundTransport }

func isLinkLocalOrMetadataHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "metadata.google.internal" || h == "metadata.goog" || h == "metadata" {
		return true
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
	}
	return false
}
func newSafeOutboundTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if isLinkLocalOrMetadataHost(host) {
			return nil, fmt.Errorf("outbound request to link-local/metadata host %q is blocked", host)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ipAddr := range ips {
			if ipAddr.IP.IsLinkLocalUnicast() || ipAddr.IP.IsLinkLocalMulticast() {
				return nil, fmt.Errorf("outbound request to link-local address %s is blocked", ipAddr.IP)
			}
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %q", host)
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
	return tr
}

type (
	webhookTarget struct {
		TenantID, WebhookID, RunID, TaskName, URL, Secret string
		Headers                                           map[string]string
	}
	webhookDeliveryGetter interface {
		GetWebhookDelivery(ctx context.Context, id string) (*domain.WebhookDelivery, error)
	}
	webhookOutboxStore interface {
		EnqueueWebhookOutbox(ctx context.Context, item domain.WebhookOutboxItem) error
		RecoverStaleWebhookOutbox(ctx context.Context, staleBefore time.Time) (int64, error)
		ClaimDueWebhookOutbox(ctx context.Context, limit int) ([]domain.WebhookOutboxItem, error)
		CompleteWebhookOutbox(ctx context.Context, id, status, lastErr string) error
		RescheduleWebhookOutbox(ctx context.Context, id, lastErr string, nextAttempt time.Time) error
	}
)

func ValidateCallbackURL(raw string) (string, error) {
	if u := strings.TrimSpace(raw); u == "" {
		return "", nil
	} else if p, err := url.Parse(u); err != nil || p.Host == "" || (p.Scheme != "http" && p.Scheme != "https") {
		return "", errInvalid("callback_url 必须是以 http:// 或 https:// 开头的有效地址")
	} else if isLinkLocalOrMetadataHost(p.Hostname()) {
		return "", errInvalid("禁止访问云元数据或链路本地地址 %q", p.Hostname())
	} else {
		return u, nil
	}
}
func SignWebhookPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
func normalizeWebhookEvents(events []string) []string {
	seen, out := map[string]bool{}, make([]string, 0, len(events))
	for _, ev := range events {
		if norm := webhookEventAliases[strings.ToLower(strings.TrimSpace(ev))]; norm != "" && !seen[norm] {
			seen[norm], out = true, append(out, norm)
		}
	}
	return pick(len(out) == 0, slices.Clone(defaultWebhookEvents), out)
}
func (s *HubService) ListWebhooks(ctx context.Context, atespace string) ([]domain.Webhook, error) {
	if s.meta == nil {
		return []domain.Webhook{}, nil
	}
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.Webhook, error) { return wrapUp(s.meta.ListWebhooks(ctx, ns)) })
}
func (s *HubService) UpsertWebhook(ctx context.Context, atespace string, req domain.UpsertWebhookRequest) (domain.Webhook, error) {
	name := strings.TrimSpace(req.Name)
	cleanURL, urlErr := ValidateCallbackURL(req.URL)
	if err := firstErr(s.requireMeta("PostgreSQL 未启用，无法保存回调配置"), invalidIf(name == "", "回调名称不能为空"), urlErr, invalidIf(cleanURL == "", "回调地址不能为空")); err != nil {
		return domain.Webhook{}, err
	}
	return withTenant(ctx, s, defaultStr(req.TenantID, atespace), "developer", false, func(ns string) (domain.Webhook, error) {
		id := defaultStr(req.ID, "wh-"+strings.TrimPrefix(NewReqID(), "req-"))
		var existing *domain.Webhook
		if strings.TrimSpace(req.ID) != "" {
			var err error
			if existing, err = wrapUp(s.meta.GetWebhook(ctx, id)); err != nil {
				return domain.Webhook{}, err
			} else if existing != nil && !strings.EqualFold(existing.TenantID, ns) {
				return domain.Webhook{}, errForbid("无权修改其他租户的回调配置")
			}
		}
		prev := ptrOr(existing, domain.Webhook{})
		secret, cleanHeaders := strings.TrimSpace(ptrOr(req.Secret, prev.Secret)), map[string]string{}
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		for k, v := range req.Headers {
			if k = strings.TrimSpace(k); k != "" {
				cleanHeaders[k] = strings.TrimSpace(v)
			}
		}
		now := time.Now().UTC()
		w := domain.Webhook{ID: id, TenantID: ns, Name: name, TaskName: defaultStr(req.TaskName, "*"), URL: cleanURL, Secret: secret, HasSecret: secret != "", Events: normalizeWebhookEvents(req.Events), Headers: cleanHeaders, Enabled: ptrOr(req.Enabled, existing == nil || prev.Enabled), OwnerID: ownerID, OwnerUsername: ownerUsername, CreatedAt: pick(existing != nil, prev.CreatedAt, now), UpdatedAt: now}
		if err := s.meta.UpsertWebhook(ctx, w); err != nil {
			return domain.Webhook{}, errUp(err)
		}
		s.RecordAudit(ctx, ns, "webhook.upsert", "webhook", w.ID, "ok", map[string]any{"name": w.Name, "url": w.URL})
		return w, nil
	})
}
func (s *HubService) lookupWebhookForManage(ctx context.Context, id string) (*domain.Webhook, error) {
	if err := s.requireMeta(""); err != nil {
		return nil, err
	} else if w, err := mustGet(ctx, id, s.meta.GetWebhook, "回调配置不存在"); err != nil {
		return nil, err
	} else if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(w.TenantID, activeNS) {
		return nil, errForbid("无权在当前租户空间操作该回调配置")
	} else {
		return w, s.RequireTenantAccess(ctx, w.TenantID, "developer")
	}
}
func (s *HubService) DeleteWebhook(ctx context.Context, id string) error {
	if w, err := s.lookupWebhookForManage(ctx, id); err != nil {
		return err
	} else if _, err := s.meta.DeleteWebhook(ctx, w.ID); err != nil {
		return err
	} else {
		s.RecordAudit(ctx, w.TenantID, "webhook.delete", "webhook", w.ID, "ok", map[string]any{"name": w.Name})
		return nil
	}
}
func (s *HubService) ListWebhookDeliveries(ctx context.Context, atespace, runID string, limit int) ([]domain.WebhookDelivery, error) {
	if s.meta == nil {
		return []domain.WebhookDelivery{}, nil
	}
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.WebhookDelivery, error) {
		items, err := wrapUp(s.meta.ListWebhookDeliveries(ctx, ns, strings.TrimSpace(runID), limit))
		if p, ok := domain.AuthPrincipalFrom(ctx); err == nil && ok && !domain.PrincipalAllowsAllAgents(p) {
			items = slices.DeleteFunc(items, func(it domain.WebhookDelivery) bool {
				return it.TaskName != "" && it.TaskName != "*" && !domain.PrincipalAllowsAgent(p, it.TaskName)
			})
		}
		return items, err
	})
}
func (s *HubService) TestWebhook(ctx context.Context, id string) (domain.WebhookDelivery, error) {
	w, err := s.lookupWebhookForManage(ctx, id)
	if err != nil {
		return domain.WebhookDelivery{}, err
	}
	return s.deliverWebhook(ctx, webhookTarget{TenantID: w.TenantID, WebhookID: w.ID, TaskName: w.TaskName, URL: w.URL, Secret: w.Secret, Headers: w.Headers}, domain.WebhookPayload{Event: domain.WebhookEventPing, Timestamp: time.Now().UTC().Format(time.RFC3339), Tenant: w.TenantID, Task: w.TaskName, Status: "ok", Content: s.BrandName() + " Webhook connectivity test ping."}, 1), nil
}

func (s *HubService) ReplayWebhookDelivery(ctx context.Context, deliveryID string) (domain.WebhookDelivery, error) {
	if err := s.requireMeta("PostgreSQL 未启用，无法重放 Webhook 投递"); err != nil {
		return domain.WebhookDelivery{}, err
	}
	dg, ok := s.meta.(webhookDeliveryGetter)
	if !ok {
		return domain.WebhookDelivery{}, errUnavail("当前存储不支持查询单条投递记录")
	}
	orig, err := mustGet(ctx, deliveryID, dg.GetWebhookDelivery, "投递记录不存在")
	if err != nil {
		return domain.WebhookDelivery{}, err
	}
	if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(orig.TenantID, activeNS) {
		return domain.WebhookDelivery{}, errForbid("无权在当前租户空间重放该投递记录")
	}
	if err := s.RequireTenantAccess(ctx, orig.TenantID, "developer"); err != nil {
		return domain.WebhookDelivery{}, err
	}
	cleanURL, err := ValidateCallbackURL(orig.URL)
	if err != nil || cleanURL == "" {
		return domain.WebhookDelivery{}, firstErr(err, errInvalid("投递记录缺少有效回调地址"))
	}
	tgt := webhookTarget{TenantID: orig.TenantID, WebhookID: orig.WebhookID, RunID: orig.RunID, TaskName: orig.TaskName, URL: cleanURL}
	if orig.WebhookID != "" {
		if w, werr := s.meta.GetWebhook(ctx, orig.WebhookID); werr == nil && w != nil && strings.EqualFold(w.TenantID, orig.TenantID) {
			tgt.Secret = w.Secret
			tgt.Headers = w.Headers
		}
	}
	var payload domain.WebhookPayload
	if len(orig.Payload) > 0 {
		_ = json.Unmarshal(orig.Payload, &payload)
	}
	if payload.Event == "" {
		payload = domain.WebhookPayload{Event: orig.Event, Timestamp: time.Now().UTC().Format(time.RFC3339), Tenant: orig.TenantID, Task: orig.TaskName, RunID: orig.RunID}
		if orig.RunID != "" {
			if run, rerr := s.meta.GetRun(ctx, orig.RunID); rerr == nil && run != nil {
				payload.Status, payload.Prompt, payload.Content, payload.Error, payload.Runner, payload.SessionID, payload.DurationMs = run.Status, run.Prompt, run.Content, run.ErrorMessage, run.Runner, run.SessionID, run.DurationMs
			}
		}
	}
	dlv := s.deliverWebhook(ctx, tgt, payload, 1)
	s.RecordAudit(ctx, orig.TenantID, "webhook.replay", "webhook_delivery", orig.ID, pick(dlv.Status == "succeeded", "ok", "failed"), map[string]any{"new_delivery_id": dlv.ID, "http_status": dlv.HTTPStatus})
	return dlv, nil
}
