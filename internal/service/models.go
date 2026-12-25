package service

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	ProtocolOpenAICompletions = "openai-completions"
	ProtocolAnthropicMessages = "anthropic-messages"
	ProtocolOpenAIResponses   = "openai-responses"
)

var apiProtocolMap = map[string]string{"": ProtocolOpenAICompletions, ProtocolOpenAICompletions: ProtocolOpenAICompletions, "openai": ProtocolOpenAICompletions, ProtocolAnthropicMessages: ProtocolAnthropicMessages, "anthropic": ProtocolAnthropicMessages, "messages": ProtocolAnthropicMessages, ProtocolOpenAIResponses: ProtocolOpenAIResponses, "responses": ProtocolOpenAIResponses}

var reasoningEffortMap = map[string]string{
	"":        "",
	"default": "",
	"off":     "none",
	"none":    "none",
	"minimal": "minimal",
	"low":     "low",
	"medium":  "medium",
	"high":    "high",
	"xhigh":   "xhigh",
}

// NormalizeReasoningEffort validates and canonicalizes a reasoning_effort value (blank allowed).
func NormalizeReasoningEffort(raw string) (string, error) {
	return normalizeReasoningEffort(raw)
}

func normalizeReasoningEffort(raw string) (string, error) {
	if mapped, ok := reasoningEffortMap[strings.ToLower(strings.TrimSpace(raw))]; ok {
		return mapped, nil
	}
	return "", errInvalid("不支持的思考强度 %q，支持 none / minimal / low / medium / high / xhigh", raw)
}

func normalizeAPIProtocol(p string) (string, error) {
	if p = strings.ToLower(strings.TrimSpace(p)); apiProtocolMap[p] != "" {
		return apiProtocolMap[p], nil
	}
	return "", errInvalid("不支持的模型协议 %q（支持 openai-completions / anthropic-messages / openai-responses）", p)
}
func (s *HubService) defaultModelConfigFallback() domain.ModelConfig {
	return domain.ModelConfig{ID: "default-openai", Name: s.cfg.DefaultModel, APIProtocol: ProtocolOpenAICompletions, BaseURL: s.cfg.DefaultAIBaseURL, ModelID: s.cfg.DefaultModel, GatewayName: s.DefaultGatewayName(), SecretName: s.cfg.DefaultSecret, HeaderName: "Authorization", HeaderPrefix: "Bearer ", ContextWindow: 131072, MaxTokens: 16384, Reasoning: true, IsDefault: true, IsShared: true}
}
func (s *HubService) EnsureDefaultModelConfig(ctx context.Context) {
	if s.meta == nil {
		return
	} else if list, err := s.meta.ListModelConfigs(ctx); err != nil || len(list) > 0 {
		s.warnErr("check model_configs failed", err)
		return
	}
	now, def := time.Now().UTC(), s.defaultModelConfigFallback()
	def.CreatedAt, def.UpdatedAt = now, now
	s.warnErr("seed default model_config failed", s.meta.UpsertModelConfig(ctx, def))
}
func (s *HubService) activeTenantOf(ctx context.Context, explicit string) string {
	return defaultStr(explicit, defaultStr(domain.ActiveTenantFrom(ctx), s.cfg.DefaultAtespace))
}
func preserveResourceTenant(isCreate bool, prevTenant, activeNS, defaultNS string) string {
	if isCreate {
		return activeNS
	}
	return defaultStr(prevTenant, defaultNS)
}
func (s *HubService) canEditModelConfig(ctx context.Context, m domain.ModelConfig) bool {
	resTenant := defaultStr(m.TenantID, s.cfg.DefaultAtespace)
	if !m.IsShared {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
			return false
		}
	}
	if domain.IsAdmin(ctx) {
		return true
	} else if m.IsShared {
		return false
	}
	return s.RequireTenantAccess(ctx, resTenant, "developer") == nil
}
func (s *HubService) ListModelConfigs(ctx context.Context) []domain.ModelConfig {
	if s.meta != nil {
		if list, err := s.meta.ListModelConfigs(ctx); err == nil {
			activeTenant := s.activeTenantOf(ctx, "")
			canCaller := s.RequireTenantAccess(ctx, activeTenant, "caller") == nil
			return slices.DeleteFunc(list, func(m domain.ModelConfig) bool {
				if m.IsShared {
					return false
				}
				resTenant := defaultStr(m.TenantID, s.cfg.DefaultAtespace)
				return !(strings.EqualFold(resTenant, activeTenant) && canCaller)
			})
		} else {
			s.log.Warn("list model_configs from postgres failed", "error", err)
		}
	}
	return []domain.ModelConfig{s.defaultModelConfigFallback()}
}
func (s *HubService) resolveModelConfigForTenant(ctx context.Context, atespace, id string) (*domain.ModelConfig, error) {
	ns := s.activeTenantOf(ctx, atespace)
	if err := s.RequireTenantAccess(ctx, ns, "caller"); err != nil {
		return nil, err
	}
	if id = strings.TrimSpace(id); id != "" {
		if s.meta != nil {
			if m, err := mustGet(ctx, id, s.meta.GetModelConfig, "模型配置不存在"); err != nil {
				return nil, err
			} else if !s.canBindTenantResource(ns, m.TenantID, m.IsShared) {
				return nil, errForbid("无权使用模型配置 %q", id)
			} else {
				return m, nil
			}
		}
		visible := s.ListModelConfigs(domain.WithActiveTenant(ctx, ns))
		if i := slices.IndexFunc(visible, func(m domain.ModelConfig) bool { return m.ID == id }); i >= 0 {
			return &visible[i], nil
		}
		return nil, errNotFound("模型配置 %q 不存在", id)
	}
	visible := s.ListModelConfigs(domain.WithActiveTenant(ctx, ns))
	ownerID, _ := domain.OwnerFromContext(ctx)
	var fallback *domain.ModelConfig
	for i := range visible {
		if visible[i].IsDefault {
			if ownerID != "" && visible[i].OwnerID == ownerID {
				return &visible[i], nil
			} else if fallback == nil {
				fallback = &visible[i]
			}
		}
	}
	return fallback, nil
}
func defaultAuthModeForProtocol(proto string) string {
	return pick(proto == ProtocolAnthropicMessages, "x-api-key", "bearer")
}

