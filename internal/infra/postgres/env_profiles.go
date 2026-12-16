package postgres

import (
	"context"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const envProfileCols = `id, tenant_id, name, description, entries_json, auto_inject, target_runners_json, enabled, is_shared, owner_id, owner_username, created_at, updated_at`

func scanEnvProfile(sc rowScanner) (domain.EnvProfile, error) {
	var p domain.EnvProfile
	var entriesRaw, runnersRaw []byte
	err := sc.Scan(&p.ID, &p.TenantID, &p.Name, &p.Description, &entriesRaw, &p.AutoInject, &runnersRaw, &p.Enabled, &p.IsShared, &p.OwnerID, &p.OwnerUsername, &p.CreatedAt, &p.UpdatedAt)
	if err == nil {
		unmarshalSlice(entriesRaw, &p.Entries)
		unmarshalSlice(runnersRaw, &p.TargetRunners)
	}
	return p, err
}

func (s *Store) ListEnvProfiles(ctx context.Context, tenantID string) ([]domain.EnvProfile, error) {
	return queryAll(ctx, s.db, `SELECT `+envProfileCols+` FROM env_profiles WHERE tenant_id=$1 OR is_shared=TRUE ORDER BY auto_inject DESC, is_shared DESC, updated_at DESC`, scanEnvProfile, tenantID)
}
func (s *Store) GetEnvProfile(ctx context.Context, id string) (*domain.EnvProfile, error) {
	return queryOne(ctx, s.db, `SELECT `+envProfileCols+` FROM env_profiles WHERE id=$1`, scanEnvProfile, id)
}
func (s *Store) UpsertEnvProfile(ctx context.Context, p domain.EnvProfile) error {
	p.CreatedAt, p.UpdatedAt = utcOrNow(p.CreatedAt), time.Now().UTC()
	return s.exec(ctx, `INSERT INTO env_profiles (`+envProfileCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT (id) DO UPDATE SET tenant_id=EXCLUDED.tenant_id, name=EXCLUDED.name, description=EXCLUDED.description, entries_json=EXCLUDED.entries_json, auto_inject=EXCLUDED.auto_inject, target_runners_json=EXCLUDED.target_runners_json, enabled=EXCLUDED.enabled, is_shared=EXCLUDED.is_shared, updated_at=EXCLUDED.updated_at`,
		p.ID, p.TenantID, p.Name, p.Description, mustJSONSlice(p.Entries), p.AutoInject, mustJSONSlice(p.TargetRunners), p.Enabled, p.IsShared, p.OwnerID, p.OwnerUsername, p.CreatedAt, p.UpdatedAt)
}
func (s *Store) DeleteEnvProfile(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM env_profiles WHERE id=$1`, id)
}
