package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestArtifactMetadataIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	now := time.Now().UTC().Truncate(time.Microsecond)

	h.noErr(
		s.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{Key: "default/t1/a.txt", Atespace: "default", Task: "t1", Filename: "a.txt", Size: 10, ContentType: "text/plain", SHA256: "aaa", LastModified: now}),
		s.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{Key: "default/t1/b.txt", Atespace: "default", Task: "t1", Filename: "b.txt", Size: 20, ContentType: "text/plain", SHA256: "bbb", LastModified: now.Add(time.Second)}),
		s.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{Key: "default/t2/c.txt", Atespace: "default", Task: "t2", Filename: "c.txt", Size: 30, ContentType: "text/plain", SHA256: "ccc", LastModified: now}),
		s.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{Key: "team-b/t1/d.txt", Atespace: "team-b", Task: "t1", Filename: "d.txt", Size: 40, ContentType: "text/plain", SHA256: "ddd", LastModified: now}),
	)

	// Upsert updates existing key without duplicating count.
	h.noErr(s.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{Key: "default/t1/a.txt", Atespace: "default", Task: "t1", Filename: "a.txt", Size: 99, ContentType: "text/plain", SHA256: "aaa2", LastModified: now.Add(2 * time.Second)}))

	counts, err := s.CountArtifactsByTask(ctx, "default")
	h.noErr(err)
	h.chk(counts["t1"] == 2 && counts["t2"] == 1 && len(counts) == 2, "unexpected counts: %v", counts)

	list, err := s.ListArtifactMeta(ctx, "default", "t1")
	h.noErr(err)
	h.chk(len(list) == 2 && list[0].Filename == "a.txt" && list[0].Size == 99 && list[0].SHA256 == "aaa2", "unexpected list: %+v", list)

	h.noErr(s.DeleteArtifactMeta(ctx, "default/t1/b.txt"))
	counts, err = s.CountArtifactsByTask(ctx, "default")
	h.noErr(err)
	h.chk(counts["t1"] == 1, "expected t1=1 after single delete, got %v", counts)

	h.noErr(s.DeleteTaskArtifactMeta(ctx, "default", "t1"))
	counts, err = s.CountArtifactsByTask(ctx, "default")
	h.noErr(err)
	h.chk(counts["t1"] == 0 && counts["t2"] == 1, "expected t1 deleted only in default: %v", counts)

	teamBCounts, err := s.CountArtifactsByTask(ctx, "team-b")
	h.noErr(err)
	h.chk(teamBCounts["t1"] == 1, "expected team-b/t1 untouched: %v", teamBCounts)
}
