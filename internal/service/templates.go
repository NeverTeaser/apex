package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

func (s *HubService) runnerImage(baseRunner, explicit string) string {
	return cmp.Or(explicit, map[string]string{"omp": s.cfg.OMPImage, "pi": s.cfg.PiImage}[baseRunner], s.cfg.DefaultImage)
}

func isExternalRuntime(baseRunner string) bool {
	r := strings.ToLower(strings.TrimSpace(baseRunner))
	return r != "" && r != "builtin-react"
}

func (s *HubService) builtinTemplates() []domain.AgentTemplate {
	return []domain.AgentTemplate{
		{ID: "builtin-react", Name: "默认运行时", Badge: "默认", Description: "内置纯 Go 引擎，支持无状态对话、按需隔离沙箱、自动上下文压缩、Skill、MCP、联网搜索与多智能体协作。", Protocol: "OpenAI / Anthropic SSE + Tool Calling + MCP", Session: "自动持久化 + 自动压缩", BaseRunner: "builtin-react", DefaultWorkspace: "platform-go-ws", DefaultImage: s.cfg.DefaultImage, Builtin: true, DeveloperOnly: false},
		{ID: "omp", Name: "OMP", Badge: "开发者", Description: "预装 omp，支持 MCP 与 Skills，面向开发者使用。", Protocol: "omp --mode=acp / json (MCP + Skills)", Session: "自动持久化", BaseRunner: "omp", DefaultWorkspace: "platform-omp-ws", DefaultImage: s.cfg.OMPImage, Builtin: true, DeveloperOnly: true},
		{ID: "pi", Name: "Pi", Badge: "开发者", Description: "预装 pi-coding-agent + Node 22，支持 Skills，面向开发者使用。", Protocol: "pi --mode json (JSONL Stream)", Session: "自动持久化", BaseRunner: "pi", DefaultWorkspace: "platform-pi-ws", DefaultImage: s.cfg.PiImage, Builtin: true, DeveloperOnly: true},
		{ID: "acp", Name: "ACP Agent", Badge: "开发者", Description: "通用 Agent Client Protocol (ACP v1) 运行时，可直连 OpenCode、Gemini CLI、Claude Code ACP 等外部编码 Agent，面向开发者使用。", Protocol: "ACP v1 (stdio JSON-RPC 2.0 + MCP + HITL)", Session: "自动持久化", BaseRunner: "acp", DefaultWorkspace: "platform-go-ws", DefaultImage: s.cfg.DefaultImage, Builtin: true, DeveloperOnly: true},
		{ID: "cli-json", Name: "Custom CLI", Badge: "开发者", Description: "支持自定义 CLI 命令或脚本（JSONL 输出），面向开发者使用。", Protocol: "Headless JSONL Stdout Stream", Session: "自动持久化", BaseRunner: "cli-json", DefaultWorkspace: "platform-go-ws", DefaultImage: s.cfg.DefaultImage, Builtin: true, DeveloperOnly: true},
	}
}

func (s *HubService) loadCustomTemplates(ctx context.Context) (out []domain.AgentTemplate) {
	if s.meta != nil {
		if list, err := s.meta.ListTemplates(ctx); err == nil {
			return list
		}
	}
	_ = s.loadJSON(ctx, customTemplatesKey, &out)
	return out
}

func (s *HubService) ListTemplates(ctx context.Context) []domain.AgentTemplate {
	allBuiltins, activeTenant := s.builtinTemplates(), s.activeTenantOf(ctx, "")
	allowDev := domain.IsAdmin(ctx) || s.RequireTenantAccess(ctx, activeTenant, "developer") == nil
	list := make([]domain.AgentTemplate, 0, len(allBuiltins))
	for _, bt := range allBuiltins {
		if bt.DeveloperOnly && !allowDev {
			continue
		}
		list = append(list, bt)
	}
	protoMeta := map[string][3]string{
		"omp": {"定制 OMP", "omp --mode=acp / json (MCP + Skills)", "自动持久化"},
		"pi":  {"定制 Pi", "pi --mode json (Skills)", "自动持久化"},
		"acp": {"定制 ACP", "ACP v1 (stdio JSON-RPC 2.0 + MCP + HITL)", "自动持久化"},
	}
	for _, ct := range s.loadCustomTemplates(ctx) {
		resTenant := defaultStr(ct.TenantID, s.cfg.DefaultAtespace)
		if !ct.IsShared && (!strings.EqualFold(resTenant, activeTenant) || s.RequireTenantAccess(ctx, resTenant, "caller") != nil) {
			continue
		}
		ct.BaseRunner = defaultStr(ct.BaseRunner, "cli-json")
		ct.DeveloperOnly = isExternalRuntime(ct.BaseRunner)
		if ct.DeveloperOnly && !allowDev {
			continue
		}
		pm := protoMeta[ct.BaseRunner]
		ct.DefaultImage, ct.FilesCount, ct.SkillsCount, ct.Builtin = defaultStr(ct.DefaultImage, s.runnerImage(ct.BaseRunner, ct.Image)), len(ct.Files), len(ct.Skills), false
		ct.Badge, ct.Protocol, ct.Session = defaultStr(ct.Badge, cmp.Or(pm[0], pick(len(ct.Files) > 0, "自定义脚本", "自定义镜像"))), cmp.Or(pm[1], "AX Agent Hub JSONL Spec v1"), cmp.Or(pm[2], "自动持久化 (/workspace/.state/)")
		list = append(list, ct)
	}
	return list
}

