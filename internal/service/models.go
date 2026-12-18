package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	ProtocolOpenAICompletions = "openai-completions"
	ProtocolAnthropicMessages = "anthropic-messages"
	ProtocolOpenAIResponses   = "openai-responses"
)

var apiProtocolMap = map[string]string{"": ProtocolOpenAICompletions, ProtocolOpenAICompletions: ProtocolOpenAICompletions, "openai": ProtocolOpenAICompletions, ProtocolAnthropicMessages: ProtocolAnthropicMessages, "anthropic": ProtocolAnthropicMessages, "messages": ProtocolAnthropicMessages, ProtocolOpenAIResponses: ProtocolOpenAIResponses, "responses": ProtocolOpenAIResponses}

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
func (s *HubService) canViewModelConfig(ctx context.Context, m domain.ModelConfig) bool {
	if m.IsShared {
		return true
	} else if m.TenantID != "" {
		return strings.EqualFold(m.TenantID, s.activeTenantOf(ctx, "")) && s.RequireTenantAccess(ctx, m.TenantID, "caller") == nil
	}
	return domain.IsAdmin(ctx) || domain.CanAccessOwner(ctx, m.OwnerID)
}
func (s *HubService) canEditModelConfig(ctx context.Context, m domain.ModelConfig) bool {
	if domain.IsAdmin(ctx) {
		return true
	} else if m.IsShared {
		return false
	} else if m.TenantID != "" {
		return s.RequireTenantAccess(ctx, m.TenantID, "developer") == nil
	}
	return domain.CanAccessOwner(ctx, m.OwnerID)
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
				if m.TenantID != "" {
					return !(strings.EqualFold(m.TenantID, activeTenant) && canCaller)
				}
				return !(domain.IsAdmin(ctx) || domain.CanAccessOwner(ctx, m.OwnerID))
			})
		} else {
			s.log.Warn("list model_configs from postgres failed", "error", err)
		}
	}
	return []domain.ModelConfig{s.defaultModelConfigFallback()}
}
func (s *HubService) resolveModelConfig(ctx context.Context, id string) (*domain.ModelConfig, error) {
	if id = strings.TrimSpace(id); id != "" {
		if s.meta != nil {
			if m, err := mustGet(ctx, id, s.meta.GetModelConfig, "模型配置不存在"); err != nil {
				return nil, err
			} else if !s.canViewModelConfig(ctx, *m) {
				return nil, errForbid("无权使用模型配置 %q", id)
			} else {
				return m, nil
			}
		}
		visible := s.ListModelConfigs(ctx)
		if i := slices.IndexFunc(visible, func(m domain.ModelConfig) bool { return m.ID == id }); i >= 0 {
			return &visible[i], nil
		}
		return nil, errNotFound("模型配置 %q 不存在", id)
	}
	visible := s.ListModelConfigs(ctx)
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
func (s *HubService) UpsertModelConfig(ctx context.Context, req domain.UpsertModelConfigRequest) (domain.ModelConfig, error) {
	id, baseURL, modelID := strings.TrimSpace(req.ID), strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"), strings.TrimSpace(req.ModelID)
	proto, perr := normalizeAPIProtocol(req.APIProtocol)
	if err := firstErr(s.requireMeta("PostgreSQL 未启用，无法保存模型配置"), invalidIf(!templateIDRegexp.MatchString(id), "配置 ID 仅允许小写字母、数字和连字符（长度 2-41）"), perr, invalidIf(baseURL == "" || (!strings.HasPrefix(strings.ToLower(baseURL), "http://") && !strings.HasPrefix(strings.ToLower(baseURL), "https://")), "base_url 必须是以 http:// 或 https:// 开头的完整地址"), invalidIf(modelID == "", "model_id 不能为空")); err != nil {
		return domain.ModelConfig{}, err
	}
	return withTenant(ctx, s, req.Atespace, "developer", false, func(atespace string) (domain.ModelConfig, error) {
		existing, _ := s.meta.GetModelConfig(ctx, id)
		if existing != nil && !s.canEditModelConfig(ctx, *existing) {
			return domain.ModelConfig{}, errForbid("模型配置 %q 属于其他租户或平台全局共享配置，无权修改", id)
		}
		prev := ptrOr(existing, domain.ModelConfig{})
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		isShared := domain.IsAdmin(ctx) && ptrOr(req.IsShared, existing == nil || prev.IsShared)
		tenantID := preserveResourceTenant(existing == nil, prev.TenantID, atespace, s.cfg.DefaultAtespace)
		headerName, headerPrefix := resolveAuthHeader(req.AuthHeaderMode, req.HeaderName, req.HeaderPrefix, true)
		inputPrice, outputPrice, priceCurrency := ptrOr(req.InputPricePer1M, prev.InputPricePer1M), ptrOr(req.OutputPricePer1M, prev.OutputPricePer1M), defaultStr(strings.ToUpper(strings.TrimSpace(req.PriceCurrency)), defaultStr(prev.PriceCurrency, "CNY"))
		if err := firstErr(invalidIf(inputPrice < 0, "输入单价不能为负数"), invalidIf(outputPrice < 0, "输出单价不能为负数"), invalidIf(priceCurrency != "CNY" && priceCurrency != "USD", "价格币种仅支持 CNY 或 USD")); err != nil {
			return domain.ModelConfig{}, err
		}
		gwName, secretName := defaultStr(req.GatewayName, s.DefaultGatewayName()), strings.TrimSpace(req.SecretName)
		secretScope := pick(isShared, "shared", defaultStr(tenantID, atespace))
		if apiKey := strings.TrimSpace(req.APIKey); apiKey != "" {
			secretName = defaultStr(secretName, pick(tenantID != "", "model-"+sanitizeSlug(tenantID, 14)+"-"+sanitizeSlug(id, 24)+"-creds", "model-"+sanitizeSlug(id, 36)+"-creds"))
			if err := s.putScopedSecret(ctx, secretScope, secretName, "api-key", apiKey); err != nil {
				return domain.ModelConfig{}, err
			} else if host := normalizeHostname(baseURL); host == "" {
				return domain.ModelConfig{}, errInvalid("无法从 base_url %q 解析域名", baseURL)
			} else if err := s.upsertGatewayAuthRule(ctx, atespace, gwName, host, headerName, headerPrefix, secretName, "api-key", strings.HasPrefix(strings.ToLower(baseURL), "http://")); err != nil {
				return domain.ModelConfig{}, err
			}
		} else {
			secretName = defaultStr(secretName, defaultStr(prev.SecretName, s.cfg.DefaultSecret))
			if secretName != "" {
				s.ensureSecretScopeLabel(ctx, secretName, pick(secretName == s.cfg.DefaultSecret || isShared, "shared", secretScope))
			}
		}
		s.ensureTenantCredentialPolicy(ctx, atespace)
		now := time.Now().UTC()
		m := domain.ModelConfig{ID: id, Name: defaultStr(req.Name, modelID), APIProtocol: proto, BaseURL: baseURL, ModelID: modelID, GatewayName: gwName, SecretName: secretName, HeaderName: headerName, HeaderPrefix: headerPrefix, ContextWindow: pick(req.ContextWindow > 0, req.ContextWindow, pick(proto == ProtocolAnthropicMessages, 200000, 131072)), MaxTokens: pick(req.MaxTokens > 0, req.MaxTokens, 16384), Reasoning: ptrOr(req.Reasoning, true), WebSearch: ptrOr(req.WebSearch, prev.WebSearch), InputPricePer1M: inputPrice, OutputPricePer1M: outputPrice, PriceCurrency: priceCurrency, IsDefault: req.IsDefault, OwnerID: ownerID, OwnerUsername: ownerUsername, TenantID: tenantID, IsShared: isShared, CreatedAt: now, UpdatedAt: now}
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