func (s *HubService) UpsertModelConfig(ctx context.Context, req domain.UpsertModelConfigRequest) (domain.ModelConfig, error) {
	id, baseURL, modelID := strings.TrimSpace(req.ID), strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"), strings.TrimSpace(req.ModelID)
	proto, perr := normalizeAPIProtocol(req.APIProtocol)
	if err := firstErr(s.requireMeta("PostgreSQL 未启用，无法保存模型配置"), invalidIf(id != "" && !templateIDRegexp.MatchString(id), "配置 ID 仅允许小写字母、数字和连字符，长度 2 到 41 位"), perr, invalidIf(baseURL == "" || (!strings.HasPrefix(strings.ToLower(baseURL), "http://") && !strings.HasPrefix(strings.ToLower(baseURL), "https://")), "base_url 必须是以 http:// 或 https:// 开头的完整地址"), invalidIf(modelID == "", "model_id 不能为空")); err != nil {
		return domain.ModelConfig{}, err
	}
	return withTenant(ctx, s, req.Atespace, "developer", false, func(atespace string) (domain.ModelConfig, error) {
		if id == "" {
			id = generateUniqueSlugID(modelID, req.Name, "model", func(cand string) bool {
				m, _ := s.meta.GetModelConfig(ctx, cand)
				return m != nil
			})
		}
		existing, _ := s.meta.GetModelConfig(ctx, id)
		if existing != nil {
			if !s.canEditModelConfig(ctx, *existing) {
				return domain.ModelConfig{}, errForbid("模型配置 %q 属于其他租户或平台全局共享配置，无权修改", id)
			}
			if !existing.IsShared && !strings.EqualFold(defaultStr(existing.TenantID, s.cfg.DefaultAtespace), atespace) {
				return domain.ModelConfig{}, errForbid("模型配置 %q 属于其他租户，请在所属租户空间下修改", id)
			}
		}
		prev := ptrOr(existing, domain.ModelConfig{})
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		isShared := domain.IsAdmin(ctx) && ptrOr(req.IsShared, existing == nil || prev.IsShared)
		tenantID := preserveResourceTenant(existing == nil, prev.TenantID, atespace, s.cfg.DefaultAtespace)
		var headerName, headerPrefix string
		if strings.TrimSpace(req.AuthHeaderMode) != "" || strings.TrimSpace(req.HeaderName) != "" {
			headerName, headerPrefix = resolveAuthHeader(req.AuthHeaderMode, req.HeaderName, req.HeaderPrefix, true)
		} else if existing != nil && strings.EqualFold(existing.APIProtocol, proto) && strings.TrimSpace(existing.HeaderName) != "" {
			headerName, headerPrefix = resolveAuthHeader("", existing.HeaderName, existing.HeaderPrefix, true)
		} else {
			headerName, headerPrefix = resolveAuthHeader(defaultAuthModeForProtocol(proto), "", "", true)
		}
		inputPrice, outputPrice, priceCurrency := ptrOr(req.InputPricePer1M, prev.InputPricePer1M), ptrOr(req.OutputPricePer1M, prev.OutputPricePer1M), defaultStr(strings.ToUpper(strings.TrimSpace(req.PriceCurrency)), defaultStr(prev.PriceCurrency, "CNY"))
		if err := firstErr(invalidIf(inputPrice < 0, "输入单价不能为负数"), invalidIf(outputPrice < 0, "输出单价不能为负数"), invalidIf(priceCurrency != "CNY" && priceCurrency != "USD", "价格币种仅支持 CNY 或 USD")); err != nil {
			return domain.ModelConfig{}, err
		}
		gwName, secretName := defaultStr(req.GatewayName, s.DefaultGatewayName()), strings.TrimSpace(req.SecretName)
		apiKey := strings.TrimSpace(req.APIKey)
		if secretName != "" && !domain.IsAdmin(ctx) {
			allowedExisting := prev.SecretName != "" && secretName == prev.SecretName && secretName != s.cfg.DefaultSecret
			allowedDefaultReadOnly := secretName == s.cfg.DefaultSecret && apiKey == ""
			if !allowedExisting && !allowedDefaultReadOnly {
				return domain.ModelConfig{}, errForbid("仅平台管理员可指定自定义凭证 Secret 名称")
			}
		}
		effectiveNS := defaultStr(tenantID, atespace)
		secretScope := pick(isShared, "shared", effectiveNS)
		if apiKey != "" {
			if secretName == "" || (secretName == s.cfg.DefaultSecret && !domain.IsAdmin(ctx)) {
				secretName = pick(tenantID != "", "model-"+sanitizeSlug(tenantID, 14)+"-"+sanitizeSlug(id, 24)+"-creds", "model-"+sanitizeSlug(id, 36)+"-creds")
			}
			if err := s.putScopedSecret(ctx, secretScope, secretName, "api-key", apiKey); err != nil {
				return domain.ModelConfig{}, err
			} else if host := normalizeHostname(baseURL); host == "" {
				return domain.ModelConfig{}, errInvalid("无法从 base_url %q 解析域名", baseURL)
			} else if err := s.upsertGatewayAuthRule(ctx, effectiveNS, gwName, host, headerName, headerPrefix, secretName, "api-key", strings.HasPrefix(strings.ToLower(baseURL), "http://")); err != nil {
				return domain.ModelConfig{}, err
			}
		} else {
			secretName = defaultStr(secretName, defaultStr(prev.SecretName, s.cfg.DefaultSecret))
			if secretName != "" {
				if err := s.ensureSecretScopeLabel(ctx, secretName, pick(secretName == s.cfg.DefaultSecret || isShared, "shared", secretScope)); err != nil {
					return domain.ModelConfig{}, err
				}
			}
		}
		s.ensureTenantCredentialPolicy(ctx, effectiveNS)
		var effort string
		if req.ReasoningEffort != nil {
			var eerr error
			effort, eerr = normalizeReasoningEffort(*req.ReasoningEffort)
			if eerr != nil {
				return domain.ModelConfig{}, eerr
			}
		} else {
			effort = prev.ReasoningEffort
		}
		now := time.Now().UTC()
		m := domain.ModelConfig{ID: id, Name: defaultStr(req.Name, modelID), APIProtocol: proto, BaseURL: baseURL, ModelID: modelID, GatewayName: gwName, SecretName: secretName, HeaderName: headerName, HeaderPrefix: headerPrefix, ContextWindow: pick(req.ContextWindow > 0, req.ContextWindow, pick(proto == ProtocolAnthropicMessages, 200000, 131072)), MaxTokens: pick(req.MaxTokens > 0, req.MaxTokens, 16384), Reasoning: ptrOr(req.Reasoning, true), ReasoningEffort: effort, WebSearch: ptrOr(req.WebSearch, prev.WebSearch), InputPricePer1M: inputPrice, OutputPricePer1M: outputPrice, PriceCurrency: priceCurrency, IsDefault: req.IsDefault, OwnerID: ownerID, OwnerUsername: ownerUsername, TenantID: tenantID, IsShared: isShared, CreatedAt: now, UpdatedAt: now}
		if err := s.meta.UpsertModelConfig(ctx, m); err != nil {
			return domain.ModelConfig{}, errUp(err)
		}
		return m, nil
	})
}
func (s *HubService) DeleteModelConfig(ctx context.Context, id string) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "模型配置不存在", "无权删除该模型配置", s.meta.GetModelConfig, s.canEditModelConfig, s.meta.DeleteModelConfig, true, nil)
}

