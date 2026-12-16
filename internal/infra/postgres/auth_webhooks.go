package postgres

import (
	"context"
	"encoding/json"

	"github.com/NeverTeaser/apex/internal/domain"
)

// --- Users, Sessions & API Keys ---

const (
	userCols = `id, username, display_name, role, password_hash, disabled, created_at, updated_at`
	//nolint:gosec // SQL column list, not hardcoded credentials
	apiKeySelectSQL = `SELECT k.id, k.user_id, u.username, k.tenant_id, k.name, k.key_prefix, k.key_hash, k.scopes_json, k.allowed_agents_json, k.expires_at, k.revoked, k.last_used_at, k.created_at FROM api_keys k JOIN users u ON u.id = k.user_id`
)

func scanUser(sc rowScanner) (domain.User, error) {
	var u domain.User
	return u, sc.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.PasswordHash, &u.Disabled, &u.CreatedAt, &u.UpdatedAt)
}
func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	return queryAll(ctx, s.db, `SELECT `+userCols+` FROM users ORDER BY created_at ASC`, scanUser)
}
func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	return queryOne(ctx, s.db, `SELECT `+userCols+` FROM users WHERE id=$1`, scanUser, id)
}
func (s *Store) GetUserByUsername(ctx context.Context, username string) (*domain.User, error) {
	return queryOne(ctx, s.db, `SELECT `+userCols+` FROM users WHERE LOWER(username)=LOWER($1)`, scanUser, username)
}
func (s *Store) CreateUser(ctx context.Context, u domain.User) error {
	return s.exec(ctx, `INSERT INTO users (`+userCols+`) VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW())`, u.ID, u.Username, u.DisplayName, u.Role, u.PasswordHash, u.Disabled)
}

