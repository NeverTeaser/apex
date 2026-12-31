package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const storageSpaceCols = `storage_id, atespace, caller_id, end_user_id, storage_key, head_version, lease_gen, writer_owner, writer_expires_at, total_bytes, file_count, max_bytes, max_files, warm_sandbox_task, warm_template_hash, warm_version, warm_last_used_at, recovery_state, recovery_sandbox_task, recovery_error, created_at, updated_at`

func scanStorageSpace(sc rowScanner) (domain.StorageSpace, error) {
	var sp domain.StorageSpace
	var writerExp, warmUsed sql.NullTime
	err := sc.Scan(
		&sp.StorageID, &sp.Atespace, &sp.CallerID, &sp.EndUserID, &sp.StorageKey,
		&sp.HeadVersion, &sp.LeaseGen, &sp.WriterOwner, &writerExp,
		&sp.TotalBytes, &sp.FileCount, &sp.MaxBytes, &sp.MaxFiles,
		&sp.WarmSandboxTask, &sp.WarmTemplateHash, &sp.WarmVersion, &warmUsed,
		&sp.RecoveryState, &sp.RecoverySandboxTask, &sp.RecoveryError,
		&sp.CreatedAt, &sp.UpdatedAt,
	)
	if err == nil {
		if writerExp.Valid {
			t := writerExp.Time.UTC()
			sp.WriterExpiresAt = &t
		}
		if warmUsed.Valid {
			t := warmUsed.Time.UTC()
			sp.WarmLastUsedAt = &t
		}
	}
	return sp, err
}

func (s *Store) EnsureStorageSpace(ctx context.Context, sp domain.StorageSpace) (domain.StorageSpace, error) {
	ns := defaultStr(sp.Atespace, "default")
	_, err := s.db.ExecContext(ctx, `INSERT INTO storage_spaces (
			storage_id, atespace, caller_id, end_user_id, storage_key, max_bytes, max_files, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,NOW(),NOW())
		ON CONFLICT (storage_id) DO NOTHING`,
		sp.StorageID, ns, sp.CallerID, sp.EndUserID, sp.StorageKey, max(sp.MaxBytes, 0), max(sp.MaxFiles, 0),
	)
	if err != nil {
		return domain.StorageSpace{}, err
	}
	out, err := s.GetStorageSpace(ctx, sp.StorageID)
	if err != nil {
		return domain.StorageSpace{}, err
	}
	if out == nil {
		return domain.StorageSpace{}, fmt.Errorf("%w: storage space %s missing after ensure", domain.ErrNotFound, sp.StorageID)
	}
	return *out, nil
}

func (s *Store) GetStorageSpace(ctx context.Context, storageID string) (*domain.StorageSpace, error) {
	return queryOne(ctx, s.db, `SELECT `+storageSpaceCols+` FROM storage_spaces WHERE storage_id=$1`, scanStorageSpace, storageID)
}

func (s *Store) ListStorageSpaces(ctx context.Context, atespace, callerID, endUserID string, limit int) ([]domain.StorageSpace, error) {
	ns := defaultStr(atespace, "default")
	lim := clampLimit(limit, 50, 200)
	return queryAll(ctx, s.db, `SELECT `+storageSpaceCols+` FROM storage_spaces
		WHERE atespace=$1 AND ($2='' OR caller_id=$2) AND ($3='*' OR end_user_id=$3)
		ORDER BY updated_at DESC LIMIT $4`, scanStorageSpace, ns, callerID, endUserID, lim)
}

func (s *Store) AcquireStorageWriteLock(ctx context.Context, storageID, owner string, ttl time.Duration) (domain.StorageSpace, bool, error) {
	ttlSec := max(int64(ttl.Seconds()), 1)
	sp, err := queryOne(ctx, s.db, `UPDATE storage_spaces
		SET writer_owner=$2, writer_expires_at=NOW() + ($3 * INTERVAL '1 second'), lease_gen=lease_gen+1, updated_at=NOW()
		WHERE storage_id=$1 AND recovery_state='' AND (writer_owner='' OR writer_expires_at IS NULL OR writer_expires_at < NOW() OR writer_owner=$2)
		RETURNING `+storageSpaceCols, scanStorageSpace, storageID, owner, ttlSec)
	if err != nil {
		return domain.StorageSpace{}, false, err
	}
	if sp == nil {
		return domain.StorageSpace{}, false, nil
	}
	return *sp, true, nil
}

