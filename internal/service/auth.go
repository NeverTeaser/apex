package service

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	SessionTTL   = 7 * 24 * time.Hour
	APIKeyPrefix = "kak_"
)

var (
	pbkdf2Iterations = 210000
	usernameRegexp   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,39}$`)
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	} else if dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32); err != nil {
		return "", err
	} else {
		return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", pbkdf2Iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(dk)), nil
	}
}
func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || iters < 10000 || iters > 2000000 || err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iters, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
func randomHexBytes(n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}
func (s *HubService) AuthEnabled() bool { return s.meta != nil }
func (s *HubService) EnsureDefaultAdmin(ctx context.Context) {
	if s.meta == nil {
		return
	} else if users, err := s.meta.ListUsers(ctx); err != nil || len(users) > 0 {
		s.warnErr("check users table failed", err)
		return
	}
	username, password := defaultStr(s.cfg.AdminUsername, "admin"), strings.TrimSpace(s.cfg.AdminPassword)
	generated, err := password == "", error(nil)
	if generated {
		password, err = randomHexBytes(12)
	}
	var hash string
	if err == nil {
		hash, err = hashPassword(password)
	}
	if err != nil {
		s.log.Error("init default admin password failed", "error", err)
		return
	}
	idHex, _ := randomHexBytes(8)
	u := domain.User{ID: "usr-" + idHex, Username: username, DisplayName: "平台管理员", Role: "admin", PasswordHash: hash}
	if err := s.meta.CreateUser(ctx, u); err != nil {
		s.log.Warn("seed default admin failed", "error", err)
		return
	}
	if generated {
		s.log.Warn("seeded initial admin user with one-time generated password", "username", username, "initial_password", password)
	} else {
		s.log.Info("seeded default admin user", "username", username, "role", "admin")
	}
}
func (s *HubService) Login(ctx context.Context, req domain.LoginRequest) (domain.User, string, time.Time, error) {
	username, expiresAt := strings.TrimSpace(req.Username), time.Now().UTC().Add(SessionTTL)
	if err := firstErr(s.requireMeta("认证服务未启用"), invalidIf(username == "" || req.Password == "", "请输入用户名和密码")); err != nil {
		return domain.User{}, "", time.Time{}, err
	} else if u, err := wrapUp(s.meta.GetUserByUsername(ctx, username)); err != nil {
		return domain.User{}, "", time.Time{}, err
	} else if err := firstErr(rejectf(u == nil || !verifyPassword(req.Password, u.PasswordHash), domain.ErrUnauthorized, "用户名或密码错误"), forbidIf(u != nil && u.Disabled, "该账号已被停用，请联系管理员")); err != nil {
		s.RecordAudit(ctx, "", "auth.login", "user", username, "failed", map[string]any{"username": username})
		return domain.User{}, "", time.Time{}, err
	} else if token, err := randomHexBytes(32); err != nil {
		return domain.User{}, "", time.Time{}, err
	} else if err := s.meta.CreateSession(ctx, domain.UserSession{TokenHash: hashToken(token), UserID: u.ID, ExpiresAt: expiresAt}); err != nil {
		return domain.User{}, "", time.Time{}, errUp(err)
	} else {
		s.RecordAudit(domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{User: *u, AuthType: "password"}), "", "auth.login", "user", u.ID, "ok", map[string]any{"username": u.Username})
		return *u, token, expiresAt, nil
	}
}
func (s *HubService) Logout(ctx context.Context, rawToken string) {
	if tok := strings.TrimSpace(rawToken); s.meta != nil && tok != "" {
		_ = s.meta.DeleteSession(ctx, hashToken(tok))
	}
}
func (s *HubService) lookupActiveUser(ctx context.Context, userID string) (*domain.User, error) {
	if u, err := s.meta.GetUserByID(ctx, userID); err == nil && u != nil && !u.Disabled {
		return u, nil
	}
	return nil, domain.ErrUnauthorized
}
func (s *HubService) AuthenticateSession(ctx context.Context, rawToken string) (*domain.AuthPrincipal, error) {
	tok := strings.TrimSpace(rawToken)
	if s.meta == nil || tok == "" {
		return nil, domain.ErrUnauthorized
	}
	if sess, err := s.meta.GetSession(ctx, hashToken(tok)); err != nil || sess == nil {
		return nil, domain.ErrUnauthorized
	} else if time.Now().UTC().After(sess.ExpiresAt) {
		_ = s.meta.DeleteSession(ctx, sess.TokenHash)
		return nil, domain.ErrUnauthorized
	} else if u, err := s.lookupActiveUser(ctx, sess.UserID); err != nil {
		return nil, err
	} else {
		return &domain.AuthPrincipal{User: *u, AuthType: "session", Scopes: []string{"*"}}, nil
	}
}
func (s *HubService) AuthenticateAPIKey(ctx context.Context, rawKey string) (*domain.AuthPrincipal, error) {
	rawKey = strings.TrimSpace(rawKey)
	if s.meta == nil || !strings.HasPrefix(rawKey, APIKeyPrefix) || len(rawKey) < 20 {
		return nil, domain.ErrUnauthorized
	}
	if k, err := s.meta.GetAPIKeyByHash(ctx, hashToken(rawKey)); err != nil || k == nil || k.Revoked || (k.ExpiresAt != nil && time.Now().UTC().After(*k.ExpiresAt)) {
		return nil, domain.ErrUnauthorized
	} else if u, err := s.lookupActiveUser(ctx, k.UserID); err != nil {
		return nil, err
	} else {
		s.touchAPIKeyDebounced(k.ID)
		return &domain.AuthPrincipal{User: *u, AuthType: "api_key", KeyID: k.ID, KeyName: k.Name, KeyPrefix: k.KeyPrefix, TenantID: strings.TrimSpace(k.TenantID), Scopes: pick(len(k.Scopes) > 0, k.Scopes, []string{"*"}), AllowedAgents: pick(len(k.AllowedAgents) > 0, k.AllowedAgents, []string{"*"})}, nil
	}
}
func (s *HubService) touchAPIKeyDebounced(keyID string) {
	if keyID == "" || !s.keyTouchCache.SetIfExpired(keyID, struct{}{}, 60*time.Second) {
		return
	}
	s.goBackground(func() {
		withTimeout(context.Background(), 2*time.Second, func(tctx context.Context) { _ = s.meta.TouchAPIKeyLastUsed(tctx, keyID) })
	})
}
func (s *HubService) ListUsers(ctx context.Context) ([]domain.User, error) {
	if err := s.requireAdminMeta(ctx, ""); err != nil {
		return nil, err
	}
	return s.meta.ListUsers(ctx)
}
func (s *HubService) CreateUser(ctx context.Context, req domain.CreateUserRequest) (domain.User, error) {
	username, role := strings.TrimSpace(req.Username), strings.ToLower(defaultStr(req.Role, "member"))
	if err := firstErr(s.requireAdminMeta(ctx, ""), invalidIf(!usernameRegexp.MatchString(username), "用户名仅允许字母、数字、点、下划线和连字符（2-40位）"), invalidIf(len(req.Password) < 6, "密码长度至少为 6 位"), invalidIf(role != "admin" && role != "member", "角色仅支持 admin 或 member")); err != nil {
		return domain.User{}, err
	}
	var tenant *domain.Tenant
	var tenantRole string
	var err error
	if role == "admin" {
		if req.TenantID != "" || req.TenantRole != "" {
			return domain.User{}, errInvalid("平台管理员无需绑定租户")
		}
	} else {
		if strings.TrimSpace(req.TenantID) == "" && req.TenantRole != "" {
			return domain.User{}, errInvalid("指定租户角色时必须指定租户")
		}
		tenantRole, err = normalizeTenantRole(defaultStr(req.TenantRole, "developer"))
		if err != nil {
			return domain.User{}, err
		}
		tenant, err = s.lookupTenantWithAccess(ctx, defaultStr(req.TenantID, "default"), "admin")
		if err != nil {
			return domain.User{}, err
		}
	}
	if existing, lookupErr := s.meta.GetUserByUsername(ctx, username); lookupErr != nil {
		return domain.User{}, errUp(lookupErr)
	} else if existing != nil {
		return domain.User{}, errInvalid("用户名 %q 已存在", username)
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		return domain.User{}, err
	}
	idHex, err := randomHexBytes(8)
	if err != nil {
		return domain.User{}, errUp(err)
	}
	now := time.Now().UTC()
	u := domain.User{ID: "usr-" + idHex, Username: username, DisplayName: defaultStr(req.DisplayName, username), Role: role, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if tenant == nil {
		err = s.meta.CreateUser(ctx, u)
	} else {
		err = s.meta.CreateUserWithMembership(ctx, u, tenant.ID, tenantRole)
	}
	if err != nil {
		return domain.User{}, errUp(err)
	}
	s.RecordAudit(ctx, "", "user.create", "user", u.ID, "ok", map[string]any{"username": u.Username, "role": u.Role})
	if tenant != nil {
		s.RecordAudit(ctx, tenant.Slug, "tenant.member.upsert", "tenant_member", u.ID, "ok", map[string]any{"username": u.Username, "role": tenantRole})
	}
	return u, nil
}
func (s *HubService) UpdateUser(ctx context.Context, actorID, targetID string, req domain.UpdateUserRequest) (domain.User, error) {
	if err := s.requireAdminMeta(ctx, ""); err != nil {
		return domain.User{}, err
	}
	u, err := mustGet(ctx, targetID, s.meta.GetUserByID, "用户不存在")
	if err != nil {
		return domain.User{}, err
	}
	if req.DisplayName != nil {
		u.DisplayName = defaultStr(*req.DisplayName, u.DisplayName)
	}
	if req.Role != nil {
		r := strings.ToLower(strings.TrimSpace(*req.Role))
		if err := firstErr(invalidIf(r != "admin" && r != "member", "角色仅支持 admin 或 member"), invalidIf(targetID == actorID && r != "admin", "不能取消当前登录管理员自身的管理员权限")); err != nil {
			return domain.User{}, err
		}
		u.Role = r
	}
	if req.Disabled != nil {
		if targetID == actorID && *req.Disabled {
			return domain.User{}, errInvalid("不能停用当前登录账号")
		}
		u.Disabled = *req.Disabled
	}
	if req.Password != nil && *req.Password != "" {
		if len(*req.Password) < 6 {
			return domain.User{}, errInvalid("新密码长度至少为 6 位")
		} else if u.PasswordHash, err = hashPassword(*req.Password); err != nil {
			return domain.User{}, err
		}
	}
	if err := s.meta.UpdateUser(ctx, *u); err != nil {
		return domain.User{}, errUp(err)
	}
	if u.Disabled {
		_ = s.meta.DeleteUserSessions(ctx, u.ID)
	}
	s.RecordAudit(ctx, "", "user.update", "user", u.ID, "ok", map[string]any{"role": u.Role, "disabled": u.Disabled})
	return *u, nil
}
func (s *HubService) DeleteUser(ctx context.Context, actorID, targetID string) error {
	if err := firstErr(s.requireAdminMeta(ctx, ""), invalidIf(actorID == targetID, "不能删除当前登录账号")); err != nil {
		return err
	}
	deleted, err := s.meta.DeleteUser(ctx, targetID)
	return deleteChecked(deleted, err, "用户不存在", func() {
		s.RecordAudit(ctx, "", "user.delete", "user", targetID, "ok", nil)
	})
}
func (s *HubService) ChangePassword(ctx context.Context, userID string, req domain.ChangePasswordRequest) error {
	if err := firstErr(s.requireMeta(""), invalidIf(len(req.NewPassword) < 6, "新密码长度至少为 6 位")); err != nil {
		return err
	} else if u, err := mustGet(ctx, userID, s.meta.GetUserByID, "用户不存在"); err != nil {
		return err
	} else if !verifyPassword(req.OldPassword, u.PasswordHash) {
		return errInvalid("当前密码不正确")
	} else if u.PasswordHash, err = hashPassword(req.NewPassword); err != nil {
		return err
	} else {
		return s.meta.UpdateUser(ctx, *u)
	}
}
func isFullAdminPrincipal(ctx context.Context, p domain.AuthPrincipal) bool {
	if p.User.Role != "admin" {
		return false
	} else if p.AuthType == "api_key" {
		return p.TenantID == "" && domain.PrincipalHasScope(p, "*") && domain.PrincipalAllowsAllAgents(p)
	}
	return domain.IsAdmin(ctx)
}
func (s *HubService) ListAPIKeys(ctx context.Context, principal domain.AuthPrincipal, tenantID string, all bool) ([]domain.APIKey, error) {
	if err := s.requireMeta(""); err != nil {
		return nil, err
	}
	tenantID = pick(principal.AuthType == "api_key" && principal.TenantID != "", principal.TenantID, strings.TrimSpace(tenantID))
	if all && tenantID == "" && isFullAdminPrincipal(ctx, principal) {
		return s.meta.ListAPIKeys(ctx, "")
	}
	if tenantID != "" {
		role, err := s.ResolveTenantRole(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		if tenantRoleRank(role) >= 3 {
			return s.meta.ListTenantAPIKeys(ctx, tenantID)
		}
		mine, err := s.meta.ListAPIKeys(ctx, principal.User.ID)
		return slices.DeleteFunc(mine, func(k domain.APIKey) bool { return !strings.EqualFold(k.TenantID, tenantID) }), err
	}
	return s.meta.ListAPIKeys(ctx, principal.User.ID)
}
func (s *HubService) CreateAPIKey(ctx context.Context, principal domain.AuthPrincipal, req domain.CreateAPIKeyRequest) (domain.CreateAPIKeyResponse, error) {
	name := strings.TrimSpace(req.Name)
	if err := firstErr(s.requireMeta(""), invalidIf(name == "", "请填写 API Key 名称")); err != nil {
		return domain.CreateAPIKeyResponse{}, err
	}
	fullAdmin, tenantID, effectiveRole := isFullAdminPrincipal(ctx, principal), strings.TrimSpace(req.TenantID), "admin"
	// INV-02: Pin narrow API keys to their bound tenant and forbid privilege escalation.
	if principal.AuthType == "api_key" && principal.TenantID != "" {
		if tenantID != "" && !strings.EqualFold(tenantID, principal.TenantID) {
			return domain.CreateAPIKeyResponse{}, errForbid("当前 API Key 仅限租户 %q", principal.TenantID)
		}
		tenantID = principal.TenantID
	} else if tenantID == "" && !fullAdmin {
		tenantID = defaultStr(domain.ActiveTenantFrom(ctx), s.cfg.DefaultAtespace)
	}
	if tenantID != "" {
		t, err := mustGet(ctx, tenantID, s.meta.GetTenant, "租户空间不存在")
		if err == nil {
			tenantID = t.Slug
			effectiveRole, err = s.ResolveTenantRole(ctx, tenantID)
		}
		if err != nil {
			return domain.CreateAPIKeyResponse{}, err
		}
	} else if !fullAdmin {
		return domain.CreateAPIKeyResponse{}, errForbid("非平台管理员必须为 API Key 指定所属租户空间")
	}
	validScopes := map[string]bool{
		"*": true, "manage": true, "invoke": true,
		"sandbox:admin": true, "sandbox:exec": true, "files:write": true, "files:read": true,
	}
	var scopes []string
	for _, raw := range req.Scopes {
		sc := strings.ToLower(strings.TrimSpace(raw))
		if sc == "" {
			continue
		}
		if !validScopes[sc] {
			return domain.CreateAPIKeyResponse{}, errInvalid("不支持的 API Key 权限范围 %q", raw)
		}
		if !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		scopes = []string{defaultStr(map[string]string{"caller": "invoke", "developer": "manage"}[effectiveRole], "*")}
	}
	for _, sc := range scopes {
		if err := firstErr(
			forbidIf(sc == "*" && tenantRoleRank(effectiveRole) < 3, "仅租户管理员或平台管理员可签发全权限 API Key"),
			forbidIf((sc == "manage" || sc == "sandbox:admin") && tenantRoleRank(effectiveRole) < 2, "调用者角色仅可签发调用或文件类权限的 API Key"),
		); err != nil {
			return domain.CreateAPIKeyResponse{}, err
		}
		if principal.AuthType == "api_key" && !domain.PrincipalHasScope(principal, "*") {
			allowMint := domain.PrincipalHasScope(principal, sc) ||
				(domain.PrincipalHasScope(principal, "manage") && sc != "*") ||
				(domain.PrincipalHasScope(principal, "invoke") && (sc == "sandbox:exec" || sc == "files:write" || sc == "files:read")) ||
				(domain.PrincipalHasScope(principal, "files:write") && sc == "files:read")
			if !allowMint {
				return domain.CreateAPIKeyResponse{}, errForbid("新 API Key 的权限范围 %q 不可超出当前 Key 权限", sc)
			}
		}
	}
	allowedAgents := dedupeTrimStrings(req.AllowedAgents)
	if slices.Contains(allowedAgents, "*") {
		allowedAgents = []string{"*"}
	} else if len(allowedAgents) == 0 {
		allowedAgents = pick(principal.AuthType == "api_key" && !domain.PrincipalAllowsAllAgents(principal), slices.Clone(principal.AllowedAgents), []string{"*"})
	}
	// INV-02: An API key with restricted AllowedAgents cannot mint keys widening access.
	if principal.AuthType == "api_key" && !domain.PrincipalAllowsAllAgents(principal) {
		for _, a := range allowedAgents {
			if a == "*" || !domain.PrincipalAllowsAgent(principal, a) {
				return domain.CreateAPIKeyResponse{}, errForbid("新 API Key 的 Agent 权限不可超出当前 Key 范围 (%q)", a)
			}
		}
	}
	secretHex, err := randomHexBytes(24)
	if err != nil {
		return domain.CreateAPIKeyResponse{}, err
	}
	idHex, _ := randomHexBytes(8)
	plaintext := APIKeyPrefix + secretHex
	var exp *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().UTC().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		exp = &t
	}
	k := domain.APIKey{ID: "key-" + idHex, UserID: principal.User.ID, Username: principal.User.Username, TenantID: tenantID, Name: name, KeyPrefix: plaintext[:12], KeyHash: hashToken(plaintext), Scopes: scopes, AllowedAgents: allowedAgents, ExpiresAt: exp, CreatedAt: time.Now().UTC()}
	if err := s.meta.CreateAPIKey(ctx, k); err != nil {
		return domain.CreateAPIKeyResponse{}, errUp(err)
	}
	s.RecordAudit(ctx, tenantID, "api_key.create", "api_key", k.ID, "ok", map[string]any{"name": k.Name, "scopes": k.Scopes})
	return domain.CreateAPIKeyResponse{Key: k, Plaintext: plaintext}, nil
}
func (s *HubService) mutateAPIKey(ctx context.Context, principal domain.AuthPrincipal, id string, del bool) error {
	if err := s.requireMeta(""); err != nil {
		return err
	}
	k, err := mustGet(ctx, id, s.meta.GetAPIKeyByID, "API Key 不存在")
	if err != nil {
		return err
	}
	canManage := isFullAdminPrincipal(ctx, principal)
	if !canManage && !(principal.AuthType == "api_key" && principal.TenantID != "" && !strings.EqualFold(k.TenantID, principal.TenantID)) {
		canManage = k.UserID == principal.User.ID
		if !canManage && k.TenantID != "" {
			role, rerr := s.ResolveTenantRole(ctx, k.TenantID)
			canManage = rerr == nil && tenantRoleRank(role) >= 3
		}
	}
	if !canManage {
		return errForbid("无权操作他人的 API Key")
	}
	_, err = pick(del, s.meta.DeleteAPIKey, s.meta.RevokeAPIKey)(ctx, id)
	if err == nil {
		s.RecordAudit(ctx, k.TenantID, pick(del, "api_key.delete", "api_key.revoke"), "api_key", k.ID, "ok", map[string]any{"name": k.Name})
	}
	return err
}
func (s *HubService) RevokeAPIKey(ctx context.Context, principal domain.AuthPrincipal, id string) error {
	return s.mutateAPIKey(ctx, principal, id, false)
}
func (s *HubService) DeleteAPIKey(ctx context.Context, principal domain.AuthPrincipal, id string) error {
	return s.mutateAPIKey(ctx, principal, id, true)
}
