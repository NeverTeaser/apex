package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUploadSkillZipSingleBatchSecurityAndSignedMountURL(t *testing.T) {
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})
	meta, obj := testutil.NewMemMeta(), testutil.NewMemObj()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default",
		PlatformHost:    "ax-platform.ax-system.svc.cluster.local",
		PlatformPort:    8080,
		BridgeToken:     "test-bridge-token",
	}, &fakeAXClient{}, nil, obj, NewSessionHub(), nil, "").WithMetadataStore(meta)

	// 1. Single skill wrapped in a top-level folder with scripts & references.
	singleZip := buildTestZip(t, map[string]string{
		"__MACOSX/._junk":              "ignore",
		"code-audit/SKILL.md":          "---\nname: Code Audit\ndescription: Audit Go repos\nversion: 2.1.0\ncategory: coding\n---\nRun scripts/audit.sh first.\n",
		"code-audit/scripts/audit.sh":  "#!/bin/sh\necho audit-ok\n",
		"code-audit/references/ref.md": "# checklist\n",
	})
	res, err := svc.UploadSkillZip(ctx, SkillZipUploadOptions{Filename: "code-audit.zip", ZipData: singleZip})
	if err != nil {
		t.Fatalf("UploadSkillZip single failed: %v", err)
	}
	if len(res.Skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(res.Skills))
	}
	sk := res.Skills[0]
	if sk.Name != "Code Audit" || sk.Slug != "code-audit" || sk.Version != "2.1.0" || sk.Category != "coding" || !strings.HasPrefix(sk.BundleURL, skillBundleScheme+"skb-") {
		t.Fatalf("unexpected imported skill: %+v", sk)
	}
	if res.FileCounts[sk.ID] != 3 {
		t.Fatalf("expected 3 files in bundle, got %d", res.FileCounts[sk.ID])
	}

	// Signed download URL round-trip & signature check.
	dlURL := svc.SkillBundleDownloadURL(sk.BundleURL)
	if !strings.Contains(dlURL, "/internal/skill-bundles/") {
		t.Fatalf("expected signed internal URL, got %q", dlURL)
	}
	bundleID := strings.TrimPrefix(sk.BundleURL, skillBundleScheme)
	if !svc.VerifySkillBundleSignature(bundleID, svc.SkillBundleSignature(bundleID)) {
		t.Fatal("expected valid signature")
	}
	if rawTarGz, gerr := svc.GetSkillBundle(ctx, bundleID); gerr != nil || len(rawTarGz) == 0 {
		t.Fatalf("GetSkillBundle failed: len=%d err=%v", len(rawTarGz), gerr)
	}

	// resolveSkillsByIDs propagates signed BundleURL for sandbox mounting.
	resolved, ids := svc.resolveSkillsByIDs(ctx, "default", []string{sk.ID}, nil)
	if len(ids) != 1 || len(resolved) != 1 || resolved[0].BundleURL != dlURL {
		t.Fatalf("expected resolved skill with signed bundle_url=%q, got %+v", dlURL, resolved)
	}

	// 2. Multi-skill pack ZIP batch import.
	packZip := buildTestZip(t, map[string]string{
		"skills-pack/alpha/SKILL.md":       "---\nname: Alpha\ndescription: Alpha skill\n---\nAlpha body",
		"skills-pack/alpha/scripts/a.py":   "print('a')",
		"skills-pack/beta/SKILL.md":        "---\nname: Beta\ndescription: Beta skill\n---\nBeta body",
		"skills-pack/beta/references/b.md": "ref b",
	})
	packRes, err := svc.UploadSkillZip(ctx, SkillZipUploadOptions{Filename: "skills-pack.zip", ZipData: packZip})
	if err != nil {
		t.Fatalf("UploadSkillZip pack failed: %v", err)
	}
	if len(packRes.Skills) != 2 {
		t.Fatalf("expected 2 skills from pack, got %d", len(packRes.Skills))
	}

	// 3. Reject Zip Slip and missing SKILL.md.
	badSlip := buildTestZip(t, map[string]string{"../evil.sh": "rm -rf /", "SKILL.md": "bad"})
	if _, err := svc.UploadSkillZip(ctx, SkillZipUploadOptions{Filename: "bad.zip", ZipData: badSlip}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on Zip Slip, got %v", err)
	}
	noSkillMD := buildTestZip(t, map[string]string{"README.md": "hello"})
	if _, err := svc.UploadSkillZip(ctx, SkillZipUploadOptions{Filename: "noskill.zip", ZipData: noSkillMD}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument when SKILL.md missing, got %v", err)
	}
}
