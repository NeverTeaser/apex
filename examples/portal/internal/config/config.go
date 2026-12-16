package config

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

type Config struct{ ListenAddr, ApexBaseURL, ApexAPIKey, DefaultTenant, BrandName, Subtitle string }

func (c Config) GuestMode() bool   { return strings.TrimSpace(c.ApexAPIKey) != "" }
func LoadFromEnv() (Config, error) { return Load("") }
func Load(configPath string) (Config, error) {
	specs := [][3]string{
		{"listen_addr", "PORTAL_LISTEN_ADDR", ":8090"},
		{"apex_base_url", "APEX_BASE_URL", "http://ax-platform.ax-system.svc.cluster.local:8080"},
		{"apex_api_key", "APEX_API_KEY", ""},
		{"apex_default_tenant", "APEX_DEFAULT_TENANT", "default"},
		{"brand_name", "PORTAL_BRAND_NAME", "Apex Portal Demo"},
		{"subtitle", "PORTAL_SUBTITLE", "通过 Apex API 构建的第三方智能体门户示例"},
	}
	v := viper.New()
	for _, s := range specs {
		v.SetDefault(s[0], s[2])
		_ = v.BindEnv(s[0], s[1])
	}
	if f := cmp.Or(strings.TrimSpace(configPath), strings.TrimSpace(os.Getenv("PORTAL_CONFIG_FILE"))); f != "" {
		v.SetConfigFile(f)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, fmt.Errorf("read portal config %q: %w", f, err)
		}
	}
	var a [6]string
	for i, s := range specs {
		a[i] = cmp.Or(strings.TrimSpace(v.GetString(s[0])), s[2])
	}
	cfg := Config{a[0], strings.TrimRight(a[1], "/"), a[2], a[3], a[4], a[5]}
	if u := strings.ToLower(cfg.ApexBaseURL); !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return Config{}, fmt.Errorf("invalid apex_base_url %q: must start with http:// or https://", cfg.ApexBaseURL)
	}
	return cfg, nil
}