var defaultModelTestHTTPClient = &http.Client{
	Timeout:       25 * time.Second,
	Transport:     safeOutboundTransport,
	CheckRedirect: noRedirectPolicy,
}

func sameURLOrigin(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea != nil || eb != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	if !strings.EqualFold(ua.Scheme, ub.Scheme) || !strings.EqualFold(ua.Hostname(), ub.Hostname()) {
		return false
	}
	portOf := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		if strings.EqualFold(u.Scheme, "http") {
			return "80"
		}
		return ""
	}
	return portOf(ua) == portOf(ub)
}

// TestModelConfig sends a minimal streaming probe to an existing or unsaved model configuration
// to verify connectivity, credentials, protocol compatibility, and response latency.
func (s *HubService) TestModelConfig(ctx context.Context, req domain.TestModelConfigRequest) (domain.TestModelConfigResult, error) {
	id := strings.TrimSpace(req.ID)
	inlineBaseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	inlineModelID := strings.TrimSpace(req.ModelID)
	inlineAPIKey := strings.TrimSpace(req.APIKey)
	hasInlineOverride := inlineBaseURL != "" || inlineModelID != "" || inlineAPIKey != "" ||
		strings.TrimSpace(req.APIProtocol) != "" || strings.TrimSpace(req.AuthHeaderMode) != "" ||
		strings.TrimSpace(req.HeaderName) != "" || strings.TrimSpace(req.HeaderPrefix) != "" ||
		strings.TrimSpace(req.ReasoningEffort) != ""

	ns := s.activeTenantOf(ctx, req.Atespace)
	var saved *domain.ModelConfig
	if !hasInlineOverride {
		if id == "" {
			return domain.TestModelConfigResult{}, errInvalid("请提供模型配置 ID 或填写 Base URL 和 Model ID")
		}
		m, err := s.resolveModelConfigForTenant(ctx, ns, id)
		if err != nil {
			return domain.TestModelConfigResult{}, err
		}
		saved = m
	} else {
		if err := s.RequireTenantAccess(ctx, ns, "developer"); err != nil {
			return domain.TestModelConfigResult{}, err
		}
		if id != "" {
			if m, err := s.resolveModelConfigForTenant(ctx, ns, id); err == nil && m != nil {
				saved = m
			}
		}
	}

	rawProto := strings.TrimSpace(req.APIProtocol)
	if rawProto == "" && saved != nil {
		rawProto = saved.APIProtocol
	}
	proto, err := normalizeAPIProtocol(rawProto)
	if err != nil {
		return domain.TestModelConfigResult{}, err
	}
	baseURL := inlineBaseURL
	if baseURL == "" && saved != nil {
		baseURL = strings.TrimRight(strings.TrimSpace(saved.BaseURL), "/")
	}
	if _, verr := ValidateCallbackURL(baseURL); verr != nil || baseURL == "" {
		return domain.TestModelConfigResult{}, errInvalid("base_url 必须是以 http:// 或 https:// 开头的合法地址且禁止访问元数据或链路本地地址")
	}
	modelID := inlineModelID
	if modelID == "" && saved != nil {
		modelID = strings.TrimSpace(saved.ModelID)
	}
	if modelID == "" {
		return domain.TestModelConfigResult{}, errInvalid("model_id 不能为空")
	}

	var headerName, headerPrefix string
	if strings.TrimSpace(req.AuthHeaderMode) != "" || strings.TrimSpace(req.HeaderName) != "" {
		headerName, headerPrefix = resolveAuthHeader(req.AuthHeaderMode, req.HeaderName, req.HeaderPrefix, true)
	} else if saved != nil && strings.EqualFold(saved.APIProtocol, proto) && strings.TrimSpace(saved.HeaderName) != "" {
		headerName, headerPrefix = resolveAuthHeader("", saved.HeaderName, saved.HeaderPrefix, true)
	} else {
		headerName, headerPrefix = resolveAuthHeader(defaultAuthModeForProtocol(proto), "", "", true)
	}
	// Only inherit server-side K8s credentials when the target origin matches the authorized saved model or default AI base URL.
	apiKey := inlineAPIKey
	if apiKey == "" && s.secrets != nil {
		var secName string
		switch {
		case !hasInlineOverride && saved != nil:
			secName = defaultStr(saved.SecretName, s.cfg.DefaultSecret)
		case saved != nil && s.canEditModelConfig(ctx, *saved) && sameURLOrigin(baseURL, saved.BaseURL):
			secName = defaultStr(saved.SecretName, s.cfg.DefaultSecret)
		case sameURLOrigin(baseURL, s.cfg.DefaultAIBaseURL):
			secName = s.cfg.DefaultSecret
		}
		if secName != "" {
			if v, gerr := s.secrets.GetCredentialSecret(ctx, "default", secName, "api-key"); gerr == nil {
				apiKey = strings.TrimSpace(v)
			}
		}
	}

	prompt := cmp.Or(strings.TrimSpace(req.Prompt), "Reply with OK only.")
	if len([]rune(prompt)) > 200 {
		prompt = string([]rune(prompt)[:200])
	}
	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	rawEffort := strings.TrimSpace(req.ReasoningEffort)
	if rawEffort == "" && saved != nil {
		rawEffort = saved.ReasoningEffort
	}
	effort, err := normalizeReasoningEffort(rawEffort)
	if err != nil {
		return domain.TestModelConfigResult{}, err
	}
	authMode := pick(strings.EqualFold(headerName, "x-api-key"), "x-api-key", "bearer")
	var usage runtime.TurnUsageAccumulator
	var firstTokenMs int64
	started := time.Now()
	msg, callErr := builtin.CallLLMStream(probeCtx, defaultModelTestHTTPClient, builtin.LLMStreamRequest{
		ReqID:            "mtest-" + strings.TrimPrefix(NewReqID(), "req-"),
		SessionID:        "model-test",
		Atespace:         s.activeTenantOf(ctx, req.Atespace),
		TaskName:         "model-test",
		RunnerName:       "builtin-react",
		Model:            modelID,
		AuthHeaderName:   headerName,
		AuthHeaderPrefix: headerPrefix,
		ModelCfg: bridgecfg.ModelConfig{
			BaseURL:         baseURL,
			APIKey:          apiKey,
			Model:           modelID,
			Protocol:        proto,
			AuthHeaderMode:  authMode,
			MaxTokens:       128,
			ReasoningEffort: effort,
		},
		Messages: []builtin.LLMMessage{{Role: "user", Content: prompt}},
	}, &usage, func(ev protocol.BridgeEvent) {
		if firstTokenMs == 0 && (ev.Type == protocol.EventDelta || ev.Type == protocol.EventThinking) && ev.Content != "" {
			firstTokenMs = max(int64(1), time.Since(started).Milliseconds())
		}
	})
	latencyMs := max(int64(1), time.Since(started).Milliseconds())
	res := domain.TestModelConfigResult{
		ModelID:      modelID,
		APIProtocol:  proto,
		BaseURL:      baseURL,
		LatencyMs:    latencyMs,
		FirstTokenMs: firstTokenMs,
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
	}
	if callErr != nil {
		res.OK = false
		res.Error = callErr.Error()
		return res, nil
	}
	reply := strings.TrimSpace(msg.Content)
	if reply == "" && strings.TrimSpace(msg.ReasoningContent) != "" {
		reply = strings.TrimSpace(msg.ReasoningContent)
	}
	if runes := []rune(reply); len(runes) > 240 {
		reply = string(runes[:240]) + "..."
	}
	res.OK = true
	res.Reply = reply
	return res, nil
}
