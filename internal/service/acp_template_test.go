package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestACPTemplateRegistrationTaskCreationAndCollab(t *testing.T) {
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:     domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
		AuthType: "session",
		Scopes:   []string{"*"},
	})
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{}}
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default",
		DefaultImage:    "registry.example.test:5000/agent-runtime@sha256:base",
	}, axFake, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	// 1. Builtin templates include "acp".
	tpls := svc.ListTemplates(ctx)
	if !slices.ContainsFunc(tpls, func(tpl domain.AgentTemplate) bool { return tpl.ID == "acp" && tpl.Builtin }) {
		t.Fatalf("expected builtin acp template in ListTemplates: %+v", tpls)
	}

	// 2. RegisterTemplate rejects missing command when base_runner=acp.
	if _, err := svc.RegisterTemplate(ctx, domain.AgentTemplate{
		ID:         "opencode-missing-cmd",
		Name:       "OpenCode",
		BaseRunner: "acp",
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for acp template without command, got %v", err)
	}

	// 3. RegisterTemplate succeeds for a custom OpenCode ACP template.
	const openCodeImg = "registry.example.test:5000/opencode@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tpl, err := svc.RegisterTemplate(ctx, domain.AgentTemplate{
		ID:         "opencode",
		Name:       "OpenCode ACP",
		BaseRunner: "acp",
		Command:    "opencode acp",
		Image:      openCodeImg,
		MCPJSON:    `{"mcpServers":{"docs":{"command":"npx","args":["-y","@modelcontextprotocol/server-filesystem","/workspace"]}}}`,
	})
	if err != nil {
		t.Fatalf("RegisterTemplate(opencode) failed: %v", err)
	}
	if tpl.BaseRunner != "acp" || tpl.Command != "opencode acp" || tpl.DefaultImage != openCodeImg {
		t.Fatalf("unexpected registered acp template: %+v", tpl)
	}

	// 4. CreateTask rejects direct runner=acp without cli_command.
	autoResume := false
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
		Name: "raw-acp-no-cmd", Runner: "acp", GatewayName: "platform-ai-gw", AutoResume: &autoResume,
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for runner=acp without cli_command, got %v", err)
	}

	// 5. CreateTask succeeds with registered custom ACP template ("opencode") and wires AGENT_RUNNER=acp + AGENT_CLI_CMD.
	axFake.existingWS = map[string]any{"metadata": map[string]any{"name": tpl.DefaultWorkspace + "-500m-1gi"}}
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
		Name: "opencode-bad-perm", Runner: "opencode", GatewayName: "platform-ai-gw",
		ToolPermissions: map[string]string{"run_shell": "maybe"}, AutoResume: &autoResume,
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for invalid tool_permissions value, got %v", err)
	}
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
		Name:            "opencode-dev",
		Runner:          "opencode",
		GatewayName:     "platform-ai-gw",
		CPULimit:        "500m",
		MemoryLimit:     "1Gi",
		ApprovalTools:   []string{"run_shell"},
		ToolPermissions: map[string]string{"run_shell": "ask", "write_file": "deny"},
		AutoResume:      &autoResume,
	}); err != nil {
		t.Fatalf("CreateTask(opencode) failed: %v", err)
	}
	envMap := map[string]string{}
	for _, raw := range axFake.lastTask["spec"].(map[string]any)["env"].([]any) {
		m := raw.(map[string]any)
		envMap[m["name"].(string)] = m["value"].(string)
	}
	if envMap["AGENT_RUNNER"] != "acp" || envMap["AGENT_CLI_CMD"] != "opencode acp" || envMap["AX_APPROVAL_TOOLS"] != "run_shell" || envMap["AX_TOOL_PERMISSIONS"] != `{"run_shell":"ask","write_file":"deny"}` {
		t.Fatalf("unexpected task env for acp template: %+v", envMap)
	}
	if envMap["AX_MCP_JSON"] == "" {
		t.Fatalf("expected AX_MCP_JSON to be inherited from acp template")
	}

	// 6. ListCollabAgents hides raw unconfigured "acp" builtin template, while exposing registered "opencode".
	cards := svc.ListCollabAgents(ctx, "default", "", "", "")
	found := map[string]bool{}
	for _, c := range cards {
		found[c.ID] = true
	}
	if found["acp"] || found["cli-json"] {
		t.Fatalf("expected raw unconfigured acp/cli-json hidden from collab cards: %+v", found)
	}
	if !found["opencode"] {
		t.Fatalf("expected configured custom acp template 'opencode' in collab cards: %+v", found)
	}
}
