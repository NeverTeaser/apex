package config

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/testutil"
)

func setEnvs(t *testing.T, kv map[string]string) {
	for k, v := range kv {
		t.Setenv(k, v)
	}
}
func TestBridgeConfigDefaultsAndFallbacks(t *testing.T) {
	setEnvs(t, map[string]string{"AX_BRIDGE_CONFIG_FILE": "", "AGENT_OFFLINE": "", "OMP_OFFLINE": "", "PI_OFFLINE": "", "AI_WEB_SEARCH": "", "AI_API_PROTOCOL": "", "AI_REASONING": ""})
	if cfg, err := LoadFromEnv(); err != nil || cfg.Runner != "tool-exec" || cfg.MaxSteps != 0 || !cfg.Offline || cfg.WebSearch || cfg.Model.Protocol != "openai-completions" || cfg.Model.ContextWindow != 131072 || !cfg.Model.EffectiveReasoning(true) || cfg.Model.EffectiveReasoning(false) {
		t.Fatalf("unexpected defaults: err=%v cfg=%+v", err, cfg)
	}
}
func TestBridgeConfigEnvAliasesAndAnthropic(t *testing.T) {
	setEnvs(t, map[string]string{"AGENT_OFFLINE": "", "OMP_OFFLINE": "false", "AI_WEB_SEARCH": "", "AI_API_PROTOCOL": "anthropic", "AI_AUTH_HEADER_MODE": "x-api-key", "AI_REASONING": "true", "AX_MAX_STEPS": "45", "AX_ENABLE_COLLAB": "yes", "AX_ALLOWED_COLLAB_AGENTS": "agt-1, task-a "})
	cfg, err := LoadFromEnv()
	setEnvs(t, map[string]string{"AGENT_OFFLINE": "true", "AI_WEB_SEARCH": "true"})
	cfg2, err2 := LoadFromEnv()
	if err != nil || err2 != nil || cfg.Offline || !cfg.WebSearch || cfg.Model.Protocol != "anthropic-messages" || cfg.Model.ContextWindow != 200000 || cfg.Model.AuthHeaderMode != "x-api-key" || !cfg.Model.EffectiveReasoning(false) || cfg.MaxSteps != 45 || !cfg.Collab.Enabled || !cfg.Collab.AllowedSet["agt-1"] || !cfg.Collab.AllowedSet["task-a"] || !cfg2.Offline || !cfg2.WebSearch {
		t.Fatalf("alias/anthropic failed: %v %v %+v %+v", err, err2, cfg, cfg2)
	}
}
func TestBridgeConfigDescriptionFallback(t *testing.T) {
	setEnvs(t, map[string]string{"AGENT_SYSTEM_PROMPT": "", "AGENT_DESCRIPTION": "负责车型数据查询"})
	cfg, err := LoadFromEnv()
	if err != nil || cfg.SystemPrompt != "负责车型数据查询" {
		t.Fatalf("expected description fallback when prompt empty: err=%v got=%q", err, cfg.SystemPrompt)
	}
	setEnvs(t, map[string]string{"AGENT_SYSTEM_PROMPT": "自定义系统提示词", "AGENT_DESCRIPTION": "负责车型数据查询"})
	cfg2, err := LoadFromEnv()
	if err != nil || cfg2.SystemPrompt != "自定义系统提示词" {
		t.Fatalf("expected explicit prompt to take precedence: err=%v got=%q", err, cfg2.SystemPrompt)
	}
	setEnvs(t, map[string]string{"AGENT_SYSTEM_PROMPT": "", "AGENT_DESCRIPTION": "Managed AI agent sandbox hosted on AX Agent Hub."})
	cfg3, err := LoadFromEnv()
	if err != nil || cfg3.SystemPrompt != "" {
		t.Fatalf("expected generic placeholder to be ignored: err=%v got=%q", err, cfg3.SystemPrompt)
	}
}
func TestBridgeConfigYAMLFileAndEnvOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bridge.yaml")
	_ = os.WriteFile(p, []byte("runner: pi\nmax_steps: 20\nai_model: yaml-model\n"), 0o644)
	t.Setenv("AI_MODEL", "env-model")
	if cfg, err := Load(p); err != nil || cfg.Runner != "pi" || cfg.MaxSteps != 20 || cfg.Model.Model != "env-model" {
		t.Fatalf("yaml+env failed: err=%v cfg=%+v", err, cfg)
	}
}
func TestProp_BUG14_EffectiveBaseURLForWebSearch(t *testing.T) {
	mk := func(rng *rand.Rand) string {
		return strings.Repeat(" ", rng.Intn(3)) + "https://" + testutil.RandIdent(rng, 3, 10) + ".example/v1" + strings.Repeat("/", rng.Intn(4))
	}
	testutil.Check(t, "BUG-14 EffectiveBaseURLForWebSearch", 314, 150, func(rng *rand.Rand) [3]string {
		return [3]string{mk(rng), []string{"", "   ", mk(rng)}[rng.Intn(3)], []string{"0", "1"}[rng.Intn(2)]}
	}, nil, func(in [3]string) error {
		ws := in[2] == "1"
		got, want := (ModelConfig{BaseURL: in[0], DirectBaseURL: in[1]}).EffectiveBaseURLForWebSearch(ws), strings.TrimRight(strings.TrimSpace(in[0]), "/")
		if !ws && strings.TrimSpace(in[1]) != "" {
			want = strings.TrimRight(strings.TrimSpace(in[1]), "/")
		}
		if got != want || strings.HasSuffix(got, "/") {
			return fmt.Errorf("ws=%v in=%q got=%q want=%q", ws, in, got, want)
		}
		return nil
	})
}
func BenchmarkBridgeConfigLoad(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		if _, err := LoadFromEnv(); err != nil {
			b.Fatal(err)
		}
	}
}