// CreateUserWithMembership inserts both rows in one atomic statement.
func (s *Store) CreateUserWithMembership(ctx context.Context, u domain.User, tenantID, role string) error {
	return s.exec(ctx, `WITH created AS (
		INSERT INTO users (`+userCols+`) VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW()) RETURNING id
	) INSERT INTO tenant_members (tenant_id,user_id,role,created_at)
	SELECT $7,id,$8,NOW() FROM created`, u.ID, u.Username, u.DisplayName, u.Role, u.PasswordHash, u.Disabled, tenantID, role)
}
func (s *Store) UpdateUser(ctx context.Context, u domain.User) error {
	return s.exec(ctx, `UPDATE users SET display_name=$2, role=$3, password_hash=$4, disabled=$5, updated_at=NOW() WHERE id=$1`, u.ID, u.DisplayName, u.Role, u.PasswordHash, u.Disabled)
}
func (s *Store) DeleteUser(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM users WHERE id=$1`, id)
}
func (s *Store) CreateSession(ctx context.Context, sess domain.UserSession) error {
	return s.exec(ctx, `INSERT INTO user_sessions (token_hash, user_id, expires_at, created_at) VALUES ($1,$2,$3,NOW())`, sess.TokenHash, sess.UserID, sess.ExpiresAt)
}
func (s *Store) GetSession(ctx context.Context, tokenHash string) (*domain.UserSession, error) {
	return queryOne(ctx, s.db, `SELECT token_hash, user_id, expires_at, created_at FROM user_sessions WHERE token_hash=$1`,
		func(sc rowScanner) (domain.UserSession, error) {
			var sess domain.UserSession
			return sess, sc.Scan(&sess.TokenHash, &sess.UserID, &sess.ExpiresAt, &sess.CreatedAt)
		}, tokenHash)
}
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	return s.exec(ctx, `DELETE FROM user_sessions WHERE token_hash=$1`, tokenHash)
}
func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	return s.exec(ctx, `DELETE FROM user_sessions WHERE user_id=$1`, userID)
}
func scanAPIKeyRow(sc rowScanner) (domain.APIKey, error) {
	var k domain.APIKey
	var scopesRaw, allowedRaw []byte
	err := sc.Scan(&k.ID, &k.UserID, &k.Username, &k.TenantID, &k.Name, &k.KeyPrefix, &k.KeyHash, &scopesRaw, &allowedRaw, &k.ExpiresAt, &k.Revoked, &k.LastUsedAt, &k.CreatedAt)
	if err == nil {
		unmarshalJSON(scopesRaw, &k.Scopes)
		unmarshalJSON(allowedRaw, &k.AllowedAgents)
		if len(k.AllowedAgents) == 0 {
			k.AllowedAgents = []string{"*"}
		}
	}
	return k, err
}
func (s *Store) ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	return queryAll(ctx, s.db, apiKeySelectSQL+` WHERE ($1='' OR k.user_id=$1) ORDER BY k.created_at DESC`, scanAPIKeyRow, userID)
}
func (s *Store) ListTenantAPIKeys(ctx context.Context, tenantID string) ([]domain.APIKey, error) {
	return queryAll(ctx, s.db, apiKeySelectSQL+` WHERE k.tenant_id=$1 ORDER BY k.created_at DESC`, scanAPIKeyRow, tenantID)
}
func (s *Store) GetAPIKeyByHash(ctx context.Context, keyHash string) (*domain.APIKey, error) {
	return queryOne(ctx, s.db, apiKeySelectSQL+` WHERE k.key_hash=$1`, scanAPIKeyRow, keyHash)
}
func (s *Store) GetAPIKeyByID(ctx context.Context, id string) (*domain.APIKey, error) {
	return queryOne(ctx, s.db, apiKeySelectSQL+` WHERE k.id=$1`, scanAPIKeyRow, id)
}
func (s *Store) CreateAPIKey(ctx context.Context, k domain.APIKey) error {
	allowed := k.AllowedAgents
	if len(allowed) == 0 {
		allowed = []string{"*"}
	}
	return s.exec(ctx, `INSERT INTO api_keys (id, user_id, tenant_id, name, key_prefix, key_hash, scopes_json, allowed_agents_json, expires_at, revoked, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW())`,
		k.ID, k.UserID, k.TenantID, k.Name, k.KeyPrefix, k.KeyHash, mustJSONSlice(k.Scopes), mustJSONSlice(allowed), k.ExpiresAt, k.Revoked)
}
func (s *Store) RevokeAPIKey(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `UPDATE api_keys SET revoked=TRUE WHERE id=$1`, id)
}
func (s *Store) DeleteAPIKey(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM api_keys WHERE id=$1`, id)
}
func (s *Store) TouchAPIKeyLastUsed(ctx context.Context, id string) error {
	return s.exec(ctx, `UPDATE api_keys SET last_used_at=NOW() WHERE id=$1`, id)
}

// --- Tenants & Memberships ---

const (
	tenantBaseSelect   = `SELECT t.id, t.slug, t.name, t.description, t.is_default, t.created_by, ''::text, COALESCE((SELECT COUNT(*) FROM tenant_members tm JOIN users u ON u.id = tm.user_id WHERE tm.tenant_id=t.id AND u.role <> 'admin'),0), t.created_at, t.updated_at FROM tenants t`
	tenantMemberSelect = `SELECT tm.tenant_id, tm.user_id, u.username, u.display_name, u.role, tm.role, tm.created_at FROM tenant_members tm JOIN users u ON u.id = tm.user_id`
)

