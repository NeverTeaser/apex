package config

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

type Config struct {
	ListenAddr                       string        `mapstructure:"listen_addr"`
	LogFormat                        string        `mapstructure:"log_format"`
	BrandName                        string        `mapstructure:"brand_name"`
	AXServerAddr                     string        `mapstructure:"ax_server_addr"`
	PlatformHost                     string        `mapstructure:"platform_bridge_host"`
	PlatformPort                     int           `mapstructure:"platform_bridge_port"`
	BridgeBinaryPath                 string        `mapstructure:"bridge_binary_path"`
	BridgeToken                      string        `mapstructure:"bridge_token"`
	DefaultImage                     string        `mapstructure:"default_workspace_image"`
	OMPImage                         string        `mapstructure:"omp_workspace_image"`
	PiImage                          string        `mapstructure:"pi_workspace_image"`
	DefaultTaskCPU                   string        `mapstructure:"default_task_cpu"`
	DefaultTaskMemory                string        `mapstructure:"default_task_memory"`
	DefaultAtespace                  string        `mapstructure:"default_atespace"`
	DefaultGatewayName               string        `mapstructure:"default_gateway_name"`
	DefaultSecret                    string        `mapstructure:"default_ai_secret"`
	DefaultAIBaseURL                 string        `mapstructure:"default_ai_base_url"`
	DefaultModel                     string        `mapstructure:"default_ai_model"`
	ExtraDefaultEgressHosts          []string      `mapstructure:"extra_default_egress_hosts"`
	EgressAliasDomain                string        `mapstructure:"egress_alias_domain"`
	MinIOEndpoint                    string        `mapstructure:"minio_endpoint"`
	MinIOBucket                      string        `mapstructure:"minio_bucket"`
	MinIOAccessKey                   string        `mapstructure:"minio_access_key"`
	MinIOSecretKey                   string        `mapstructure:"minio_secret_key"`
	PostgresDSN                      string        `mapstructure:"database_url"`
	DatabaseMaxOpenConns             int           `mapstructure:"database_max_open_conns"`
	RedisURL                         string        `mapstructure:"redis_url"`
	DirectMaxConcurrentRuns          int           `mapstructure:"direct_max_concurrent_runs"`
	LazySandboxIdleSeconds           int           `mapstructure:"lazy_sandbox_idle_seconds"`
	LazySandboxPersistentIdleSeconds int           `mapstructure:"lazy_sandbox_persistent_idle_seconds"`
	LazySandboxWarmPoolSize          int           `mapstructure:"lazy_sandbox_warm_pool_size"`
	AutoSuspendIdleSeconds           int           `mapstructure:"auto_suspend_idle_seconds"`
	AutoSuspendIdle                  time.Duration `mapstructure:"auto_suspend_idle"`
	DataRetentionDays                int           `mapstructure:"data_retention_days"`
	DefaultTenantRPM                 int           `mapstructure:"default_tenant_rpm"`
	MetricsEnabled                   bool          `mapstructure:"metrics_enabled"`
	MetricsToken                     string        `mapstructure:"metrics_token"`
	OTLPEndpoint                     string        `mapstructure:"otel_exporter_otlp_endpoint"`
	OTLPServiceName                  string        `mapstructure:"otel_service_name"`
	OTLPHeaders                      string        `mapstructure:"otel_exporter_otlp_headers"`
	HAMode                           string        `mapstructure:"ha_mode"`
	AdminUsername                    string        `mapstructure:"admin_username"`
	AdminPassword                    string        `mapstructure:"admin_password"`
}

var cfgDefaults = map[string]any{
	"listen_addr": ":8080", "log_format": "text", "brand_name": "Apex", "ax_server_addr": "ax-server.ax-system.svc:8080",
	"platform_bridge_host": "ax-platform.ax-system.svc.cluster.local", "platform_bridge_port": 8080,
	"bridge_binary_path": "/app/bin/agent-bridge", "bridge_token": "",
	"default_workspace_image": "ghcr.io/google/ax/ax-runner@sha256:0937ebe5ad2d8db6bb25e88ded44d2d65de1b1bd8f0a9a97c6bb3787407d9947",
	"omp_workspace_image":     "ghcr.io/neverteaser/apex-omp-runner:latest", "pi_workspace_image": "ghcr.io/neverteaser/apex-pi-runner:latest",
	"default_task_cpu": "2", "default_task_memory": "2Gi", "default_atespace": "default", "default_gateway_name": "platform-ai-gw",
	"default_ai_secret": "platform-ai-creds", "default_ai_base_url": "https://api.openai.com/v1", "default_ai_model": "gpt-4o-mini",
	"extra_default_egress_hosts": []string(nil), "egress_alias_domain": "egress.apex.local",
	"minio_endpoint": "http://ax-minio.ax-system.svc.cluster.local:9000", "minio_bucket": "ax-artifacts",
	"minio_access_key": "apexadmin", "minio_secret_key": "", "database_url": "", "database_max_open_conns": 32,
	"redis_url": "", "direct_max_concurrent_runs": 2500, "lazy_sandbox_idle_seconds": 1800, "lazy_sandbox_persistent_idle_seconds": 0, "lazy_sandbox_warm_pool_size": 0,
	"auto_suspend_idle_seconds": 0, "auto_suspend_idle": time.Duration(0), "data_retention_days": 0, "default_tenant_rpm": 0,
	"metrics_enabled": true, "metrics_token": "", "otel_exporter_otlp_endpoint": "", "otel_service_name": "apex-hub", "otel_exporter_otlp_headers": "",
	"ha_mode":        "local",
	"admin_username": "admin", "admin_password": "",
}