func (s *Store) ReleaseStorageWriteLock(ctx context.Context, storageID, owner string, leaseGen int64) error {
	return s.exec(ctx, `UPDATE storage_spaces
		SET writer_owner='', writer_expires_at=NULL, updated_at=NOW()
		WHERE storage_id=$1 AND writer_owner=$2 AND lease_gen=$3`,
		storageID, owner, leaseGen)
}

func (s *Store) RenewStorageWriteLock(ctx context.Context, storageID, owner string, leaseGen int64, ttl time.Duration) (bool, error) {
	ttlSec := max(int64(ttl.Seconds()), 1)
	return s.execAffected(ctx, `UPDATE storage_spaces
		SET writer_expires_at=NOW() + ($4 * INTERVAL '1 second'), updated_at=NOW()
		WHERE storage_id=$1 AND writer_owner=$2 AND lease_gen=$3 AND recovery_state=''`,
		storageID, owner, leaseGen, ttlSec)
}

func (s *Store) SetStorageRecoveryState(ctx context.Context, storageID, state, sandboxTask, errMsg string) error {
	return s.exec(ctx, `UPDATE storage_spaces
		SET recovery_state=$2, recovery_sandbox_task=$3, recovery_error=$4,
			warm_sandbox_task=CASE WHEN $2 <> '' THEN '' ELSE warm_sandbox_task END,
			warm_template_hash=CASE WHEN $2 <> '' THEN '' ELSE warm_template_hash END,
			warm_version=CASE WHEN $2 <> '' THEN 0 ELSE warm_version END,
			warm_last_used_at=CASE WHEN $2 <> '' THEN NULL ELSE warm_last_used_at END,
			updated_at=NOW()
		WHERE storage_id=$1`,
		storageID, state, sandboxTask, sanitizePGText(errMsg))
}

func (s *Store) SetStorageRecoveryStateFenced(ctx context.Context, storageID, owner string, expectedLeaseGen int64, state, sandboxTask, errMsg string) (bool, error) {
	return s.execAffected(ctx, `UPDATE storage_spaces
		SET recovery_state=$4, recovery_sandbox_task=$5, recovery_error=$6,
			warm_sandbox_task=CASE WHEN $4 <> '' THEN '' ELSE warm_sandbox_task END,
			warm_template_hash=CASE WHEN $4 <> '' THEN '' ELSE warm_template_hash END,
			warm_version=CASE WHEN $4 <> '' THEN 0 ELSE warm_version END,
			warm_last_used_at=CASE WHEN $4 <> '' THEN NULL ELSE warm_last_used_at END,
			updated_at=NOW()
		WHERE storage_id=$1 AND writer_owner=$2 AND lease_gen=$3`,
		storageID, owner, expectedLeaseGen, state, sandboxTask, sanitizePGText(errMsg))
}

func (s *Store) UpdateStorageWarmSandbox(ctx context.Context, storageID, sandboxTask, templateHash string, version int64, lastUsed *time.Time) error {
	return s.exec(ctx, `UPDATE storage_spaces
		SET warm_sandbox_task=$2, warm_template_hash=$3, warm_version=$4, warm_last_used_at=$5, updated_at=NOW()
		WHERE storage_id=$1`,
		storageID, sandboxTask, templateHash, version, lastUsed)
}

