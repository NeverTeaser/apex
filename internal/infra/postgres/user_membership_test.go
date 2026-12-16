package postgres

import (
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestCreateUserWithMembershipAtomic(t *testing.T) {
	ctx, h, s := t.Context(), pgT{t}, isolatedStore(t)()
	u := domain.User{ID: "usr-atomic", Username: "atomic", Role: "member", PasswordHash: "test-hash"}
	err := s.CreateUserWithMembership(ctx, u, "missing", "caller")
	h.chk(err != nil, "missing tenant should reject membership")
	found, err := s.GetUserByID(ctx, u.ID)
	h.noErr(err)
	h.chk(found == nil, "user persisted without membership")
	h.noErr(s.CreateUserWithMembership(ctx, u, "default", "caller"))
	m, err := s.GetTenantMember(ctx, "default", u.ID)
	h.noErr(err)
	h.chk(m != nil && m.Role == "caller", "missing initial role")
}