func (s *HubService) findCustomTemplate(ctx context.Context, id string) *domain.AgentTemplate {
	list := s.loadCustomTemplates(ctx)
	if i := slices.IndexFunc(list, func(t domain.AgentTemplate) bool { return t.ID == id }); i >= 0 {
		return &list[i]
	}
	return nil
}

func (s *HubService) canEditCustomTemplate(ctx context.Context, ex *domain.AgentTemplate) bool {
	if ex == nil {
		return true
	}
	resTenant := defaultStr(ex.TenantID, s.cfg.DefaultAtespace)
	if !ex.IsShared {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
			return false
		}
	}
	return domain.IsAdmin(ctx) || (!ex.IsShared && s.RequireTenantAccess(ctx, resTenant, "developer") == nil)
}

func (s *HubService) RegisterTemplate(ctx context.Context, req domain.AgentTemplate) (domain.AgentTemplate, error) {
	req.ID, req.Name, req.BaseRunner, req.Command, req.Image, req.MCPJSON, req.SystemPrompt = strings.TrimSpace(req.ID), strings.TrimSpace(req.Name), defaultStr(req.BaseRunner, "cli-json"), strings.TrimSpace(req.Command), strings.TrimSpace(req.Image), strings.TrimSpace(req.MCPJSON), strings.TrimSpace(req.SystemPrompt)
	var mcpObj map[string]any
	if err := firstErr(
		invalidIf(req.ID == "" && req.Name == "", "请填写运行时名称"),
		invalidIf(req.ID != "" && !templateIDRegexp.MatchString(req.ID), "模板 ID 仅允许小写字母、数字和连字符，长度 2 到 41 位"),
		invalidIf(req.ID != "" && slices.Contains(builtinTemplateIDs, req.ID), "模板 ID %q 为内置保留名", req.ID),
		invalidIf(!slices.Contains(builtinTemplateIDs, req.BaseRunner), "不支持的底层 Runner %q", req.BaseRunner),
		invalidIf(req.BaseRunner == "cli-json" && req.Command == "", "请填写启动命令"),
		invalidIf(req.BaseRunner == "acp" && req.Command == "", "请填写 ACP 启动命令"),
		invalidIf(req.MCPJSON != "" && json.Unmarshal([]byte(req.MCPJSON), &mcpObj) != nil, "mcp_json 不是合法的 JSON 对象"),
	); err != nil {
		return domain.AgentTemplate{}, err
	}
	if req.ID == "" {
		req.ID = generateUniqueSlugID(req.Name, req.BaseRunner, "rt", func(cand string) bool {
			return slices.Contains(builtinTemplateIDs, cand) || s.findCustomTemplate(ctx, cand) != nil
		})
	}
	if req.Image != "" {
		resolvedImg, err := s.resolveImageRef(ctx, req.Image)
		if err != nil {
			return domain.AgentTemplate{}, err
		}
		req.Image = resolvedImg
	}
	cleanSkills := make([]domain.TemplateSkill, 0, len(req.Skills))
	for _, sk := range req.Skills {
		if n, c := strings.TrimSpace(sk.Name), strings.TrimSpace(sk.Content); n == "" && c == "" {
			continue
		} else if n == "" || c == "" {
			return domain.AgentTemplate{}, errInvalid("每个 Skill 都必须填写名称和 SKILL.md 内容")
		} else {
			cleanSkills = append(cleanSkills, domain.TemplateSkill{Name: n, Content: c})
		}
	}
	var err error
	if req.Files, err = workspace.CleanPresetFiles(req.Files, false); err != nil {
		return domain.AgentTemplate{}, err
	}
	req.Name, req.Skills = defaultStr(req.Name, req.ID), cleanSkills
	return withTenant(ctx, s, req.TenantID, "developer", false, func(activeTenant string) (domain.AgentTemplate, error) {
		req.Skills, req.SkillIDs = s.resolveSkillsByIDs(ctx, activeTenant, req.SkillIDs, req.Skills)
		if req.MCPJSON, req.MCPBindings, err = s.resolveMCPBindingsToJSON(ctx, activeTenant, req.MCPBindings, req.MCPJSON); err != nil {
			return domain.AgentTemplate{}, err
		}
		ex := s.findCustomTemplate(ctx, req.ID)
		if !s.canEditCustomTemplate(ctx, ex) {
			return domain.AgentTemplate{}, errForbid("模板 %q 属于其他租户或全局模板，无权覆盖", req.ID)
		}
		prev, now, shared := ptrOr(ex, domain.AgentTemplate{}), time.Now().UTC(), req.IsShared && domain.IsAdmin(ctx)
		req.OwnerID, req.OwnerUsername = preserveOwner(ctx, prev.OwnerID, prev.OwnerUsername)
		req.IsShared, req.TenantID, req.DefaultImage, req.DefaultWorkspace, req.FilesCount, req.SkillsCount, req.Builtin, req.CreatedAt = shared, preserveResourceTenant(ex == nil, prev.TenantID, activeTenant, s.cfg.DefaultAtespace), s.runnerImage(req.BaseRunner, req.Image), workspace.TemplateDefaultName(req), len(req.Files), len(req.Skills), false, &now
		if s.meta != nil {
			err = errUp(s.meta.UpsertTemplate(ctx, req))
		} else {
			list := s.loadCustomTemplates(ctx)
			if idx := slices.IndexFunc(list, func(t domain.AgentTemplate) bool { return t.ID == req.ID }); idx >= 0 {
				list[idx] = req
			} else {
				list = append(list, req)
			}
			err = s.saveJSON(ctx, customTemplatesKey, list)
		}
		if err == nil {
			s.deleteTemplateWorkspaces(ctx, defaultStr(req.TenantID, s.cfg.DefaultAtespace), req.ID, req.DefaultWorkspace)
		}
		return req, err
	})
}

