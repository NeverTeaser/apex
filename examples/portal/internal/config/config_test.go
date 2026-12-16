package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndEnvOverride(t *testing.T) {
	for k, v := range map[string]string{"PORTAL_LISTEN_ADDR": ":9090", "APEX_BASE_URL": "http://127.0.0.1:30080/", "APEX_API_KEY": "kak_public_demo", "PORTAL_BRAND_NAME": "星辰助手"} {
		t.Setenv(k, v)
	}
	if cfg, err := LoadFromEnv(); err != nil || cfg.ListenAddr != ":9090" || cfg.ApexBaseURL != "http://127.0.0.1:30080" || !cfg.GuestMode() || cfg.BrandName != "星辰助手" {
		t.Fatalf("unexpected portal config: %+v err=%v", cfg, err)
	}
}
func TestLoadFromYAMLFileAndValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "portal.yaml")
	wErr := os.WriteFile(p, []byte("listen_addr: ':8091'\napex_base_url: 'https://apex.internal'\nbrand_name: 'Public AI'\n"), 0o644)
	if cfg, err := Load(p); wErr != nil || err != nil || cfg.ListenAddr != ":8091" || cfg.ApexBaseURL != "https://apex.internal" || cfg.GuestMode() {
		t.Fatalf("unexpected yaml config: %+v err=%v/%v", cfg, wErr, err)
	}
	t.Setenv("APEX_BASE_URL", "ftp://invalid")
	if _, err := LoadFromEnv(); err == nil {
		t.Fatal("expected invalid scheme validation error")
	}
}