func scanTenant(sc rowScanner) (domain.Tenant, error) {
	var t domain.Tenant
	return t, sc.Scan(&t.ID, &t.Slug, &t.Name, &t.Description, &t.IsDefault, &t.CreatedBy, &t.MemberRole, &t.MemberCount, &t.CreatedAt, &t.UpdatedAt)
}
func scanTenantMember(sc rowScanner) (domain.TenantMember, error) {
	var m domain.TenantMember
	return m, sc.Scan(&m.TenantID, &m.UserID, &m.Username, &m.DisplayName, &m.UserRole, &m.Role, &m.CreatedAt)
}
func (s *Store) ListTenants(ctx context.Context) ([]domain.Tenant, error) {
	return queryAll(ctx, s.db, tenantBaseSelect+` ORDER BY t.is_default DESC, t.created_at ASC`, scanTenant)
}
func (s *Store) ListUserTenants(ctx context.Context, userID string) ([]domain.Tenant, error) {
	return queryAll(ctx, s.db, `SELECT t.id, t.slug, t.name, t.description, t.is_default, t.created_by, tm.role, COALESCE((SELECT COUNT(*) FROM tenant_members tm2 JOIN users u2 ON u2.id = tm2.user_id WHERE tm2.tenant_id=t.id AND u2.role <> 'admin'),0), t.created_at, t.updated_at FROM tenants t JOIN tenant_members tm ON tm.tenant_id=t.id WHERE tm.user_id=$1 ORDER BY t.is_default DESC, t.created_at ASC`, scanTenant, userID)
}
func (s *Store) GetTenant(ctx context.Context, idOrSlug string) (*domain.Tenant, error) {
	return queryOne(ctx, s.db, tenantBaseSelect+` WHERE t.id=$1 OR LOWER(t.slug)=LOWER($1)`, scanTenant, idOrSlug)
}
func (s *Store) CreateTenant(ctx context.Context, t domain.Tenant) error {
	return s.exec(ctx, `INSERT INTO tenants (id, slug, name, description, is_default, created_by, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW())`, t.ID, t.Slug, t.Name, t.Description, t.IsDefault, t.CreatedBy)
}
func (s *Store) UpdateTenant(ctx context.Context, t domain.Tenant) error {
	return s.exec(ctx, `UPDATE tenants SET name=$2, description=$3, updated_at=NOW() WHERE id=$1`, t.ID, t.Name, t.Description)
}
func (s *Store) DeleteTenant(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM tenants WHERE id=$1 AND is_default=FALSE`, id)
}
func (s *Store) ListTenantMembers(ctx context.Context, tenantID string) ([]domain.TenantMember, error) {
	return queryAll(ctx, s.db, tenantMemberSelect+` WHERE tm.tenant_id=$1 ORDER BY tm.created_at ASC`, scanTenantMember, tenantID)
}
func (s *Store) GetTenantMember(ctx context.Context, tenantID, userID string) (*domain.TenantMember, error) {
	return queryOne(ctx, s.db, tenantMemberSelect+` WHERE tm.tenant_id=$1 AND tm.user_id=$2`, scanTenantMember, tenantID, userID)
}
func (s *Store) UpsertTenantMember(ctx context.Context, tenantID, userID, role string) error {
	return s.exec(ctx, `INSERT INTO tenant_members (tenant_id, user_id, role, created_at) VALUES ($1,$2,$3,NOW()) ON CONFLICT (tenant_id, user_id) DO UPDATE SET role=EXCLUDED.role`, tenantID, userID, role)
}
func (s *Store) DeleteTenantMember(ctx context.Context, tenantID, userID string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM tenant_members WHERE tenant_id=$1 AND user_id=$2`, tenantID, userID)
}

// --- Webhooks & Delivery Logs ---

const webhookCols = `id, tenant_id, name, task_name, url, secret, events_json, headers_json, enabled, owner_id, owner_username, created_at, updated_at`

