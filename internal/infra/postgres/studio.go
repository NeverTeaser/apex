package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	skillCols      = `id, tenant_id, slug, name, description, category, content, source_type, external_id, source_url, bundle_url, version, synced_at, is_shared, owner_id, owner_username, created_at, updated_at`
	mcpServerCols  = `id, tenant_id, slug, name, description, transport, endpoint, command, args_json, env_json, headers_json, secret_name, auth_header_name, auth_header_prefix, gateway_name, cached_tools_json, default_allowed_tools_json, source_type, external_id, source_url, version, synced_at, is_shared, enabled, owner_id, owner_username, created_at, updated_at`
	smartAgentCols = `id, atespace, name, description, icon, visibility, welcome_message, suggested_prompts_json, target_task, isolation_mode, model_config_id, web_search, prompt_mode, system_prompt, tool_preset, enabled_tools_json, skill_ids_json, mcp_bindings_json, callable_agents_json, config_version, owner_id, owner_username, created_at, updated_at`
)

// --- Batch Lookups (eliminate N+1 via WHERE id = ANY($1::text[])) ---

func queryByIDs[T any](ctx context.Context, s *Store, q string, scan func(rowScanner) (T, error), idOf func(T) string, ids []string) (map[string]T, error) {
	out := make(map[string]T, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	items, err := queryAll(ctx, s.db, q, scan, ids)
	for _, it := range items {
		out[idOf(it)] = it
	}
	return out, err
}

// --- Skills Library ---

func scanSkill(sc rowScanner) (domain.Skill, error) {
	var item domain.Skill
	return item, sc.Scan(&item.ID, &item.TenantID, &item.Slug, &item.Name, &item.Description, &item.Category, &item.Content, &item.SourceType, &item.ExternalID, &item.SourceURL, &item.BundleURL, &item.Version, &item.SyncedAt, &item.IsShared, &item.OwnerID, &item.OwnerUsername, &item.CreatedAt, &item.UpdatedAt)
}
func (s *Store) ListSkills(ctx context.Context, tenantID string) ([]domain.Skill, error) {
	return queryAll(ctx, s.db, `SELECT `+skillCols+` FROM skills WHERE tenant_id=$1 OR is_shared=TRUE ORDER BY is_shared DESC, updated_at DESC`, scanSkill, tenantID)
}
func (s *Store) GetSkill(ctx context.Context, id string) (*domain.Skill, error) {
	return queryOne(ctx, s.db, `SELECT `+skillCols+` FROM skills WHERE id=$1`, scanSkill, id)
}
func (s *Store) GetSkillsByIDs(ctx context.Context, ids []string) (map[string]domain.Skill, error) {
	return queryByIDs(ctx, s, `SELECT `+skillCols+` FROM skills WHERE id = ANY($1::text[])`, scanSkill, func(x domain.Skill) string { return x.ID }, ids)
}
func (s *Store) UpsertSkill(ctx context.Context, item domain.Skill) error {
	return s.exec(ctx, `INSERT INTO skills (`+skillCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NOW(),NOW()) ON CONFLICT (id) DO UPDATE SET tenant_id=EXCLUDED.tenant_id, slug=EXCLUDED.slug, name=EXCLUDED.name, description=EXCLUDED.description, category=EXCLUDED.category, content=EXCLUDED.content, source_type=EXCLUDED.source_type, external_id=EXCLUDED.external_id, source_url=EXCLUDED.source_url, bundle_url=EXCLUDED.bundle_url, version=EXCLUDED.version, synced_at=COALESCE(EXCLUDED.synced_at, skills.synced_at), is_shared=EXCLUDED.is_shared, updated_at=NOW()`,
		item.ID, item.TenantID, item.Slug, item.Name, item.Description, item.Category, item.Content, item.SourceType, item.ExternalID, item.SourceURL, item.BundleURL, item.Version, item.SyncedAt, item.IsShared, item.OwnerID, item.OwnerUsername)
}
func (s *Store) DeleteSkill(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM skills WHERE id=$1`, id)
}

// --- MCP Servers Library ---