func (s *Store) UpdateStorageWarmSandboxFenced(ctx context.Context, storageID, owner string, expectedLeaseGen int64, sandboxTask, templateHash string, version int64, lastUsed *time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE storage_spaces
		SET warm_sandbox_task=$4, warm_template_hash=$5, warm_version=$6, warm_last_used_at=$7, updated_at=NOW()
		WHERE storage_id=$1 AND writer_owner=$2 AND lease_gen=$3 AND recovery_state=''`,
		storageID, owner, expectedLeaseGen, sandboxTask, templateHash, version, lastUsed)
}

func (s *Store) ListBoundStorageSandboxes(ctx context.Context, atespace string) ([]domain.StorageSpace, error) {
	ns := defaultStr(atespace, "default")
	return queryAll(ctx, s.db, `SELECT `+storageSpaceCols+` FROM storage_spaces
		WHERE atespace=$1 AND (warm_sandbox_task <> '' OR recovery_sandbox_task <> '')`,
		scanStorageSpace, ns)
}

func (s *Store) ClearStorageSandboxBindingByTask(ctx context.Context, atespace, sandboxTask string) error {
	ns := defaultStr(atespace, "default")
	return s.exec(ctx, `UPDATE storage_spaces
		SET warm_sandbox_task=CASE WHEN warm_sandbox_task=$2 THEN '' ELSE warm_sandbox_task END,
			warm_template_hash=CASE WHEN warm_sandbox_task=$2 THEN '' ELSE warm_template_hash END,
			warm_version=CASE WHEN warm_sandbox_task=$2 THEN 0 ELSE warm_version END,
			warm_last_used_at=CASE WHEN warm_sandbox_task=$2 THEN NULL ELSE warm_last_used_at END,
			recovery_state=CASE WHEN recovery_sandbox_task=$2 THEN '' ELSE recovery_state END,
			recovery_sandbox_task=CASE WHEN recovery_sandbox_task=$2 THEN '' ELSE recovery_sandbox_task END,
			recovery_error=CASE WHEN recovery_sandbox_task=$2 THEN '' ELSE recovery_error END,
			updated_at=NOW()
		WHERE atespace=$1 AND (warm_sandbox_task=$2 OR recovery_sandbox_task=$2)`,
		ns, sandboxTask)
}

func (s *Store) ClaimIdleWarmStorageSandbox(ctx context.Context, storageID, expectedTask string, idleBefore time.Time) (bool, error) {
	return s.execAffected(ctx, `UPDATE storage_spaces
		SET warm_sandbox_task='', warm_template_hash='', warm_version=0, warm_last_used_at=NULL, updated_at=NOW()
		WHERE storage_id=$1 AND warm_sandbox_task=$2 AND recovery_state=''
			AND (writer_owner='' OR writer_expires_at IS NULL OR writer_expires_at < NOW())
			AND warm_last_used_at IS NOT NULL AND warm_last_used_at < $3`,
		storageID, expectedTask, idleBefore.UTC())
}

func (s *Store) ListIdleWarmStorageSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.StorageSpace, error) {
	return queryAll(ctx, s.db, `SELECT `+storageSpaceCols+` FROM storage_spaces
		WHERE warm_sandbox_task <> '' AND recovery_state = ''
			AND (writer_owner='' OR writer_expires_at IS NULL OR writer_expires_at < NOW())
			AND warm_last_used_at IS NOT NULL AND warm_last_used_at < $1
		ORDER BY warm_last_used_at ASC LIMIT $2`,
		scanStorageSpace, idleBefore.UTC(), clampLimit(limit, 50, 200))
}

func (s *Store) CommitStorageVersion(ctx context.Context, storageID, owner string, expectedLeaseGen, baseVersion int64, manifestKey, sourceExecID string, entries []domain.StorageEntry, releaseLock bool) (domain.StorageVersion, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.StorageVersion{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var curVer, curGen int64
	var curOwner, curRecovery string
	var curExp sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT head_version, lease_gen, writer_owner, recovery_state, writer_expires_at FROM storage_spaces WHERE storage_id=$1 FOR UPDATE`, storageID).Scan(&curVer, &curGen, &curOwner, &curRecovery, &curExp); err != nil {
		return domain.StorageVersion{}, err
	}
	if curRecovery != "" {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage space in recovery state %s", domain.ErrConflict, curRecovery)
	}
	if curOwner != owner || curGen != expectedLeaseGen || (curExp.Valid && curExp.Time.Before(time.Now().UTC())) {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage write lease mismatch or expired", domain.ErrConflict)
	}
	if curVer != baseVersion {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage base version %d != head %d", domain.ErrConflict, baseVersion, curVer)
	}

	nextVer := baseVersion + 1
	var totalBytes int64
	for _, e := range entries {
		totalBytes += e.Size
	}
	fileCount := len(entries)

	var createdAt time.Time
	if err := tx.QueryRowContext(ctx, `INSERT INTO storage_versions (storage_id, version, parent_version, manifest_key, source_exec_id, total_bytes, file_count, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW()) RETURNING created_at`,
		storageID, nextVer, baseVersion, manifestKey, sourceExecID, totalBytes, fileCount).Scan(&createdAt); err != nil {
		return domain.StorageVersion{}, err
	}

	const batchSize = 500
	for start := 0; start < len(entries); start += batchSize {
		end := min(start+batchSize, len(entries))
		chunk := entries[start:end]
		paths := make([]string, len(chunk))
		sizes := make([]int64, len(chunk))
		modes := make([]int32, len(chunk))
		shas := make([]string, len(chunk))
		blobs := make([]string, len(chunk))
		cts := make([]string, len(chunk))
		for i, e := range chunk {
			mode := e.Mode & 0o777
			if mode == 0 {
				mode = 0o644
			}
			paths[i], sizes[i], modes[i], shas[i], blobs[i], cts[i] = e.Path, e.Size, int32(mode), e.SHA256, e.BlobKey, sanitizePGText(e.ContentType)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO storage_entries (storage_id, version, rel_path, size, mode, sha256, blob_key, content_type, updated_at)
			SELECT $1, $2, u.p, u.sz, u.md, u.sh, u.bk, u.ct, NOW()
			FROM UNNEST($3::text[], $4::bigint[], $5::int[], $6::text[], $7::text[], $8::text[]) AS u(p, sz, md, sh, bk, ct)`,
			storageID, nextVer, paths, sizes, modes, shas, blobs, cts); err != nil {
			return domain.StorageVersion{}, err
		}
	}

	if releaseLock {
		_, err = tx.ExecContext(ctx, `UPDATE storage_spaces
			SET head_version=$2, total_bytes=$3, file_count=$4, writer_owner='', writer_expires_at=NULL, updated_at=NOW()
			WHERE storage_id=$1`, storageID, nextVer, totalBytes, fileCount)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE storage_spaces
			SET head_version=$2, total_bytes=$3, file_count=$4, updated_at=NOW()
			WHERE storage_id=$1`, storageID, nextVer, totalBytes, fileCount)
	}
	if err != nil {
		return domain.StorageVersion{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.StorageVersion{}, err
	}
	return domain.StorageVersion{
		StorageID:     storageID,
		Version:       nextVer,
		ParentVersion: baseVersion,
		ManifestKey:   manifestKey,
		SourceExecID:  sourceExecID,
		TotalBytes:    totalBytes,
		FileCount:     fileCount,
		CreatedAt:     createdAt.UTC(),
	}, nil
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *Store) ListStorageEntries(ctx context.Context, storageID string, version int64, prefix string, limit int) ([]domain.StorageEntry, error) {
	pfx := strings.TrimSuffix(strings.TrimLeft(strings.TrimSpace(prefix), "/"), "/")
	lim := clampLimit(limit, 500, 10000)
	if pfx == "" {
		return queryAll(ctx, s.db, `SELECT storage_id, version, rel_path, size, mode, sha256, blob_key, content_type, updated_at
			FROM storage_entries WHERE storage_id=$1 AND version=$2 ORDER BY rel_path ASC LIMIT $3`,
			scanStorageEntry, storageID, version, lim)
	}
	return queryAll(ctx, s.db, `SELECT storage_id, version, rel_path, size, mode, sha256, blob_key, content_type, updated_at
		FROM storage_entries WHERE storage_id=$1 AND version=$2 AND (rel_path=$3 OR rel_path LIKE $4 ESCAPE '\')
		ORDER BY rel_path ASC LIMIT $5`,
		scanStorageEntry, storageID, version, pfx, escapeLikePattern(pfx)+"/%", lim)
}

