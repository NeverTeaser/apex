package service

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestEnvProfileCRUDValidationAndSecretPreservation(t *testing.T) {
	store := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})

	for _, req := range []domain.UpsertEnvProfileRequest{
		{Name: "bad-reserved", Entries: []domain.EnvVarEntry{{Key: "AX_BRIDGE_TOKEN", Value: "hijack"}}},
		{Name: "bad-name", Entries: []domain.EnvVarEntry{{Key: "123_INVALID", Value: "v"}}},
	} {
		if _, err := svc.UpsertEnvProfile(ctx, req); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("expected ErrInvalidArgument for %+v, got %v", req, err)
		}
	}
	created, err := svc.UpsertEnvProfile(ctx, domain.UpsertEnvProfileRequest{
		Name: "prod-env", AutoInject: true, Entries: []domain.EnvVarEntry{{Key: "APP_ENV", Value: "production"}, {Key: "DB_PASS", Value: "s3cr3t!", Secret: true}},
	})
	if err != nil || created.Entries[1].Value != "" || !created.Entries[1].HasValue || !created.Entries[1].Secret {
		t.Fatalf("create env profile: %+v err=%v", created, err)
	}
	if _, err := svc.UpsertEnvProfile(ctx, domain.UpsertEnvProfileRequest{
		ID: created.ID, Name: "prod-env-updated", AutoInject: true, Entries: []domain.EnvVarEntry{{Key: "APP_ENV", Value: "staging"}, {Key: "DB_PASS", Value: "", Secret: true}},
	}); err != nil || store.EnvProfiles[created.ID].Entries[1].Value != "s3cr3t!" {
		t.Fatalf("secret not preserved on blank edit: err=%v stored=%+v", err, store.EnvProfiles[created.ID])
	}
	explicit, err := svc.UpsertEnvProfile(ctx, domain.UpsertEnvProfileRequest{
		Name: "team-override", Entries: []domain.EnvVarEntry{{Key: "APP_ENV", Value: "canary"}, {Key: "CUSTOM_API", Value: "https://internal.svc"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := svc.resolveTaskEnv(ctx, "default", "demo-script-agent", "cli-json", []string{explicit.ID}, map[string]string{"CUSTOM_API": "https://override.svc"})
	if err != nil || resolved.Vars["DB_PASS"] != "s3cr3t!" || resolved.Vars["APP_ENV"] != "canary" || resolved.Vars["CUSTOM_API"] != "https://override.svc" || len(resolved.SecretKeys) != 1 || resolved.SecretKeys[0] != "DB_PASS" {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
	taskMap := map[string]any{"spec": map[string]any{"env": []any{map[string]any{"name": "AX_SECRET_ENV_KEYS", "value": "DB_PASS"}, map[string]any{"name": "DB_PASS", "value": "s3cr3t!"}, map[string]any{"name": "APP_ENV", "value": "canary"}}}}
	maskTaskSecretEnv(taskMap)
	envSlice := taskMap["spec"].(map[string]any)["env"].([]any)
	if envSlice[1].(map[string]any)["value"] != "••••••••" || envSlice[2].(map[string]any)["value"] != "canary" {
		t.Fatalf("maskTaskSecretEnv failed: %+v", envSlice)
	}
}