func scanMCPServer(sc rowScanner) (domain.MCPServer, error) {
	var m domain.MCPServer
	var argsRaw, envRaw, headersRaw, cachedToolsRaw, defAllowedRaw []byte
	err := sc.Scan(&m.ID, &m.TenantID, &m.Slug, &m.Name, &m.Description, &m.Transport, &m.Endpoint, &m.Command, &argsRaw, &envRaw, &headersRaw, &m.SecretName, &m.AuthHeaderName, &m.AuthHeaderPrefix, &m.GatewayName, &cachedToolsRaw, &defAllowedRaw, &m.SourceType, &m.ExternalID, &m.SourceURL, &m.Version, &m.SyncedAt, &m.IsShared, &m.Enabled, &m.OwnerID, &m.OwnerUsername, &m.CreatedAt, &m.UpdatedAt)
	if err == nil {
		unmarshalJSON(argsRaw, &m.Args)
		unmarshalJSON(envRaw, &m.Env)
		unmarshalJSON(headersRaw, &m.Headers)
		unmarshalJSON(cachedToolsRaw, &m.CachedTools)
		unmarshalJSON(defAllowedRaw, &m.DefaultAllowedTools)
		m.HasSecret = strings.TrimSpace(m.SecretName) != ""
	}
	return m, err
}
func (s *Store) ListMCPServers(ctx context.Context, tenantID string) ([]domain.MCPServer, error) {
	return queryAll(ctx, s.db, `SELECT `+mcpServerCols+` FROM mcp_servers WHERE tenant_id=$1 OR is_shared=TRUE ORDER BY is_shared DESC, updated_at DESC`, scanMCPServer, tenantID)
}
func (s *Store) GetMCPServer(ctx context.Context, id string) (*domain.MCPServer, error) {
	return queryOne(ctx, s.db, `SELECT `+mcpServerCols+` FROM mcp_servers WHERE id=$1`, scanMCPServer, id)
}
func (s *Store) GetMCPServersByIDs(ctx context.Context, ids []string) (map[string]domain.MCPServer, error) {
	return queryByIDs(ctx, s, `SELECT `+mcpServerCols+` FROM mcp_servers WHERE id = ANY($1::text[])`, scanMCPServer, func(x domain.MCPServer) string { return x.ID }, ids)
}
func (s *Store) UpsertMCPServer(ctx context.Context, m domain.MCPServer) error {
	return s.exec(ctx, `INSERT INTO mcp_servers (`+mcpServerCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,NOW(),NOW()) ON CONFLICT (id) DO UPDATE SET tenant_id=EXCLUDED.tenant_id, slug=EXCLUDED.slug, name=EXCLUDED.name, description=EXCLUDED.description, transport=EXCLUDED.transport, endpoint=EXCLUDED.endpoint, command=EXCLUDED.command, args_json=EXCLUDED.args_json, env_json=EXCLUDED.env_json, headers_json=EXCLUDED.headers_json, secret_name=CASE WHEN EXCLUDED.secret_name<>'' THEN EXCLUDED.secret_name ELSE mcp_servers.secret_name END, auth_header_name=EXCLUDED.auth_header_name, auth_header_prefix=EXCLUDED.auth_header_prefix, gateway_name=EXCLUDED.gateway_name, default_allowed_tools_json=EXCLUDED.default_allowed_tools_json, source_type=EXCLUDED.source_type, external_id=EXCLUDED.external_id, source_url=EXCLUDED.source_url, version=EXCLUDED.version, synced_at=COALESCE(EXCLUDED.synced_at, mcp_servers.synced_at), is_shared=EXCLUDED.is_shared, enabled=EXCLUDED.enabled, updated_at=NOW()`,
		m.ID, m.TenantID, m.Slug, m.Name, m.Description, m.Transport, m.Endpoint, m.Command, mustJSONSlice(m.Args), mustJSONMap(m.Env), mustJSONMap(m.Headers), m.SecretName, m.AuthHeaderName, m.AuthHeaderPrefix, m.GatewayName, mustJSONSlice(m.CachedTools), mustJSONSlice(m.DefaultAllowedTools), m.SourceType, m.ExternalID, m.SourceURL, m.Version, m.SyncedAt, m.IsShared, m.Enabled, m.OwnerID, m.OwnerUsername)
}
func (s *Store) UpdateMCPServerTools(ctx context.Context, id string, tools []domain.MCPToolDescriptor) error {
	return s.exec(ctx, `UPDATE mcp_servers SET cached_tools_json=$2, updated_at=NOW() WHERE id=$1`, id, mustJSONSlice(tools))
}
func (s *Store) DeleteMCPServer(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM mcp_servers WHERE id=$1`, id)
}

// --- Smart Agents ---

