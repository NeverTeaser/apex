package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaultsAndEnvOverrides(t *testing.T) {
	for k, v := range map[string]string{
		"APEX_CONFIG_FILE": "", "LISTEN_ADDR": ":9090", "LOG_FORMAT": "JSON", "PLATFORM_BRIDGE_PORT": "8088",
		"DEFAULT_TASK_CPU": "500m", "DEFAULT_TASK_MEMORY": "512Mi", "EXTRA_DEFAULT_EGRESS_HOSTS": " api.example.com, , registry.internal ",
		"EGRESS_ALIAS_DOMAIN": ".Custom.Apex.Local", "AUTO_SUSPEND_IDLE_SECONDS": "120", "BRIDGE_TOKEN": "fixed-token-123",
	} {
		t.Setenv(k, v)
	}
	cfg, err := LoadFromEnv()
	if err != nil || cfg.ListenAddr != ":9090" || cfg.LogFormat != "json" || cfg.PlatformPort != 8088 ||
		cfg.BridgeBaseURL() != "http://ax-platform.ax-system.svc.cluster.local:8088" ||
		cfg.DefaultTaskCPU != "500m" || cfg.DefaultTaskMemory != "512Mi" ||
		len(cfg.ExtraDefaultEgressHosts) != 2 || cfg.ExtraDefaultEgressHosts[0] != "api.example.com" || cfg.ExtraDefaultEgressHosts[1] != "registry.internal" ||
		cfg.EgressAliasDomain != "custom.apex.local" || cfg.AutoSuspendIdle != 120*time.Second || cfg.BridgeToken != "fixed-token-123" {
		t.Fatalf("unexpected cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadYAMLWithEnvPrecedence(t *testing.T) {
	yamlPath := filepath.Join(t.TempDir(), "hub.yaml")
	if err := os.WriteFile(yamlPath, []byte("listen_addr: \":7070\"\nbrand_name: \"ApexYAML\"\ndefault_task_cpu: \"1\"\ndefault_task_memory: \"1Gi\"\nextra_default_egress_hosts:\n  - \"yaml-a.example.com\"\n  - \"yaml-b.example.com\"\nauto_suspend_idle: \"5m\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BRAND_NAME", "ApexEnvOverride")
	cfg, err := Load(yamlPath)
	if err != nil || cfg.ListenAddr != ":7070" || cfg.BrandName != "ApexEnvOverride" ||
		cfg.DefaultTaskCPU != "1" || cfg.DefaultTaskMemory != "1Gi" ||
		len(cfg.ExtraDefaultEgressHosts) != 2 || cfg.ExtraDefaultEgressHosts[0] != "yaml-a.example.com" ||
		cfg.AutoSuspendIdle != 5*time.Minute || len(cfg.BridgeToken) != 48 {
		t.Fatalf("unexpected yaml cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Run("invalid port", func(t *testing.T) {
		t.Setenv("PLATFORM_BRIDGE_PORT", "70000")
		if _, err := LoadFromEnv(); err == nil {
			t.Fatal("expected invalid port error")
		}
	})
	t.Run("invalid ha_mode", func(t *testing.T) {
		t.Setenv("HA_MODE", "redis-invalid")
		if _, err := LoadFromEnv(); err == nil {
			t.Fatal("expected invalid HA_MODE error")
		}
	})
	t.Run("postgres ha_mode requires database_url", func(t *testing.T) {
		t.Setenv("HA_MODE", "postgres")
		t.Setenv("DATABASE_URL", "")
		if _, err := LoadFromEnv(); err == nil {
			t.Fatal("expected error when HA_MODE=postgres without DATABASE_URL")
		}
	})
	t.Run("postgres ha_mode valid with database_url", func(t *testing.T) {
		t.Setenv("HA_MODE", "postgres")
		t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/apex")
		cfg, err := LoadFromEnv()
		if err != nil || cfg.HAMode != "postgres" {
			t.Fatalf("expected valid postgres HA config, got cfg=%+v err=%v", cfg, err)
		}
	})
}

func BenchmarkLoadFromEnv(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		if _, err := LoadFromEnv(); err != nil {
			b.Fatal(err)
		}
	}
}