func (s *HubService) DeleteTemplate(ctx context.Context, id string) error {
	if slices.Contains(builtinTemplateIDs, id) {
		return errInvalid("内置模板不可删除")
	}
	wsNS, ex := s.activeTenantOf(ctx, ""), s.findCustomTemplate(ctx, id)
	if !s.canEditCustomTemplate(ctx, ex) {
		return errForbid("无权删除该模板")
	}
	wsNS = defaultStr(ptrOr(ex, domain.AgentTemplate{}).TenantID, wsNS)
	var err error
	if s.meta != nil {
		deleted, derr := s.meta.DeleteTemplate(ctx, id)
		err = deleteChecked(deleted, derr, fmt.Sprintf("模板 %q 不存在", id), nil)
	} else if list := s.loadCustomTemplates(ctx); !slices.ContainsFunc(list, func(t domain.AgentTemplate) bool { return t.ID == id }) {
		err = errNotFound("模板 %q 不存在", id)
	} else {
		err = s.saveJSON(ctx, customTemplatesKey, slices.DeleteFunc(list, func(t domain.AgentTemplate) bool { return t.ID == id }))
	}
	if err == nil {
		s.deleteTemplateWorkspaces(ctx, wsNS, id, "")
	}
	return err
}

func (s *HubService) deleteTemplateWorkspaces(ctx context.Context, wsNS, templateID, keepBase string) {
	if s.ax == nil {
		return
	}
	wsNS, deleted := defaultStr(wsNS, s.cfg.DefaultAtespace), map[string]bool{}
	keep := func(n string) bool {
		return keepBase != "" && (n == keepBase || (strings.HasPrefix(n, keepBase+"-") && workspace.ResourceSuffixRegexp.MatchString(strings.TrimPrefix(n, keepBase+"-"))))
	}
	if resp, err := s.ax.ListWorkspaces(ctx, wsNS); err == nil {
		eachAXItem(resp, "workspaces", func(_ map[string]any, name string) {
			if name != "" && workspace.IsForTemplate(name, templateID) && !keep(name) {
				_ = s.ax.DeleteWorkspace(ctx, wsNS, name)
				deleted[name] = true
			}
		})
	}
	for _, cand := range []string{"ws-tpl-" + templateID, workspace.SystemNameForResources("ws-tpl-"+templateID, s.defaultTaskCPU(), s.defaultTaskMemory())} {
		if !deleted[cand] && !keep(cand) {
			_ = s.ax.DeleteWorkspace(ctx, wsNS, cand)
		}
	}
}

