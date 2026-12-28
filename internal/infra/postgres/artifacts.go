package postgres

import (
	"context"
	"net/url"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *Store) UpsertArtifactMeta(ctx context.Context, art protocol.ArtifactInfo) error {
	ts := utcOrNow(art.LastModified)
	return s.exec(ctx, `INSERT INTO artifact_metadata (object_key, atespace, task_name, filename, size_bytes, content_type, sha256, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)
		ON CONFLICT (object_key) DO UPDATE SET
			atespace=EXCLUDED.atespace,
			task_name=EXCLUDED.task_name,
			filename=EXCLUDED.filename,
			size_bytes=EXCLUDED.size_bytes,
			content_type=CASE WHEN EXCLUDED.content_type<>'' THEN EXCLUDED.content_type ELSE artifact_metadata.content_type END,
			sha256=CASE WHEN EXCLUDED.sha256<>'' THEN EXCLUDED.sha256 ELSE artifact_metadata.sha256 END,
			updated_at=EXCLUDED.updated_at`,
		art.Key, defaultStr(art.Atespace, "default"), art.Task, art.Filename, art.Size, art.ContentType, art.SHA256, ts)
}

func (s *Store) DeleteArtifactMeta(ctx context.Context, objectKey string) error {
	return s.exec(ctx, `DELETE FROM artifact_metadata WHERE object_key=$1`, objectKey)
}

func (s *Store) DeleteTaskArtifactMeta(ctx context.Context, atespace, taskName string) error {
	return s.exec(ctx, `DELETE FROM artifact_metadata WHERE atespace=$1 AND task_name=$2`, defaultStr(atespace, "default"), taskName)
}

func (s *Store) CountArtifactsByTask(ctx context.Context, atespace string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_name, COUNT(*) FROM artifact_metadata WHERE ($1='' OR atespace=$1) GROUP BY task_name`, atespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var task string
		var cnt int
		if err := rows.Scan(&task, &cnt); err != nil {
			return nil, err
		}
		out[task] = cnt
	}
	return out, rows.Err()
}

func (s *Store) ListArtifactMeta(ctx context.Context, atespace, taskName string) ([]protocol.ArtifactInfo, error) {
	return queryAll(ctx, s.db, `SELECT object_key, atespace, task_name, filename, size_bytes, content_type, sha256, updated_at
		FROM artifact_metadata
		WHERE ($1='' OR atespace=$1) AND ($2='' OR task_name=$2)
		ORDER BY updated_at DESC`,
		func(sc rowScanner) (protocol.ArtifactInfo, error) {
			var a protocol.ArtifactInfo
			var ts time.Time
			err := sc.Scan(&a.Key, &a.Atespace, &a.Task, &a.Filename, &a.Size, &a.ContentType, &a.SHA256, &ts)
			if err == nil {
				a.LastModified = ts
				a.DownloadPath = "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(a.Key)
			}
			return a, err
		}, atespace, taskName)
}
