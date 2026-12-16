package config

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

type (
	ModelConfig struct {
		BaseURL, DirectBaseURL, APIKey, Model, Protocol, AuthHeaderMode string
		ContextWindow, MaxTokens                                        int
		ReasoningOverride                                               *bool
	}
	CollabConfig struct {
		Enabled                                                      bool
		TeamID, CallerAgentID, CallerAgentName, ParentRunID, TraceID string
		CallDepth                                                    int
		AllowedAgents                                                []string
		AllowedSet                                                   map[string]bool
	}
	Config struct {
		PlatformURL, TaskName, Atespace, BridgeToken, WorkspaceDir  string
		Runner, SystemPrompt, CLICommand                            string
		MaxSteps                                                    int
		Offline, WebSearch                                          bool
		OMPBin, PIBin, MCPJSON, SkillsJSON, ToolMode, EgressIPHints string
		EnabledTools                                                []string
		ApprovalTools                                               []string
		ToolPermissions                                             map[string]string
		Model                                                       ModelConfig
		Collab                                                      CollabConfig
	}
)

const envSpecTable = `platform_url=http://ax-platform.ax-system.svc.cluster.local:8080|AX_PLATFORM_URL task_name=unknown-task|AX_TASK_NAME atespace=default|AX_ATESPACE bridge_token=|AX_BRIDGE_TOKEN workspace_dir=/workspace|AX_WORKSPACE_DIR runner=builtin-react|AGENT_RUNNER system_prompt=|AGENT_SYSTEM_PROMPT cli_command=|AGENT_CLI_CMD max_steps=30|AX_MAX_STEPS offline=|AGENT_OFFLINE|OMP_OFFLINE|PI_OFFLINE web_search=|AI_WEB_SEARCH omp_bin=|OMP_BIN pi_bin=|PI_BIN mcp_json=|AX_MCP_JSON skills_json=|AX_SKILLS_JSON tool_mode=|AX_TOOL_MODE enabled_tools=|AX_ENABLED_TOOLS approval_tools=|AX_APPROVAL_TOOLS tool_permissions=|AX_TOOL_PERMISSIONS egress_ip_hints=|AX_EGRESS_IP_HINTS ai_base_url=https://api.openai.com/v1|AI_BASE_URL openai_api_key=placeholder|OPENAI_API_KEY ai_model=gpt-4o-mini|AI_MODEL ai_api_protocol=openai-completions|AI_API_PROTOCOL ai_auth_header_mode=bearer|AI_AUTH_HEADER_MODE ai_context_window=0|AI_CONTEXT_WINDOW ai_max_tokens=16384|AI_MAX_TOKENS ai_reasoning=|AI_REASONING enable_collab=|AX_ENABLE_COLLAB team_id=|AX_TEAM_ID caller_agent_id=|AX_CALLER_AGENT_ID caller_agent_name=|AX_CALLER_AGENT_NAME call_depth=0|AX_CALL_DEPTH allowed_collab_agents=|AX_ALLOWED_COLLAB_AGENTS|AX_COLLAB_ALLOWED_AGENTS parent_run_id=|AX_PARENT_RUN_ID trace_id=|AX_TRACE_ID`

