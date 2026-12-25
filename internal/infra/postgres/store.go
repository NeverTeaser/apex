package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	// Register pgx stdlib driver for database/sql.
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/NeverTeaser/apex/internal/domain"
)

//go:embed migrations/*.sql
var embedMigrations embed.FS

// Store implements HubService's MetadataStore backed by PostgreSQL + Goose migrations.
type Store struct {
	db           *sql.DB
	dsn          string
	migrationVer atomic.Int64 // stores version+1; 0 means uncached
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	return OpenWithMaxConns(ctx, dsn, 32)
}

func OpenWithMaxConns(ctx context.Context, dsn string, maxOpen int) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	if maxOpen <= 0 {
		maxOpen = 32
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(min(maxOpen, max(16, maxOpen/2)))
	db.SetConnMaxLifetime(30 * time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	s := &Store{db: db, dsn: dsn}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}
func (s *Store) gooseProvider() (*goose.Provider, error) {
	sub, err := fs.Sub(embedMigrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("sub migrations fs: %w", err)
	}
	return goose.NewProvider(goose.DialectPostgres, s.db, sub)
}
func (s *Store) cacheMigrationVer(ctx context.Context, p *goose.Provider) (int64, error) {
	v, err := p.GetDBVersion(ctx)
	if err != nil {
		s.migrationVer.Store(0)
		return 0, err
	}
	if v >= 0 {
		s.migrationVer.Store(v + 1)
	}
	return v, nil
}
func (s *Store) Migrate(ctx context.Context) error {
	provider, err := s.gooseProvider()
	if err != nil {
		return fmt.Errorf("init goose provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	_, _ = s.cacheMigrationVer(ctx, provider)
	return nil
}
func (s *Store) CurrentMigrationVersion(ctx context.Context) (int64, error) {
	if v := s.migrationVer.Load(); v > 0 {
		return v - 1, nil
	}
	provider, err := s.gooseProvider()
	if err != nil {
		return 0, err
	}
	return s.cacheMigrationVer(ctx, provider)
}

// --- Custom Agent Templates & User Workspaces ---

func (s *Store) ListTemplates(ctx context.Context) ([]domain.AgentTemplate, error) {
	return queryAll(ctx, s.db, `SELECT id, name, badge, description, base_runner, image, default_image, default_workspace, default_model, command, system_prompt, mcp_json, skills_json, files_json, tenant_id, is_shared, owner_id, owner_username, created_at FROM agent_templates ORDER BY created_at ASC`,
		func(sc rowScanner) (domain.AgentTemplate, error) {
			var t domain.AgentTemplate
			var skillsRaw, filesRaw []byte
			var createdAt time.Time
			err := sc.Scan(&t.ID, &t.Name, &t.Badge, &t.Description, &t.BaseRunner, &t.Image, &t.DefaultImage, &t.DefaultWorkspace, &t.DefaultModel, &t.Command, &t.SystemPrompt, &t.MCPJSON, &skillsRaw, &filesRaw, &t.TenantID, &t.IsShared, &t.OwnerID, &t.OwnerUsername, &createdAt)
			if err == nil {
				unmarshalJSON(skillsRaw, &t.Skills)
				unmarshalJSON(filesRaw, &t.Files)
				t.CreatedAt, t.Builtin = &createdAt, false
			}
			return t, err
		})
}
func (s *Store) UpsertTemplate(ctx context.Context, t domain.AgentTemplate) error {
	createdAt := time.Now().UTC()
	if t.CreatedAt != nil && !t.CreatedAt.IsZero() {
		createdAt = t.CreatedAt.UTC()
	}
	return s.exec(ctx, `INSERT INTO agent_templates (id, name, badge, description, base_runner, image, default_image, default_workspace, default_model, command, system_prompt, mcp_json, skills_json, files_json, tenant_id, is_shared, owner_id, owner_username, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,NOW()) ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, badge=EXCLUDED.badge, description=EXCLUDED.description, base_runner=EXCLUDED.base_runner, image=EXCLUDED.image, default_image=EXCLUDED.default_image, default_workspace=EXCLUDED.default_workspace, default_model=EXCLUDED.default_model, command=EXCLUDED.command, system_prompt=EXCLUDED.system_prompt, mcp_json=EXCLUDED.mcp_json, skills_json=EXCLUDED.skills_json, files_json=EXCLUDED.files_json, tenant_id=CASE WHEN EXCLUDED.tenant_id<>'' THEN EXCLUDED.tenant_id ELSE agent_templates.tenant_id END, is_shared=EXCLUDED.is_shared, owner_id=CASE WHEN EXCLUDED.owner_id<>'' THEN EXCLUDED.owner_id ELSE agent_templates.owner_id END, owner_username=CASE WHEN EXCLUDED.owner_username<>'' THEN EXCLUDED.owner_username ELSE agent_templates.owner_username END, updated_at=NOW()`,
		t.ID, t.Name, t.Badge, t.Description, t.BaseRunner, t.Image, t.DefaultImage, t.DefaultWorkspace, t.DefaultModel, t.Command, t.SystemPrompt, t.MCPJSON, mustJSONSlice(t.Skills), mustJSONSlice(t.Files), t.TenantID, t.IsShared, t.OwnerID, t.OwnerUsername, createdAt)
}
func (s *Store) DeleteTemplate(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM agent_templates WHERE id=$1`, id)
}
func (s *Store) ListUserWorkspaces(ctx context.Context, atespace string) ([]domain.UserWorkspaceRecord, error) {
	return queryAll(ctx, s.db, `SELECT atespace, name, description, gateway_name, base_runner, image, cpu_limit, memory_limit, agents_md, git_repos_json, upload_bundles_json, setup_commands_json, startup_script, env_profile_ids_json, mounts_json, files_json, owner_id, owner_username, created_at FROM user_workspaces WHERE atespace=$1 ORDER BY created_at DESC`,
		func(sc rowScanner) (domain.UserWorkspaceRecord, error) {
			var w domain.UserWorkspaceRecord
			var gitRaw, bundlesRaw, cmdsRaw, envProfRaw, mountsRaw, filesRaw []byte
			err := sc.Scan(&w.Atespace, &w.Name, &w.Description, &w.GatewayName, &w.BaseRunner, &w.Image, &w.CPULimit, &w.MemoryLimit, &w.AgentsMD, &gitRaw, &bundlesRaw, &cmdsRaw, &w.StartupScript, &envProfRaw, &mountsRaw, &filesRaw, &w.OwnerID, &w.OwnerUsername, &w.CreatedAt)
			if err == nil {
				unmarshalJSON(gitRaw, &w.GitRepos)
				unmarshalJSON(bundlesRaw, &w.UploadBundles)
				unmarshalJSON(cmdsRaw, &w.SetupCommands)
				unmarshalSlice(envProfRaw, &w.EnvProfileIDs)
				unmarshalJSON(mountsRaw, &w.Mounts)
				unmarshalJSON(filesRaw, &w.Files)
			}
			return w, err
		}, atespace)
}
func (s *Store) UpsertUserWorkspace(ctx context.Context, w domain.UserWorkspaceRecord) error {
	return s.exec(ctx, `INSERT INTO user_workspaces (atespace, name, description, gateway_name, base_runner, image, cpu_limit, memory_limit, agents_md, git_repos_json, upload_bundles_json, setup_commands_json, startup_script, env_profile_ids_json, mounts_json, files_json, owner_id, owner_username, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,NOW(),NOW()) ON CONFLICT (atespace, name) DO UPDATE SET description=EXCLUDED.description, gateway_name=EXCLUDED.gateway_name, base_runner=EXCLUDED.base_runner, image=EXCLUDED.image, cpu_limit=EXCLUDED.cpu_limit, memory_limit=EXCLUDED.memory_limit, agents_md=EXCLUDED.agents_md, git_repos_json=EXCLUDED.git_repos_json, upload_bundles_json=EXCLUDED.upload_bundles_json, setup_commands_json=EXCLUDED.setup_commands_json, startup_script=EXCLUDED.startup_script, env_profile_ids_json=EXCLUDED.env_profile_ids_json, mounts_json=EXCLUDED.mounts_json, files_json=EXCLUDED.files_json, owner_id=CASE WHEN EXCLUDED.owner_id<>'' THEN EXCLUDED.owner_id ELSE user_workspaces.owner_id END, owner_username=CASE WHEN EXCLUDED.owner_username<>'' THEN EXCLUDED.owner_username ELSE user_workspaces.owner_username END, updated_at=NOW()`,
		w.Atespace, w.Name, w.Description, w.GatewayName, w.BaseRunner, w.Image, w.CPULimit, w.MemoryLimit, w.AgentsMD, mustJSONSlice(w.GitRepos), mustJSONSlice(w.UploadBundles), mustJSONSlice(w.SetupCommands), w.StartupScript, mustJSONSlice(w.EnvProfileIDs), mustJSONSlice(w.Mounts), mustJSONSlice(w.Files), w.OwnerID, w.OwnerUsername)
}
func (s *Store) DeleteUserWorkspace(ctx context.Context, atespace, name string) error {
	return s.exec(ctx, `DELETE FROM user_workspaces WHERE atespace=$1 AND name=$2`, atespace, name)
}

// --- Task Ownership ---

func scanTaskOwner(sc rowScanner) (domain.TaskOwnerRecord, error) {
	var r domain.TaskOwnerRecord
	return r, sc.Scan(&r.Atespace, &r.TaskName, &r.OwnerID, &r.OwnerUsername, &r.CreatedAt)
}
func (s *Store) ListTaskOwners(ctx context.Context, atespace string) (map[string]domain.TaskOwnerRecord, error) {
	list, err := queryAll(ctx, s.db, `SELECT atespace, task_name, owner_id, owner_username, created_at FROM task_owners WHERE atespace=$1`, scanTaskOwner, atespace)
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.TaskOwnerRecord, len(list))
	for _, r := range list {
		out[r.TaskName] = r
	}
	return out, nil
}
func (s *Store) GetTaskOwner(ctx context.Context, atespace, taskName string) (*domain.TaskOwnerRecord, error) {
	return queryOne(ctx, s.db, `SELECT atespace, task_name, owner_id, owner_username, created_at FROM task_owners WHERE atespace=$1 AND task_name=$2`, scanTaskOwner, atespace, taskName)
}
func (s *Store) UpsertTaskOwner(ctx context.Context, rec domain.TaskOwnerRecord) error {
	return s.exec(ctx, `INSERT INTO task_owners (atespace, task_name, owner_id, owner_username, created_at) VALUES ($1,$2,$3,$4,NOW()) ON CONFLICT (atespace, task_name) DO UPDATE SET owner_id=CASE WHEN EXCLUDED.owner_id<>'' THEN EXCLUDED.owner_id ELSE task_owners.owner_id END, owner_username=CASE WHEN EXCLUDED.owner_username<>'' THEN EXCLUDED.owner_username ELSE task_owners.owner_username END`,
		rec.Atespace, rec.TaskName, rec.OwnerID, rec.OwnerUsername)
}
func (s *Store) DeleteTaskOwner(ctx context.Context, atespace, taskName string) error {
	return s.exec(ctx, `DELETE FROM task_owners WHERE atespace=$1 AND task_name=$2`, atespace, taskName)
}

// --- Multi-Model & Multi-Protocol Configs ---

const modelConfigCols = `id, name, api_protocol, base_url, model_id, gateway_name, secret_name, header_name, header_prefix, context_window, max_tokens, reasoning, reasoning_effort, web_search, input_price_per_1m, output_price_per_1m, price_currency, is_default, owner_id, owner_username, tenant_id, is_shared, created_at, updated_at`

func scanModelConfig(sc rowScanner) (domain.ModelConfig, error) {
	var m domain.ModelConfig
	err := sc.Scan(&m.ID, &m.Name, &m.APIProtocol, &m.BaseURL, &m.ModelID, &m.GatewayName, &m.SecretName, &m.HeaderName, &m.HeaderPrefix, &m.ContextWindow, &m.MaxTokens, &m.Reasoning, &m.ReasoningEffort, &m.WebSearch, &m.InputPricePer1M, &m.OutputPricePer1M, &m.PriceCurrency, &m.IsDefault, &m.OwnerID, &m.OwnerUsername, &m.TenantID, &m.IsShared, &m.CreatedAt, &m.UpdatedAt)
	m.PriceCurrency = defaultStr(m.PriceCurrency, "CNY")
	return m, err
}
func (s *Store) ListModelConfigs(ctx context.Context) ([]domain.ModelConfig, error) {
	return queryAll(ctx, s.db, `SELECT `+modelConfigCols+` FROM model_configs ORDER BY is_default DESC, is_shared DESC, created_at ASC`, scanModelConfig)
}
func (s *Store) GetModelConfig(ctx context.Context, id string) (*domain.ModelConfig, error) {
	return queryOne(ctx, s.db, `SELECT `+modelConfigCols+` FROM model_configs WHERE id=$1`, scanModelConfig, id)
}
func (s *Store) DeleteModelConfig(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM model_configs WHERE id=$1`, id)
}
func (s *Store) UpsertModelConfig(ctx context.Context, m domain.ModelConfig) error {
	return s.exec(ctx, `WITH reset_default AS (UPDATE model_configs SET is_default=FALSE WHERE $18 AND id<>$1 AND (CASE WHEN $22 THEN is_shared=TRUE ELSE is_shared=FALSE AND tenant_id=$21 END))
		INSERT INTO model_configs (`+modelConfigCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, api_protocol=EXCLUDED.api_protocol, base_url=EXCLUDED.base_url, model_id=EXCLUDED.model_id, gateway_name=EXCLUDED.gateway_name, secret_name=CASE WHEN EXCLUDED.secret_name<>'' THEN EXCLUDED.secret_name ELSE model_configs.secret_name END, header_name=EXCLUDED.header_name, header_prefix=EXCLUDED.header_prefix, context_window=EXCLUDED.context_window, max_tokens=EXCLUDED.max_tokens, reasoning=EXCLUDED.reasoning, reasoning_effort=EXCLUDED.reasoning_effort, web_search=EXCLUDED.web_search, input_price_per_1m=EXCLUDED.input_price_per_1m, output_price_per_1m=EXCLUDED.output_price_per_1m, price_currency=EXCLUDED.price_currency, is_default=EXCLUDED.is_default, owner_id=CASE WHEN EXCLUDED.owner_id<>'' THEN EXCLUDED.owner_id ELSE model_configs.owner_id END, owner_username=CASE WHEN EXCLUDED.owner_username<>'' THEN EXCLUDED.owner_username ELSE model_configs.owner_username END, tenant_id=EXCLUDED.tenant_id, is_shared=EXCLUDED.is_shared, updated_at=NOW()`,
		m.ID, m.Name, m.APIProtocol, m.BaseURL, m.ModelID, m.GatewayName, m.SecretName, m.HeaderName, m.HeaderPrefix, m.ContextWindow, m.MaxTokens, m.Reasoning, m.ReasoningEffort, m.WebSearch, m.InputPricePer1M, m.OutputPricePer1M, defaultStr(m.PriceCurrency, "CNY"), m.IsDefault, m.OwnerID, m.OwnerUsername, m.TenantID, m.IsShared)
}

// --- Shared Generic Query & Encoding Helpers ---

type rowScanner interface{ Scan(dest ...any) error }

func (s *Store) exec(ctx context.Context, q string, args ...any) error {
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}
func (s *Store) execAffected(ctx context.Context, q string, args ...any) (bool, error) {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
func queryAll[T any](ctx context.Context, db *sql.DB, q string, scan func(rowScanner) (T, error), args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]T, 0)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
func queryOne[T any](ctx context.Context, db *sql.DB, q string, scan func(rowScanner) (T, error), args ...any) (*T, error) {
	item, err := scan(db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}
func sanitizePGText(s string) string {
	if strings.IndexByte(s, 0) < 0 && utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD")
}

func sanitizePGJSON(b []byte) []byte {
	hasEscNul := bytes.Contains(b, []byte(`\u0000`))
	hasRawNul := bytes.IndexByte(b, 0) >= 0
	if !hasEscNul && !hasRawNul && utf8.Valid(b) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == 0 {
			continue
		}
		if b[i] == '\\' && i+1 < len(b) {
			if b[i+1] == 'u' && i+5 < len(b) && string(b[i+2:i+6]) == "0000" {
				i += 5
				continue
			}
			out = append(out, b[i], b[i+1])
			i++
			continue
		}
		out = append(out, b[i])
	}
	if utf8.Valid(out) {
		return out
	}
	return []byte(strings.ToValidUTF8(string(out), "\uFFFD"))
}

func mustJSONSlice[T any](s []T) []byte {
	if s == nil {
		return []byte("[]")
	}
	b, _ := json.Marshal(s)
	return sanitizePGJSON(b)
}
func mustJSONMap(m map[string]string) []byte {
	if m == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(m)
	return sanitizePGJSON(b)
}
func unmarshalJSON[T any](raw []byte, dst *T) {
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, dst)
	}
}
func unmarshalSlice[T any](raw []byte, dst *[]T) {
	unmarshalJSON(raw, dst)
	if *dst == nil {
		*dst = []T{}
	}
}
func utcOrNow(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t
}
func defaultStr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
func clampLimit(limit, def, max int) int {
	if limit <= 0 {
		return def
	}
	return min(limit, max)
}
func truncRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
