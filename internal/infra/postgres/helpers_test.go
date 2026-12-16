package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"
)

type pgT struct{ *testing.T }

func (h pgT) noErr(errs ...error)          { h.Helper(); h.chk(cmp.Or(errs...) == nil, "%v", cmp.Or(errs...)) }
func (h pgT) i64(v int64, err error) int64 { h.Helper(); h.noErr(err); return v }
func (h pgT) exec(s *Store, q string, a ...any) {
	h.Helper()
	_, err := s.db.ExecContext(context.Background(), q, a...)
	h.noErr(err)
}
func (h pgT) chk(ok bool, msg string, args ...any) {
	h.Helper()
	if !ok {
		h.Fatalf(msg, args...)
	}
}
func okE(ok bool, err error) error {
	if err == nil && !ok {
		return fmt.Errorf("expected true")
	}
	return err
}
func n1E[S ~[]E, E any](s S, err error) error { return okE(len(s) == 1, err) }
func isolatedStore(t *testing.T) func() *Store {
	t.Helper()
	dsn := os.Getenv("APEX_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("set APEX_TEST_POSTGRES_URL to run PostgreSQL integration tests")
	}
	ctx, h := context.Background(), pgT{t}
	db, err := sql.Open("pgx", dsn)
	u, uErr := url.Parse(dsn)
	h.noErr(err, uErr)
	t.Cleanup(func() { db.Close() })
	schema := fmt.Sprintf("apex_test_%d", time.Now().UnixNano())
	_, err = db.ExecContext(ctx, "CREATE SCHEMA "+schema)
	h.noErr(err)
	t.Cleanup(func() { db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE") })
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return func() *Store {
		s, err := Open(ctx, u.String())
		h.noErr(err)
		t.Cleanup(func() { s.Close() })
		return s
	}
}