func scanWebhook(sc rowScanner) (domain.Webhook, error) {
	var w domain.Webhook
	var eventsRaw, headersRaw []byte
	err := sc.Scan(&w.ID, &w.TenantID, &w.Name, &w.TaskName, &w.URL, &w.Secret, &eventsRaw, &headersRaw, &w.Enabled, &w.OwnerID, &w.OwnerUsername, &w.CreatedAt, &w.UpdatedAt)
	if err == nil {
		unmarshalJSON(eventsRaw, &w.Events)
		unmarshalJSON(headersRaw, &w.Headers)
		w.HasSecret = w.Secret != ""
	}
	return w, err
}
func (s *Store) ListWebhooks(ctx context.Context, tenantID string) ([]domain.Webhook, error) {
	return queryAll(ctx, s.db, `SELECT `+webhookCols+` FROM webhooks WHERE ($1='' OR tenant_id=$1) ORDER BY created_at DESC`, scanWebhook, tenantID)
}
func (s *Store) GetWebhook(ctx context.Context, id string) (*domain.Webhook, error) {
	return queryOne(ctx, s.db, `SELECT `+webhookCols+` FROM webhooks WHERE id=$1`, scanWebhook, id)
}
func (s *Store) UpsertWebhook(ctx context.Context, w domain.Webhook) error {
	return s.exec(ctx, `INSERT INTO webhooks (`+webhookCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NOW(),NOW()) ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, task_name=EXCLUDED.task_name, url=EXCLUDED.url, secret=EXCLUDED.secret, events_json=EXCLUDED.events_json, headers_json=EXCLUDED.headers_json, enabled=EXCLUDED.enabled, updated_at=NOW()`,
		w.ID, w.TenantID, w.Name, w.TaskName, w.URL, w.Secret, mustJSONSlice(w.Events), mustJSONMap(w.Headers), w.Enabled, w.OwnerID, w.OwnerUsername)
}
func (s *Store) DeleteWebhook(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM webhooks WHERE id=$1`, id)
}
func scanWebhookDelivery(sc rowScanner) (domain.WebhookDelivery, error) {
	var d domain.WebhookDelivery
	var payloadRaw []byte
	err := sc.Scan(&d.ID, &d.TenantID, &d.WebhookID, &d.RunID, &d.TaskName, &d.Event, &d.URL, &d.Status, &d.HTTPStatus, &d.Attempts, &d.ResponseBody, &d.ErrorMessage, &payloadRaw, &d.DurationMs, &d.CreatedAt)
	if err == nil && len(payloadRaw) > 0 && string(payloadRaw) != "{}" {
		d.Payload = json.RawMessage(payloadRaw)
	}
	return d, err
}
func (s *Store) CreateWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error {
	payload := []byte("{}")
	if len(d.Payload) > 0 && json.Valid(d.Payload) {
		payload = d.Payload
	}
	return s.exec(ctx, `INSERT INTO webhook_deliveries (id, tenant_id, webhook_id, run_id, task_name, event, url, status, http_status, attempts, response_body, error_message, payload_json, duration_ms, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		d.ID, d.TenantID, d.WebhookID, d.RunID, d.TaskName, d.Event, d.URL, d.Status, d.HTTPStatus, d.Attempts, d.ResponseBody, d.ErrorMessage, payload, d.DurationMs, utcOrNow(d.CreatedAt))
}
func (s *Store) GetWebhookDelivery(ctx context.Context, id string) (*domain.WebhookDelivery, error) {
	return queryOne(ctx, s.db, `SELECT id, tenant_id, webhook_id, run_id, task_name, event, url, status, http_status, attempts, response_body, error_message, payload_json, duration_ms, created_at FROM webhook_deliveries WHERE id=$1`, scanWebhookDelivery, id)
}
func (s *Store) ListWebhookDeliveries(ctx context.Context, tenantID, runID string, limit int) ([]domain.WebhookDelivery, error) {
	return queryAll(ctx, s.db, `SELECT id, tenant_id, webhook_id, run_id, task_name, event, url, status, http_status, attempts, response_body, error_message, payload_json, duration_ms, created_at FROM webhook_deliveries WHERE ($1='' OR tenant_id=$1) AND ($2='' OR run_id=$2) ORDER BY created_at DESC LIMIT $3`,
		scanWebhookDelivery, tenantID, runID, clampLimit(limit, 50, 200))
}