func (m ModelConfig) EffectiveBaseURLForWebSearch(ws bool) string {
	if !ws && strings.TrimSpace(m.DirectBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(m.DirectBaseURL), "/")
	}
	return strings.TrimRight(strings.TrimSpace(m.BaseURL), "/")
}
func (m ModelConfig) EffectiveReasoning(fb bool) bool {
	if m.ReasoningOverride != nil {
		return *m.ReasoningOverride
	}
	return fb
}
func LoadFromEnv() (Config, error) { return Load("") }
func Load(configPath string) (Config, error) {
	v := viper.New()
	for _, tok := range strings.Fields(envSpecTable) {
		k, rest, _ := strings.Cut(tok, "=")
		parts := strings.Split(rest, "|")
		v.SetDefault(k, parts[0])
		_ = v.BindEnv(append([]string{k}, parts[1:]...)...)
	}
	v.AutomaticEnv()
	if f := cmp.Or(strings.TrimSpace(configPath), strings.TrimSpace(os.Getenv("AX_BRIDGE_CONFIG_FILE"))); f != "" {
		v.SetConfigFile(f)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("read bridge config file %q: %w", f, err)
		}
	}
	gs := func(k string) string { return strings.TrimSpace(v.GetString(k)) }
	offline, ok := parseBool(gs("offline"))
	if !ok {
		offline = true
	}
	webSearch, ok := parseBool(gs("web_search"))
	if !ok {
		webSearch = !offline
	}
	rp := strings.ToLower(gs("ai_api_protocol"))
	proto := cmp.Or(map[string]string{"": "openai-completions", "openai": "openai-completions", "anthropic": "anthropic-messages", "messages": "anthropic-messages", "responses": "openai-responses"}[rp], rp)
	ctxWin, maxTok, maxSteps := v.GetInt("ai_context_window"), cmp.Or(max(v.GetInt("ai_max_tokens"), 0), 16384), v.GetInt("max_steps")
	if ctxWin <= 0 {
		ctxWin = map[bool]int{true: 200000, false: 131072}[proto == "anthropic-messages"]
	}
	if maxSteps < 1 || maxSteps > 100 {
		maxSteps = 30
	}
	var reasoningPtr *bool
	if b, ok := parseBool(gs("ai_reasoning")); ok {
		reasoningPtr = &b
	}
	enableCollab, _ := parseBool(gs("enable_collab"))
	var allowedList []string
	var allowedSet map[string]bool
	if items := splitCSV(gs("allowed_collab_agents")); len(items) > 0 && !strings.Contains(","+strings.Join(items, ",")+",", ",*,") {
		allowedList, allowedSet = items, make(map[string]bool, len(items))
		for _, it := range items {
			allowedSet[strings.ToLower(it)] = true
		}
	}
	return Config{
		PlatformURL: strings.TrimRight(cmp.Or(gs("platform_url"), "http://ax-platform.ax-system.svc.cluster.local:8080"), "/"),
		TaskName:    cmp.Or(gs("task_name"), "unknown-task"), Atespace: cmp.Or(gs("atespace"), "default"),
		BridgeToken: gs("bridge_token"), WorkspaceDir: cmp.Or(gs("workspace_dir"), "/workspace"),
		Runner: cmp.Or(gs("runner"), "builtin-react"), SystemPrompt: gs("system_prompt"), CLICommand: gs("cli_command"),
		MaxSteps: maxSteps, Offline: offline, WebSearch: webSearch, OMPBin: gs("omp_bin"), PIBin: gs("pi_bin"),
		MCPJSON: gs("mcp_json"), SkillsJSON: gs("skills_json"), ToolMode: strings.ToLower(gs("tool_mode")),
		EnabledTools: splitCSV(gs("enabled_tools")), ApprovalTools: splitCSV(gs("approval_tools")), ToolPermissions: parseToolPermissions(gs("tool_permissions")), EgressIPHints: gs("egress_ip_hints"),
		Model: ModelConfig{
			BaseURL: strings.TrimRight(cmp.Or(gs("ai_base_url"), "https://api.openai.com/v1"), "/"),
			APIKey:  cmp.Or(gs("openai_api_key"), "placeholder"), Model: cmp.Or(gs("ai_model"), "gpt-4o-mini"),
			Protocol: proto, AuthHeaderMode: map[bool]string{true: "x-api-key", false: "bearer"}[strings.EqualFold(gs("ai_auth_header_mode"), "x-api-key")],
			ContextWindow: ctxWin, MaxTokens: maxTok, ReasoningOverride: reasoningPtr,
		},
		Collab: CollabConfig{
			Enabled: enableCollab, TeamID: gs("team_id"), CallerAgentID: gs("caller_agent_id"),
			CallerAgentName: gs("caller_agent_name"), CallDepth: v.GetInt("call_depth"),
			AllowedAgents: allowedList, AllowedSet: allowedSet, ParentRunID: gs("parent_run_id"), TraceID: gs("trace_id"),
		},
	}, nil
}
func splitCSV(raw string) (out []string) {
	for _, p := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}
func parseToolPermissions(raw string) map[string]string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	out := map[string]string{}
	if strings.HasPrefix(s, "{") {
		var m map[string]string
		if json.Unmarshal([]byte(s), &m) == nil {
			for k, v := range m {
				if kk, vv := strings.TrimSpace(k), strings.ToLower(strings.TrimSpace(v)); kk != "" && vv != "" {
					out[kk] = vv
				}
			}
			if len(out) > 0 {
				return out
			}
			return nil
		}
	}
	for _, entry := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			k, v, ok = strings.Cut(entry, ":")
		}
		if ok {
			if kk, vv := strings.TrimSpace(k), strings.ToLower(strings.TrimSpace(v)); kk != "" && vv != "" {
				out[kk] = vv
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func parseBool(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "":
		return false, false
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	}
	b, err := strconv.ParseBool(s)
	return b, err == nil
}
