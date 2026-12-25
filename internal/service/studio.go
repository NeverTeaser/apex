package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const denyAllToolSentinel = "__none__"

type batchStudioStore interface {
	GetSkillsByIDs(ctx context.Context, ids []string) (map[string]domain.Skill, error)
	GetMCPServersByIDs(ctx context.Context, ids []string) (map[string]domain.MCPServer, error)
}

func (s *HubService) canEditTenantOwned(ctx context.Context, tenantID, ownerID string, isShared bool) bool {
	resTenant := defaultStr(tenantID, s.cfg.DefaultAtespace)
	if !isShared {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
			return false
		}
	}
	if domain.IsAdmin(ctx) {
		return true
	} else if isShared || s.RequireTenantAccess(ctx, resTenant, "developer") != nil {
		return false
	}
	// INV-07c: Require active tenant membership even for owner matches.
	return (ownerID != "" && domain.CanAccessOwner(ctx, ownerID)) || tenantID != ""
}
func (s *HubService) canBindTenantResource(agentNS, resTenantID string, isShared bool) bool {
	return isShared || strings.EqualFold(defaultStr(resTenantID, s.cfg.DefaultAtespace), defaultStr(agentNS, s.cfg.DefaultAtespace))
}
func batchFetchMap[V any](ctx context.Context, ids []string, batch func(context.Context, []string) (map[string]V, error), single func(context.Context, string) (*V, error)) map[string]V {
	uniq := dedupeTrimStrings(ids)
	if len(uniq) == 0 {
		return nil
	}
	if batch != nil {
		if m, err := batch(ctx, uniq); err == nil {
			return m
		}
	}
	out := make(map[string]V, len(uniq))
	if len(uniq) == 1 {
		if v, err := single(ctx, uniq[0]); err == nil && v != nil {
			out[uniq[0]] = *v
		}
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, id := range uniq {
		wg.Go(func() {
			if v, err := single(ctx, id); err == nil && v != nil {
				mu.Lock()
				out[id] = *v
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}
func (s *HubService) fetchSkillsByIDs(ctx context.Context, ids []string) map[string]domain.Skill {
	var fn func(context.Context, []string) (map[string]domain.Skill, error)
	if bs, ok := s.meta.(batchStudioStore); ok {
		fn = bs.GetSkillsByIDs
	}
	return batchFetchMap(ctx, ids, fn, s.meta.GetSkill)
}
func (s *HubService) fetchMCPServersByIDs(ctx context.Context, ids []string) map[string]domain.MCPServer {
	var fn func(context.Context, []string) (map[string]domain.MCPServer, error)
	if bs, ok := s.meta.(batchStudioStore); ok {
		fn = bs.GetMCPServersByIDs
	}
	return batchFetchMap(ctx, ids, fn, s.meta.GetMCPServer)
}
func resolveAdminShare(ctx context.Context, isCreate bool, reqShared *bool, prevShared bool, prevTenant, ns, defaultNS string) (bool, string) {
	tenantID := preserveResourceTenant(isCreate, prevTenant, ns, defaultNS)
	// INV-07d: Only platform admins may publish shared skills/MCP servers.
	if !domain.IsAdmin(ctx) {
		return false, tenantID
	}
	return ptrOr(reqShared, prevShared), tenantID
}
func makeSlug(raw, fallback, prefix string, maxLen int) string {
	if sl := defaultStr(sanitizeSlugOptional(raw, maxLen), sanitizeSlugOptional(fallback, maxLen)); sl != "" {
		return sl
	}
	h, _ := randomHexBytes(4)
	return prefix + h
}

// --- Skills & MCP Servers ---

func (s *HubService) ListSkills(ctx context.Context, atespace string) ([]domain.Skill, error) {
	return withTenant(ctx, s, atespace, "caller", true, func(ns string) ([]domain.Skill, error) { return wrapUp(s.meta.ListSkills(ctx, ns)) })
}
func (s *HubService) canEditSkill(ctx context.Context, x domain.Skill) bool {
	return s.canEditTenantOwned(ctx, x.TenantID, x.OwnerID, x.IsShared)
}
func (s *HubService) UpsertSkill(ctx context.Context, req domain.UpsertSkillRequest) (domain.Skill, error) {
	return withTenant(ctx, s, req.TenantID, "developer", true, func(ns string) (domain.Skill, error) {
		name, content, sourceType := strings.TrimSpace(req.Name), strings.TrimSpace(req.Content), strings.ToLower(defaultStr(req.SourceType, "local"))
		if err := firstErr(invalidIf(name == "", "Skill 名称不能为空"), invalidIf(content == "", "Skill 正文内容（SKILL.md）不能为空"), invalidIf(sourceType != "local" && sourceType != "skillhub" && sourceType != "git", "不支持的 Skill 来源 %q", sourceType)); err != nil {
			return domain.Skill{}, err
		}
		id, existing, err := prepareUpsert(ctx, req.ID, "skl-", 6, s.meta.GetSkill, s.canEditSkill, "无权修改该 Skill")
		if err != nil {
			return domain.Skill{}, err
		}
		if existing != nil && !existing.IsShared && !strings.EqualFold(defaultStr(existing.TenantID, s.cfg.DefaultAtespace), ns) {
			return domain.Skill{}, errForbid("Skill %q 属于其他租户，请在所属租户空间下修改", id)
		}
		prev := ptrOr(existing, domain.Skill{})
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		isShared, tenantID := resolveAdminShare(ctx, existing == nil, req.IsShared, prev.IsShared, prev.TenantID, ns, s.cfg.DefaultAtespace)
		var syncedAt *time.Time
		if sourceType == "skillhub" || sourceType == "git" {
			now := time.Now().UTC()
			syncedAt = &now
		}
		bundleURL := defaultStr(req.BundleURL, prev.BundleURL)
		return saveAndReload(ctx, id, domain.Skill{ID: id, TenantID: tenantID, Slug: makeSlug(req.Slug, name, "skill-", 40), Name: name, Description: strings.TrimSpace(req.Description), Category: defaultStr(req.Category, "general"), Content: content, SourceType: sourceType, ExternalID: strings.TrimSpace(req.ExternalID), SourceURL: strings.TrimSpace(req.SourceURL), BundleURL: bundleURL, Version: defaultStr(req.Version, "1.0.0"), SyncedAt: syncedAt, IsShared: isShared, OwnerID: ownerID, OwnerUsername: ownerUsername}, s.meta.UpsertSkill, s.meta.GetSkill, nil)
	})
}
func (s *HubService) DeleteSkill(ctx context.Context, id string) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "Skill 不存在", "无权删除该 Skill", s.meta.GetSkill, s.canEditSkill, s.meta.DeleteSkill, false, nil)
}
func (s *HubService) ListMCPServers(ctx context.Context, atespace string) ([]domain.MCPServer, error) {
	return withTenant(ctx, s, atespace, "caller", true, func(ns string) ([]domain.MCPServer, error) { return wrapUp(s.meta.ListMCPServers(ctx, ns)) })
}
func (s *HubService) canEditMCP(ctx context.Context, x domain.MCPServer) bool {
	return s.canEditTenantOwned(ctx, x.TenantID, x.OwnerID, x.IsShared)
}
func (s *HubService) UpsertMCPServer(ctx context.Context, req domain.UpsertMCPServerRequest) (domain.MCPServer, error) {
	return withTenant(ctx, s, req.TenantID, "developer", true, func(ns string) (domain.MCPServer, error) {
		name, transport, endpoint, command := strings.TrimSpace(req.Name), strings.ToLower(defaultStr(req.Transport, "http")), strings.TrimSpace(req.Endpoint), strings.TrimSpace(req.Command)
		isHTTP := transport == "http" || transport == "sse"
		if err := firstErr(invalidIf(name == "", "MCP 名称不能为空"), invalidIf(!isHTTP && transport != "stdio", "MCP 传输方式仅支持 http / sse / stdio"), invalidIf(isHTTP && !strings.HasPrefix(strings.ToLower(endpoint), "http://") && !strings.HasPrefix(strings.ToLower(endpoint), "https://"), "HTTP/SSE MCP 必须填写 http:// 或 https:// 地址"), invalidIf(transport == "stdio" && command == "", "Stdio MCP 必须填写启动命令")); err != nil {
			return domain.MCPServer{}, err
		}
		slug := makeSlug(req.Slug, name, "mcp-", 36)
		id, existing, err := prepareUpsert(ctx, req.ID, "mcp-", 6, s.meta.GetMCPServer, s.canEditMCP, "无权修改该 MCP 服务")
		if err != nil {
			return domain.MCPServer{}, err
		}
		if existing != nil && !existing.IsShared && !strings.EqualFold(defaultStr(existing.TenantID, s.cfg.DefaultAtespace), ns) {
			return domain.MCPServer{}, errForbid("MCP 服务 %q 属于其他租户，请在所属租户空间下修改", id)
		}
		prev := ptrOr(existing, domain.MCPServer{})
		ownerID, ownerUsername := preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		isShared, tenantID := resolveAdminShare(ctx, existing == nil, req.IsShared, prev.IsShared, prev.TenantID, ns, s.cfg.DefaultAtespace)
		effectiveNS := defaultStr(tenantID, ns)
		authHeaderName, authHeaderPrefix := resolveAuthHeader(req.AuthHeaderMode, req.AuthHeaderName, req.AuthHeaderPrefix, false)
		gwName, secretName := defaultStr(req.GatewayName, s.DefaultGatewayName()), prev.SecretName
		if apiKey := strings.TrimSpace(req.APIKey); apiKey != "" && isHTTP {
			secretName = defaultStr(secretName, "mcp-"+sanitizeSlug(effectiveNS, 12)+"-"+sanitizeSlug(slug, 24)+"-creds")
			if err := s.putScopedSecret(ctx, pick(isShared, "shared", effectiveNS), secretName, "api-key", apiKey); err != nil {
				return domain.MCPServer{}, err
			}
			s.ensureTenantCredentialPolicy(ctx, effectiveNS)
		}
		if isHTTP && gwName != "" && s.ax != nil {
			s.warnErr("upsert gateway egress rule for mcp server failed", s.upsertGatewayEgressForEndpoint(ctx, effectiveNS, gwName, endpoint, authHeaderName, authHeaderPrefix, secretName, "api-key"), "mcp", slug, "endpoint", endpoint)
		}
		return saveAndReload(ctx, id, domain.MCPServer{ID: id, TenantID: tenantID, Slug: slug, Name: name, Description: strings.TrimSpace(req.Description), Transport: transport, Endpoint: endpoint, Command: command, Args: trimNonEmptyStrings(req.Args), Env: req.Env, Headers: req.Headers, SecretName: secretName, HasSecret: secretName != "", AuthHeaderName: authHeaderName, AuthHeaderPrefix: authHeaderPrefix, GatewayName: gwName, CachedTools: prev.CachedTools, DefaultAllowedTools: dedupeTrimStrings(req.DefaultAllowedTools), SourceType: strings.ToLower(defaultStr(req.SourceType, "local")), ExternalID: strings.TrimSpace(req.ExternalID), SourceURL: strings.TrimSpace(req.SourceURL), Version: defaultStr(req.Version, "1.0.0"), IsShared: isShared, Enabled: ptrOr(req.Enabled, existing == nil || prev.Enabled), OwnerID: ownerID, OwnerUsername: ownerUsername}, s.meta.UpsertMCPServer, s.meta.GetMCPServer, nil)
	})
}
func (s *HubService) DeleteMCPServer(ctx context.Context, id string) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "MCP 服务不存在", "无权删除该 MCP 服务", s.meta.GetMCPServer, s.canEditMCP, s.meta.DeleteMCPServer, false, nil)
}
func (s *HubService) buildMCPHeaders(ctx context.Context, m domain.MCPServer, base map[string]string, allowOverwriteAuth bool) map[string]string {
	headers := make(map[string]string, len(base)+len(m.Headers)+1)
	maps.Copy(headers, base)
	for k, v := range m.Headers {
		if strings.TrimSpace(k) != "" {
			headers[k] = v
		}
	}
	if m.SecretName != "" && s.secrets != nil {
		if secretVal, serr := s.secrets.GetCredentialSecret(ctx, "default", m.SecretName, "api-key"); serr == nil && secretVal != "" {
			if hName := defaultStr(m.AuthHeaderName, "Authorization"); allowOverwriteAuth || headers[hName] == "" {
				headers[hName] = m.AuthHeaderPrefix + secretVal
			}
		}
	}
	return headers
}
func (s *HubService) DiscoverMCPServerTools(ctx context.Context, id string) ([]domain.MCPToolDescriptor, error) {
	if err := s.requireMeta(""); err != nil {
		return nil, err
	}
	m, err := mustGet(ctx, id, s.meta.GetMCPServer, "MCP 服务不存在")
	// INV-07a: Require developer/owner access in the MCP server's tenant before triggering outbound discovery.
	if err = firstErr(err, forbidIf(m != nil && !s.canEditMCP(ctx, *m), "无权探测该 MCP 服务"), invalidIf(m != nil && m.Transport != "http" && m.Transport != "sse", "Stdio MCP 仅在沙箱内运行，请手动配置允许的工具名称或在沙箱内自动加载")); err != nil {
		return nil, err
	}
	if _, uerr := ValidateCallbackURL(m.Endpoint); uerr != nil {
		return nil, uerr
	}
	headers, httpClient := s.buildMCPHeaders(ctx, *m, map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}, true), s.httpClient
	if httpClient == nil {
		httpClient = defaultDiscoveryHTTPClient
	}
	callMCP := func(sessionID string, payload map[string]any) (map[string]any, string, error) {
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Endpoint, bytes.NewReader(raw))
		if err != nil {
			return nil, "", err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		newSID := defaultStr(resp.Header.Get("Mcp-Session-Id"), sessionID)
		if resp.StatusCode/100 != 2 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			return nil, newSID, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
			sc := bufio.NewScanner(io.LimitReader(resp.Body, 2*1024*1024))
			sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
			for sc.Scan() {
				if data, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "data:"); ok {
					var obj map[string]any
					if data = strings.TrimSpace(data); data != "" && data != "[DONE]" && json.Unmarshal([]byte(data), &obj) == nil && (obj["result"] != nil || obj["error"] != nil) {
						return obj, newSID, nil
					}
				}
			}
			return nil, newSID, fmt.Errorf("未在 SSE 流中收到 JSON-RPC 响应")
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		var obj map[string]any
		return obj, newSID, json.Unmarshal(body, &obj)
	}
	_, mcpSID, _ := callMCP("", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "apex-control-plane", "version": "1.0.0"}}})
	respObj, _, err := callMCP(mcpSID, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	if err != nil {
		return nil, errUp(fmt.Errorf("探测 MCP 工具失败: %w", err))
	} else if errObj := asMap(respObj["error"]); errObj != nil {
		return nil, errUp(fmt.Errorf("MCP 返回错误: %s", strVal(errObj["message"])))
	}
	rawTools, _ := mapObj(respObj, "result")["tools"].([]any)
	tools := make([]domain.MCPToolDescriptor, 0, len(rawTools))
	for _, item := range rawTools {
		if tm := asMap(item); strings.TrimSpace(strVal(tm["name"])) != "" {
			tools = append(tools, domain.MCPToolDescriptor{Name: strings.TrimSpace(strVal(tm["name"])), Description: strings.TrimSpace(strVal(tm["description"])), InputSchema: asMap(tm["inputSchema"])})
		}
	}
	return tools, errUp(s.meta.UpdateMCPServerTools(ctx, m.ID, tools))
}