func scanSmartAgent(sc rowScanner) (domain.SmartAgent, error) {
	var a domain.SmartAgent
	var promptsRaw, toolsRaw, skillsRaw, mcpsRaw, collabRaw []byte
	err := sc.Scan(&a.ID, &a.Atespace, &a.Name, &a.Description, &a.Icon, &a.Visibility, &a.WelcomeMessage, &promptsRaw, &a.TargetTask, &a.IsolationMode, &a.ModelConfigID, &a.WebSearch, &a.PromptMode, &a.SystemPrompt, &a.ToolPreset, &toolsRaw, &skillsRaw, &mcpsRaw, &collabRaw, &a.ConfigVersion, &a.OwnerID, &a.OwnerUsername, &a.CreatedAt, &a.UpdatedAt)
	if err == nil {
		unmarshalSlice(promptsRaw, &a.SuggestedPrompts)
		unmarshalSlice(toolsRaw, &a.EnabledTools)
		unmarshalSlice(skillsRaw, &a.SkillIDs)
		unmarshalSlice(mcpsRaw, &a.MCPBindings)
		unmarshalSlice(collabRaw, &a.CallableAgents)
		a.SkillCount, a.MCPCount = len(a.SkillIDs), len(a.MCPBindings)
	}
	return a, err
}
func (s *Store) ListSmartAgents(ctx context.Context, atespace string) ([]domain.SmartAgent, error) {
	if !s.portal {
		return []domain.SmartAgent{}, nil
	}
	return queryAll(ctx, s.db, `SELECT `+smartAgentCols+` FROM smart_agents WHERE atespace=$1 ORDER BY updated_at DESC`, scanSmartAgent, defaultStr(atespace, "default"))
}
func (s *Store) GetSmartAgent(ctx context.Context, id string) (*domain.SmartAgent, error) {
	if !s.portal {
		return nil, nil
	}
	return queryOne(ctx, s.db, `SELECT `+smartAgentCols+` FROM smart_agents WHERE id=$1`, scanSmartAgent, id)
}
func (s *Store) GetSmartAgentsByIDs(ctx context.Context, ids []string) (map[string]domain.SmartAgent, error) {
	if !s.portal {
		return map[string]domain.SmartAgent{}, nil
	}
	return queryByIDs(ctx, s, `SELECT `+smartAgentCols+` FROM smart_agents WHERE id = ANY($1::text[])`, scanSmartAgent, func(x domain.SmartAgent) string { return x.ID }, ids)
}
func (s *Store) UpsertSmartAgent(ctx context.Context, a domain.SmartAgent) (domain.SmartAgent, error) {
	if !s.portal {
		return domain.SmartAgent{}, domain.ErrUnavailable
	}
	now := time.Now().UTC()
	var version int64
	err := s.db.QueryRowContext(ctx, `INSERT INTO smart_agents (`+smartAgentCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,1,$20,$21,$22,$22) ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, icon=EXCLUDED.icon, visibility=EXCLUDED.visibility, welcome_message=EXCLUDED.welcome_message, suggested_prompts_json=EXCLUDED.suggested_prompts_json, target_task=EXCLUDED.target_task, isolation_mode=EXCLUDED.isolation_mode, model_config_id=EXCLUDED.model_config_id, web_search=EXCLUDED.web_search, prompt_mode=EXCLUDED.prompt_mode, system_prompt=EXCLUDED.system_prompt, tool_preset=EXCLUDED.tool_preset, enabled_tools_json=EXCLUDED.enabled_tools_json, skill_ids_json=EXCLUDED.skill_ids_json, mcp_bindings_json=EXCLUDED.mcp_bindings_json, callable_agents_json=EXCLUDED.callable_agents_json, config_version=smart_agents.config_version+1, updated_at=NOW() RETURNING config_version`,
		a.ID, a.Atespace, a.Name, a.Description, a.Icon, a.Visibility, a.WelcomeMessage, mustJSONSlice(a.SuggestedPrompts), a.TargetTask, a.IsolationMode, a.ModelConfigID, a.WebSearch, a.PromptMode, a.SystemPrompt, a.ToolPreset, mustJSONSlice(a.EnabledTools), mustJSONSlice(a.SkillIDs), mustJSONSlice(a.MCPBindings), mustJSONSlice(a.CallableAgents), a.OwnerID, a.OwnerUsername, now).Scan(&version)
	if err != nil {
		return domain.SmartAgent{}, err
	}
	a.ConfigVersion, a.UpdatedAt, a.CreatedAt = version, now, utcOrNow(a.CreatedAt)
	a.SkillCount, a.MCPCount = len(a.SkillIDs), len(a.MCPBindings)
	return a, nil
}
func (s *Store) DeleteSmartAgent(ctx context.Context, id string) (bool, error) {
	if !s.portal {
		return false, domain.ErrUnavailable
	}
	return s.execAffected(ctx, `DELETE FROM smart_agents WHERE id=$1`, id)
}