func LoadFromEnv() (Config, error) { return Load("") }

func Load(configPath string) (Config, error) {
	v := viper.New()
	for k, def := range cfgDefaults {
		v.SetDefault(k, def)
		_ = v.BindEnv(k, strings.ToUpper(k))
	}
	v.AutomaticEnv()
	if cfgFile := cmp.Or(strings.TrimSpace(configPath), strings.TrimSpace(os.Getenv("APEX_CONFIG_FILE"))); cfgFile != "" {
		v.SetConfigFile(cfgFile)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("read config file %q: %w", cfgFile, err)
		}
	}
	var cfg Config
	if err := v.Unmarshal(&cfg, viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(),
		trimmedStringToSliceHookFunc(),
	))); err != nil {
		return Config{}, fmt.Errorf("unmarshal config: %w", err)
	}
	cfg.normalize()
	return cfg, cfg.Validate()
}

func (c *Config) normalize() {
	rv, rt := reflect.ValueOf(c).Elem(), reflect.TypeOf(*c)
	for i := range rt.NumField() {
		if f := rv.Field(i); f.Kind() == reflect.String {
			tag := rt.Field(i).Tag.Get("mapstructure")
			def, _ := cfgDefaults[tag].(string)
			f.SetString(cmp.Or(strings.TrimSpace(f.String()), def))
		}
	}
	c.LogFormat, c.EgressAliasDomain, c.HAMode = strings.ToLower(c.LogFormat), strings.TrimPrefix(strings.ToLower(c.EgressAliasDomain), "."), strings.ToLower(c.HAMode)
	if c.BridgeToken == "" {
		buf := make([]byte, 24)
		if _, err := rand.Read(buf); err == nil {
			c.BridgeToken = hex.EncodeToString(buf)
		}
	}
	if c.AutoSuspendIdle <= 0 && c.AutoSuspendIdleSeconds > 0 {
		c.AutoSuspendIdle = time.Duration(c.AutoSuspendIdleSeconds) * time.Second
	}
	var cleaned []string
	for _, h := range c.ExtraDefaultEgressHosts {
		if s := strings.TrimSpace(h); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	c.ExtraDefaultEgressHosts = cleaned
}

func (c Config) Validate() error {
	if c.PlatformPort <= 0 || c.PlatformPort > 65535 {
		return fmt.Errorf("invalid PLATFORM_BRIDGE_PORT: %d", c.PlatformPort)
	}
	if strings.TrimSpace(c.AXServerAddr) == "" {
		return fmt.Errorf("AX_SERVER_ADDR must not be empty")
	}
	switch c.HAMode {
	case "", "local":
	case "postgres":
		if strings.TrimSpace(c.PostgresDSN) == "" {
			return fmt.Errorf("HA_MODE=postgres requires DATABASE_URL")
		}
	case "redis":
		if strings.TrimSpace(c.RedisURL) == "" {
			return fmt.Errorf("HA_MODE=redis requires REDIS_URL")
		}
	default:
		return fmt.Errorf("invalid HA_MODE %q (allowed: local, postgres, redis)", c.HAMode)
	}
	return nil
}

func (c Config) BridgeBaseURL() string {
	return fmt.Sprintf("http://%s:%d", c.PlatformHost, c.PlatformPort)
}

func trimmedStringToSliceHookFunc() mapstructure.DecodeHookFuncType {
	return func(f, t reflect.Type, data any) (any, error) {
		if f.Kind() != reflect.String || t != reflect.TypeOf([]string{}) {
			return data, nil
		}
		var out []string
		for p := range strings.SplitSeq(data.(string), ",") {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
}