func (s *HubService) resolveSkillsByIDs(ctx context.Context, tenant string, skillIDs []string, inline []domain.TemplateSkill) ([]domain.TemplateSkill, []string) {
	if len(skillIDs) == 0 {
		return inline, nil
	}
	seenName, merged, resolvedIDs := map[string]int{}, make([]domain.TemplateSkill, 0, len(skillIDs)+len(inline)), []string(nil)
	add := func(sk domain.TemplateSkill) {
		if n, c := strings.TrimSpace(sk.Name), strings.TrimSpace(sk.Content); n != "" && c != "" {
			item := domain.TemplateSkill{Name: n, Content: c, BundleURL: strings.TrimSpace(sk.BundleURL)}
			if idx, ok := seenName[strings.ToLower(n)]; ok {
				merged[idx] = item
			} else {
				seenName[strings.ToLower(n)], merged = len(merged), append(merged, item)
			}
		}
	}
	if s.meta != nil {
		uniq := dedupeTrimStrings(skillIDs)
		skillMap := s.fetchSkillsByIDs(ctx, uniq)
		for _, id := range uniq {
			if sk, ok := skillMap[id]; ok && s.canBindTenantResource(tenant, sk.TenantID, sk.IsShared) {
				resolvedIDs = append(resolvedIDs, sk.ID)
				add(domain.TemplateSkill{Name: sk.Slug, Content: sk.Content, BundleURL: s.SkillBundleDownloadURL(sk.BundleURL)})
			}
		}
	}
	for _, sk := range inline {
		add(sk)
	}
	return merged, resolvedIDs
}

func (s *HubService) resolveMCPBindingsToJSON(ctx context.Context, tenant string, bindings []domain.MCPBinding, baseMCPJSON string) (string, []domain.MCPBinding, error) {
	if len(bindings) == 0 {
		return baseMCPJSON, nil, nil
	}
	merged := map[string]any{}
	if trimmed := strings.TrimSpace(baseMCPJSON); trimmed != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
			return "", nil, errInvalid("mcp_json 格式不合法: %v", err)
		}
		maps.Copy(merged, pick(asMap(raw["mcpServers"]) != nil, asMap(raw["mcpServers"]), raw))
	}
	var resolved []domain.MCPBinding
	if s.meta != nil {
		mcpIDs := make([]string, 0, len(bindings))
		for _, bind := range bindings {
			mcpIDs = append(mcpIDs, bind.MCPID)
		}
		mcpMap, seenID := s.fetchMCPServersByIDs(ctx, mcpIDs), map[string]bool{}
		for _, bind := range bindings {
			if mid := strings.TrimSpace(bind.MCPID); mid != "" && !seenID[mid] {
				if m, ok := mcpMap[mid]; ok && m.Enabled && s.canBindTenantResource(tenant, m.TenantID, m.IsShared) {
					seenID[m.ID] = true
					cleanAllowed := dedupeTrimStrings(bind.AllowedTools)
					srv := s.buildSandboxMCPServer(ctx, m, intersectAllowlists(m.DefaultAllowedTools, cleanAllowed))
					resolved = append(resolved, domain.MCPBinding{MCPID: m.ID, AllowedTools: cleanAllowed})
					entry := map[string]any{"type": srv.Transport}
					mapSetIf(entry, "command", srv.Transport == "stdio", srv.Command)
					mapSetIf(entry, "args", srv.Transport == "stdio" && len(srv.Args) > 0, srv.Args)
					mapSetIf(entry, "env", srv.Transport == "stdio" && len(srv.Env) > 0, srv.Env)
					mapSetIf(entry, "url", srv.Transport != "stdio", srv.Endpoint)
					mapSetIf(entry, "headers", srv.Transport != "stdio" && len(srv.Headers) > 0, srv.Headers)
					mapSetIf(entry, "allowed_tools", len(srv.AllowedTools) > 0, srv.AllowedTools)
					merged[m.Slug] = entry
				}
			}
		}
	}
	if len(merged) == 0 {
		return "", resolved, nil
	}
	rawOut, err := json.Marshal(map[string]any{"mcpServers": merged})
	return string(rawOut), resolved, err
}