func (s *Store) ListAllStorageEntries(ctx context.Context, storageID string, version int64) ([]domain.StorageEntry, error) {
	return queryAll(ctx, s.db, `SELECT storage_id, version, rel_path, size, mode, sha256, blob_key, content_type, updated_at
		FROM storage_entries WHERE storage_id=$1 AND version=$2 ORDER BY rel_path ASC`,
		scanStorageEntry, storageID, version)
}

func (s *Store) GetStorageEntry(ctx context.Context, storageID string, version int64, relPath string) (*domain.StorageEntry, error) {
	return queryOne(ctx, s.db, `SELECT storage_id, version, rel_path, size, mode, sha256, blob_key, content_type, updated_at
		FROM storage_entries WHERE storage_id=$1 AND version=$2 AND rel_path=$3`,
		scanStorageEntry, storageID, version, relPath)
}

func (s *Store) HasStorageBlobAtVersion(ctx context.Context, storageID string, version int64, sha string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM storage_entries WHERE storage_id=$1 AND version=$2 AND sha256=$3)`,
		storageID, version, sha).Scan(&exists)
	return exists, err
}

func (s *Store) GetStorageVersion(ctx context.Context, storageID string, version int64) (*domain.StorageVersion, error) {
	return queryOne(ctx, s.db, `SELECT storage_id, version, parent_version, manifest_key, source_exec_id, total_bytes, file_count, created_at
		FROM storage_versions WHERE storage_id=$1 AND version=$2`,
		func(sc rowScanner) (domain.StorageVersion, error) {
			var v domain.StorageVersion
			err := sc.Scan(&v.StorageID, &v.Version, &v.ParentVersion, &v.ManifestKey, &v.SourceExecID, &v.TotalBytes, &v.FileCount, &v.CreatedAt)
			return v, err
		}, storageID, version)
}

func (s *Store) ListStorageVersions(ctx context.Context, storageID string, limit int) ([]domain.StorageVersion, error) {
	return queryAll(ctx, s.db, `SELECT storage_id, version, parent_version, manifest_key, source_exec_id, total_bytes, file_count, created_at
		FROM storage_versions WHERE storage_id=$1 ORDER BY version DESC LIMIT $2`,
		func(sc rowScanner) (domain.StorageVersion, error) {
			var v domain.StorageVersion
			err := sc.Scan(&v.StorageID, &v.Version, &v.ParentVersion, &v.ManifestKey, &v.SourceExecID, &v.TotalBytes, &v.FileCount, &v.CreatedAt)
			return v, err
		}, storageID, clampLimit(limit, 20, 200))
}

func scanStorageEntry(sc rowScanner) (domain.StorageEntry, error) {
	var e domain.StorageEntry
	err := sc.Scan(&e.StorageID, &e.Version, &e.Path, &e.Size, &e.Mode, &e.SHA256, &e.BlobKey, &e.ContentType, &e.UpdatedAt)
	return e, err
}

func (s *Store) RecordStorageUploadedBlob(ctx context.Context, storageID, owner string, leaseGen int64, sha string, sizeBytes int64) error {
	return s.exec(ctx, `INSERT INTO storage_upload_receipts (storage_id, owner, lease_gen, sha256, size_bytes, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (storage_id, owner, lease_gen, sha256) DO UPDATE SET size_bytes=EXCLUDED.size_bytes`,
		storageID, owner, leaseGen, strings.ToLower(strings.TrimSpace(sha)), max(sizeBytes, 0))
}

func (s *Store) ListStorageUploadedBlobs(ctx context.Context, storageID, owner string, leaseGen int64) (map[string]int64, error) {
	type receiptRow struct {
		sha  string
		size int64
	}
	rows, err := queryAll(ctx, s.db, `SELECT sha256, size_bytes FROM storage_upload_receipts
		WHERE storage_id=$1 AND owner=$2 AND lease_gen=$3`,
		func(sc rowScanner) (receiptRow, error) {
			var r receiptRow
			return r, sc.Scan(&r.sha, &r.size)
		}, storageID, owner, leaseGen)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[strings.ToLower(strings.TrimSpace(r.sha))] = r.size
	}
	return out, nil
}

func (s *Store) DeleteStorageUploadedBlobs(ctx context.Context, storageID, owner string, leaseGen int64) error {
	return s.exec(ctx, `DELETE FROM storage_upload_receipts WHERE storage_id=$1 AND owner=$2 AND lease_gen=$3`,
		storageID, owner, leaseGen)
}

func (s *Store) CleanupExpiredStorageUploadReceipts(ctx context.Context, before time.Time) error {
	return s.exec(ctx, `DELETE FROM storage_upload_receipts WHERE created_at < $1`, before.UTC())
}
