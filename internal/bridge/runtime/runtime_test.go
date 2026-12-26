package runtime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestContextUsageCallableAndSkills(t *testing.T) {
	prof, u := &protocol.BridgeRuntimeProfile{ProfileID: "agt-a", AgentName: "统筹助手"}, TurnUsageAccumulator{}
	ctx := WithRuntimeProfile(WithCollabContext(WithTraceContext(context.Background(), " tr-1 ", " run-1 "), " agt-a ", " 统筹助手 ", " team-1 ", 2), prof)
	emptyMeta := u.ToDoneMeta("")
	u.AddUsage("gpt-4o", 120, 30, 20, 5)
	u.AddFromOMPMessage(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "model": "gpt-4o-2026", "usage": map[string]any{"input_tokens": float64(80), "output_tokens": float64(15), "cache_read_input_tokens": float64(10), "cache_creation_input_tokens": float64(4)}}})
	u.AddFromOMPMessage(map[string]any{"type": "message_end", "message": map[string]any{"role": "user", "usage": map[string]any{"input": float64(999)}}})
	meta, hint, dir := u.ToDoneMeta("fallback-model"), BuildCallableAgentsHint([]protocol.BridgeRuntimeCallableAgent{{AgentID: "agt-sec", AgentName: "安全审计", Description: "检查漏洞"}, {TaskName: "legacy-worker", Description: "执行脚本"}}), t.TempDir()
	e1, e2 := MaterializeSkills(dir, `[{"name":"Release Check!","content":"Run tests first."}]`), MaterializeSkills(dir, `{"go-lint":"---\nname: go-lint\ndescription: \"Lint Go code\"\n---\nRun go vet."}`)
	loaded, e3 := LoadSkillsFromDir(dir), CleanAndMaterializeSkills(dir, []protocol.BridgeRuntimeSkill{{Name: "only-one", Content: "New content"}})
	_, st := os.Stat(filepath.Join(dir, "go-lint"))
	reloaded := LoadSkillsFromDir(dir)
	var nilCtx context.Context
	if TraceIDFrom(nilCtx) != "" || ParentRunIDFrom(nilCtx) != "" || RuntimeProfileFrom(nilCtx) != nil || CollabFrom(nilCtx).TeamID != "" || TraceIDFrom(ctx) != "tr-1" || ParentRunIDFrom(ctx) != "run-1" || RuntimeProfileFrom(ctx) != prof || CollabFrom(ctx) != (CollabContext{CallerAgentID: "agt-a", CallerAgentName: "统筹助手", TeamID: "team-1", CallDepth: 2}) || emptyMeta != nil || meta["model"] != "gpt-4o-2026" || meta["input_tokens"] != int64(200) || meta["output_tokens"] != int64(45) || meta["cache_read_tokens"] != int64(30) || meta["cache_write_tokens"] != int64(9) || meta["llm_calls"] != 2 || BuildCallableAgentsHint(nil) != "" || !strings.Contains(hint, `target_agent_id="agt-sec"`) || !strings.Contains(hint, "安全审计") || !strings.Contains(hint, `task_name="legacy-worker"`) || e1 != nil || e2 != nil || e3 != nil || len(loaded) != 2 || loaded[0].Name != "go-lint" || loaded[0].Description != "Lint Go code" || loaded[1].Name != "releasecheck" || !strings.Contains(loaded[1].Content, "Run tests first.") || !os.IsNotExist(st) || len(reloaded) != 1 || reloaded[0].Name != "only-one" {
		t.Fatalf("context/usage/callable/skills failed")
	}
}
func TestProfileManagerCacheVersionAndStaleFallback(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	var ver atomic.Int64
	ver.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-Bridge-Token") != "tok-prof" || fail.Load() {
			http.Error(w, "err", If(fail.Load(), 500, 401))
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.BridgeRuntimeProfile{ProfileID: r.URL.Query().Get("id"), AgentName: "助手-" + r.URL.Query().Get("id"), TeamID: r.URL.Query().Get("team_id"), ConfigVersion: ver.Load()})
	}))
	defer srv.Close()
	mgr := NewProfileManager(srv.URL, "tok-prof")
	mgr.httpClient = srv.Client()
	p1, e1 := mgr.Resolve(context.Background(), "agt-1", "", 1)
	p2, e2 := mgr.Resolve(context.Background(), "agt-1", "", 1)
	c12 := calls.Load()
	ver.Store(2)
	p3, e3 := mgr.Resolve(context.Background(), "agt-1", "", 2)
	pt, e4 := mgr.Resolve(context.Background(), "agt-1", "team-alpha", 2)
	fail.Store(true)
	ps, e5 := mgr.Resolve(context.Background(), "agt-1", "", 3)
	if e1 != nil || p1.ConfigVersion != 1 || e2 != nil || p2 != p1 || c12 != 1 || e3 != nil || p3.ConfigVersion != 2 || e4 != nil || pt.TeamID != "team-alpha" || calls.Load() != 4 || e5 == nil || ps == nil || ps.ConfigVersion != 2 {
		t.Fatalf("resolve failed: c12=%d calls=%d errs=(%v,%v,%v,%v,%v)", c12, calls.Load(), e1, e2, e3, e4, e5)
	}
}
func TestReadLinesNormalizeHelpersAndSessionLockMap(t *testing.T) {
	var got []string
	var over int
	rErr := ReadLinesUnlimited(strings.NewReader("line-1\n"+strings.Repeat("x", 1<<20)+"\nline-3\n"), 64*1024, func(line []byte, ov bool) {
		if ov {
			over++
		} else {
			got = append(got, string(line))
		}
	})
	for _, tc := range [][2]string{{"", "default"}, {"   ", "default"}, {"...", "default"}, {"../..", "default"}, {"default", "default"}, {"sess-1", "sess-1"}, {"sa_agt-123_default", "sa_agt-123_default"}, {"v1.2_ok", "v1.2_ok"}} {
		if NormalizeSessionKey(tc[0]) != tc[1] {
			t.Fatalf("%q -> %q want %q", tc[0], NormalizeSessionKey(tc[0]), tc[1])
		}
	}
	ks := map[string]bool{NormalizeSessionKey("sess/1"): true, NormalizeSessionKey("sess:1"): true, NormalizeSessionKey("sess_1"): true, NormalizeSessionKey("sess1"): true}
	nA, nB, cA, cB, lb, tr := NormalizeSessionKey(strings.Repeat("a", 70)+"-1"), NormalizeSessionKey(strings.Repeat("a", 70)+"-2"), NormalizeSessionKey("中文会话A"), NormalizeSessionKey("中文会话B"), NewLimitedBuffer(8), TruncateToolText("abcdef", 4)
	_, _ = lb.Write([]byte("123456"))
	_, _ = lb.Write([]byte("7890"))
	var locks SessionLockMap
	uA, doneB := locks.Lock("agt-a:sess-1"), make(chan struct{})
	go func() { locks.Lock("agt-b:sess-2")(); close(doneB) }()
	select {
	case <-doneB:
	case <-time.After(time.Second):
		t.Fatal("different keys blocked")
	}
	uA()
	var active, maxAct atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			defer locks.Lock("same-key")()
			if cur := active.Add(1); cur > maxAct.Load() {
				maxAct.Store(cur)
			}
			time.Sleep(5 * time.Millisecond)
			active.Add(-1)
		})
	}
	wg.Wait()
	if rErr != nil || over != 1 || !slices.Equal(got, []string{"line-1", "line-3"}) || len(ks) != 4 || len(nA) > 64 || len(nB) > 64 || nA == nB || cA == "default" || cB == "default" || cA == cB || EffectiveBaseURL("https://claude.example/v1/messages/", "anthropic-messages") != "https://claude.example" || EffectiveBaseURL("https://openai.example/v1/", "openai-completions") != "https://openai.example/v1" || lb.String() != "12345678" || !strings.HasPrefix(tr, "abcd") || !strings.Contains(tr, "truncated") || maxAct.Load() != 1 {
		t.Fatalf("runtime unit invariants failed: maxAct=%d", maxAct.Load())
	}
}
func TestProp_BUG03_UnlimitedLinesBufferAndTruncate(t *testing.T) {
	type in struct {
		lens   []int
		capN   int
		chunks []string
	}
	testutil.Check(t, "BUG-03 ReadLinesUnlimited >64KB, LimitedBuffer & TruncateToolText", 303, 60, func(rng *rand.Rand) in {
		lens, cs := make([]int, 2+rng.Intn(4)), make([]string, 1+rng.Intn(6))
		for i := range lens {
			lens[i] = []int{1 + rng.Intn(200), 65*1024 + rng.Intn(16*1024), 96*1024 + 1 + rng.Intn(4*1024)}[rng.Intn(3)]
		}
		for i := range cs {
			cs[i] = testutil.RandString(rng, testutil.AlphaNum, 0, 40)
		}
		return in{lens, 1 + rng.Intn(128), cs}
	}, nil, func(tr in) error {
		const maxKeep = 96 * 1024
		var buf bytes.Buffer
		want, got, wantOver, gotOver := [][]byte(nil), [][]byte(nil), 0, 0
		for i, n := range tr.lens {
			line := bytes.Repeat([]byte{byte('a' + i%26)}, n)
			buf.Write(append(line, '\n'))
			if n > maxKeep {
				wantOver++
			} else {
				want = append(want, line[:n])
			}
		}
		err := ReadLinesUnlimited(&buf, maxKeep, func(l []byte, ov bool) {
			if ov {
				gotOver++
			} else {
				got = append(got, append([]byte(nil), l...))
			}
		})
		lb, full, badW := NewLimitedBuffer(tr.capN), strings.Join(tr.chunks, ""), false
		for _, c := range tr.chunks {
			n, we := lb.Write([]byte(c))
			badW = badW || we != nil || n != len(c)
		}
		if wantT := If(len(full) <= tr.capN, full, full[:min(len(full), tr.capN)]+"\n... [output truncated]"); err != nil || badW || gotOver != wantOver || !slices.EqualFunc(got, want, bytes.Equal) || lb.String() != full[:min(len(full), tr.capN)] || TruncateToolText(full, tr.capN) != wantT {
			return fmt.Errorf("BUG-03 failed: err=%w badW=%v over=%d/%d cap=%d", err, badW, gotOver, wantOver, tr.capN)
		}
		return nil
	})
}
func TestProp_BUG17_NormalizeSessionKeySafetyIdempotenceAndUniqueness(t *testing.T) {
	badChar := func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.')
	}
	triv := func(s string) bool { return s == "" || s == "default" || strings.Trim(s, ". /\\") == "" }
	testutil.Check(t, "BUG-17 NormalizeSessionKey properties", 317, 200, func(rng *rand.Rand) [2]string {
		p, c := testutil.RandString(rng, testutil.AlphaNum, 65, 80), testutil.RandIdent(rng, 1, 50)
		return [][2]string{{testutil.RandUnicodeString(rng, 0, 90), testutil.RandUnicodeString(rng, 0, 90)}, {p + "-a", p + "-b"}, {c, c + "/" + testutil.RandIdent(rng, 1, 5)}}[rng.Intn(3)]
	}, nil, func(p [2]string) error {
		for _, s := range p {
			if k := NormalizeSessionKey(s); len(k) == 0 || len(k) > 64 || k[0] == '.' || k[len(k)-1] == '.' || filepath.Base(k) != k || strings.ContainsFunc(k, badChar) || NormalizeSessionKey(k) != k {
				return fmt.Errorf("unsafe/non-idempotent %q -> %q", s, k)
			}
		}
		if a, b := strings.TrimSpace(p[0]), strings.TrimSpace(p[1]); a != b && !triv(a) && !triv(b) && NormalizeSessionKey(a) == NormalizeSessionKey(b) {
			return fmt.Errorf("collision: %q vs %q", a, b)
		}
		return nil
	})
}
func TestProp_BUG18_SessionLockMapDistinctKeysNeverBlock(t *testing.T) {
	const puncts = ":/-_@!."
	var locks SessionLockMap
	testutil.Check(t, "BUG-18 SessionLockMap distinct keys never block", 318, 100, func(rng *rand.Rand) [2]string {
		if rng.Intn(2) == 0 {
			p := testutil.RandString(rng, testutil.AlphaNum, 65, 90)
			return [2]string{p + "1", p + "2"}
		}
		i, base, tail := rng.Intn(len(puncts)), testutil.RandIdent(rng, 3, 10), testutil.RandIdent(rng, 2, 8)
		return [2]string{base + string(puncts[i]) + tail, base + string(puncts[(i+1+rng.Intn(len(puncts)-1))%len(puncts)]) + tail}
	}, nil, func(pair [2]string) error {
		for _, ks := range [][2]string{pair, {NormalizeSessionKey(pair[0]), NormalizeSessionKey(pair[1])}} {
			u1, done := locks.Lock(ks[0]), make(chan struct{})
			go func() { locks.Lock(ks[1])(); close(done) }()
			select {
			case <-done:
				u1()
			case <-time.After(300 * time.Millisecond):
				u1()
				return fmt.Errorf("blocked: %q vs %q", ks[0], ks[1])
			}
		}
		return nil
	})
}
func TestProp_BUG23_IPv4PreferredTransportDialsIPv4(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintf(w, "%s|%s", r.URL.Path, r.RemoteAddr) })}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	orig, tr := fmt.Sprintf("%p", http.DefaultTransport.(*http.Transport).DialContext), NewIPv4PreferredTransport()
	defer tr.CloseIdleConnections()
	cli, addr := &http.Client{Transport: tr, Timeout: 2 * time.Second}, ln.Addr().String()
	testutil.Check(t, "BUG-23 NewIPv4PreferredTransport dials IPv4", 323, 60, func(rng *rand.Rand) string { return "/" + testutil.RandIdent(rng, 2, 16) }, nil, func(path string) error {
		resp, err := cli.Get("http://" + addr + path)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if host, _, _ := net.SplitHostPort(strings.TrimPrefix(string(body), path+"|")); resp.StatusCode != 200 || net.ParseIP(host).To4() == nil || host != "127.0.0.1" {
			return fmt.Errorf("code=%d body=%q", resp.StatusCode, body)
		}
		return nil
	})
	if fmt.Sprintf("%p", http.DefaultTransport.(*http.Transport).DialContext) != orig {
		t.Fatal("mutated DefaultTransport")
	}
}

func TestEffectiveWorkDir(t *testing.T) {
	ws := t.TempDir()
	for _, d := range []string{".ax", ".state", "outputs", "inputs"} {
		if err := os.MkdirAll(filepath.Join(ws, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# rules"), 0o600)
	if got := EffectiveWorkDir(ws); got != ws {
		t.Fatalf("empty workspace: got %q want %q", got, ws)
	}
	repoA := filepath.Join(ws, "app-repo")
	if err := os.MkdirAll(filepath.Join(repoA, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveWorkDir(ws); got != repoA {
		t.Fatalf("single git repo: got %q want %q", got, repoA)
	}
	// Extra non-git user dir -> fall back to workspace root.
	other := filepath.Join(ws, "docs")
	if err := os.MkdirAll(other, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveWorkDir(ws); got != ws {
		t.Fatalf("git repo + extra user dir: got %q want %q", got, ws)
	}
	// Two git repos -> fall back to workspace root.
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveWorkDir(ws); got != ws {
		t.Fatalf("two git repos: got %q want %q", got, ws)
	}
	// Root itself is a git repo -> stay at root.
	_ = os.RemoveAll(other)
	if err := os.MkdirAll(filepath.Join(ws, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveWorkDir(ws); got != ws {
		t.Fatalf("root git repo: got %q want %q", got, ws)
	}
}

func TestMaterializeSkillsDownloadsAndExtractsBundle(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	writeEntry := func(name, content string, mode int64) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("SKILL.md", "---\nname: old\n---\nold", 0o644)
	writeEntry("scripts/check.sh", "#!/bin/sh\necho ok\n", 0o755)
	writeEntry("references/guide.md", "guide body", 0o644)
	writeEntry("../escape.txt", "should-be-skipped", 0o644)
	_ = tw.Close()
	_ = gw.Close()
	archive := buf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	skillsDir := filepath.Join(t.TempDir(), "skills")
	rawJSON, _ := json.Marshal([]protocol.BridgeRuntimeSkill{{
		Name:      "code-audit",
		Content:   "---\nname: code-audit\ndescription: Audit code\n---\nUse scripts/check.sh",
		BundleURL: srv.URL + "/internal/skill-bundles/sig/skb-1234567890ab",
	}})
	if err := MaterializeSkills(skillsDir, string(rawJSON)); err != nil {
		t.Fatalf("MaterializeSkills: %v", err)
	}
	scriptPath := filepath.Join(skillsDir, "code-audit", "scripts", "check.sh")
	st, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("expected bundled script at %s: %v", scriptPath, err)
	}
	if st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable perm on script, got %v", st.Mode())
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("path traversal entry should not be extracted")
	}
	loaded := LoadSkillsFromDir(skillsDir)
	if len(loaded) != 1 || !strings.Contains(loaded[0].Content, "Use scripts/check.sh") || !strings.Contains(loaded[0].Content, "scripts/check.sh") || !strings.Contains(loaded[0].Content, "references/guide.md") {
		t.Fatalf("unexpected loaded skill: %+v", loaded)
	}
	homeRoot := t.TempDir()
	SyncAgentsSkillsSymlinks(skillsDir, homeRoot)
	linkedScript := filepath.Join(homeRoot, ".agents", "skills", "code-audit", "scripts", "check.sh")
	if _, err := os.Stat(linkedScript); err != nil {
		t.Fatalf("expected ~/.agents/skills symlink to resolve bundled script %s: %v", linkedScript, err)
	}
}

func TestMatchApprovalPolicyCrossRuntimeAliases(t *testing.T) {
	cases := []struct {
		name     string
		patterns []string
		tool     string
		kind     string
		readOnly bool
		want     bool
	}{
		{"builtin run_shell exact", []string{"run_shell"}, "run_shell", "", false, true},
		{"builtin bash alias matches run_shell", []string{"bash"}, "run_shell", "", false, true},
		{"acp run_shell matches execute kind", []string{"run_shell"}, "echo OC_HITL", "execute", false, true},
		{"acp bash matches execute kind", []string{"bash"}, "ls -la", "execute", false, true},
		{"acp write_file matches edit kind", []string{"write_file"}, "foo.go", "edit", false, true},
		{"builtin write_file stays distinct from edit_file", []string{"write_file"}, "edit_file", "", false, false},
		{"builtin write alias matches write_file", []string{"write"}, "write_file", "", false, true},
		{"wildcard skips readonly", []string{"*"}, "read_file", "read", true, false},
		{"wildcard matches mutating tool", []string{"*"}, "echo hi", "execute", false, true},
		{"prefix wildcard matches mcp tool", []string{"mcp_*"}, "mcp_github_delete", "other", false, true},
		{"non-matching pattern returns false", []string{"run_shell"}, "list_files", "read", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchApprovalPolicy(tc.patterns, tc.tool, tc.kind, tc.readOnly); got != tc.want {
				t.Fatalf("MatchApprovalPolicy(%v, %q, %q, %v) = %v, want %v", tc.patterns, tc.tool, tc.kind, tc.readOnly, got, tc.want)
			}
		})
	}
}

func TestEvaluateToolPolicyAllowAskDeny(t *testing.T) {
	cases := []struct {
		name     string
		perms    map[string]string
		legacy   []string
		tool     string
		kind     string
		readOnly bool
		want     ToolPermissionAction
	}{
		{"default allow when empty", nil, nil, "run_shell", "", false, ToolActionAllow},
		{"explicit deny blocks run_shell", map[string]string{"run_shell": "deny"}, nil, "run_shell", "", false, ToolActionDeny},
		{"explicit deny matches ACP execute", map[string]string{"run_shell": "deny"}, nil, "echo hi", "execute", false, ToolActionDeny},
		{"exact allow overrides wildcard deny", map[string]string{"*": "deny", "read_file": "allow"}, nil, "read_file", "read", true, ToolActionAllow},
		{"wildcard deny blocks unmatched tool", map[string]string{"*": "deny", "read_file": "allow"}, nil, "write_file", "edit", false, ToolActionDeny},
		{"exact deny overrides prefix ask", map[string]string{"mcp_*": "ask", "mcp_danger": "deny"}, nil, "mcp_danger", "", false, ToolActionDeny},
		{"prefix ask matches sibling mcp", map[string]string{"mcp_*": "ask", "mcp_danger": "deny"}, nil, "mcp_safe", "", false, ToolActionAsk},
		{"exact allow overrides legacy wildcard ask", map[string]string{"edit_file": "allow"}, []string{"*"}, "edit_file", "", false, ToolActionAllow},
		{"same-tier conflict picks deny over ask", map[string]string{"bash": "deny"}, []string{"run_shell"}, "run_shell", "", false, ToolActionDeny},
		{"reject alias normalizes to deny", map[string]string{"write_file": "reject"}, nil, "write_file", "", false, ToolActionDeny},
		{"wildcard ask skips readonly", map[string]string{"*": "ask"}, nil, "list_files", "read", true, ToolActionAllow},
		{"explicit readonly deny still denies", map[string]string{"read_file": "deny"}, nil, "read_file", "read", true, ToolActionDeny},
		{"list_files allow overrides wildcard deny for builtin find_files", map[string]string{"*": "deny", "list_files": "allow"}, nil, "find_files", "", true, ToolActionAllow},
		{"list_files deny blocks builtin find_files", map[string]string{"list_files": "deny"}, nil, "find_files", "", true, ToolActionDeny},
		{"grep deny blocks builtin grep_search", map[string]string{"grep": "deny"}, nil, "grep_search", "", true, ToolActionDeny},
		{"omp prefixed write title denied by write_file", map[string]string{"write_file": "deny", "edit_file": "allow"}, nil, "write: /workspace/a.txt", "edit", false, ToolActionDeny},
		{"omp prefixed edit title stays allowed when only write_file denied", map[string]string{"write_file": "deny", "edit_file": "allow"}, nil, "edit: /workspace/a.txt", "edit", false, ToolActionAllow},
		{"opencode edit stays allowed when only write_file denied", map[string]string{"write_file": "deny"}, nil, "edit", "edit", false, ToolActionAllow},
		{"opencode read stays allowed when only list_files denied", map[string]string{"list_files": "deny"}, nil, "read", "read", true, ToolActionAllow},
		{"omp prefixed glob denied by list_files", map[string]string{"list_files": "deny"}, nil, "glob: *.go", "read", true, ToolActionDeny},
		{"generic acp edit title still caught by write_file deny via kind", map[string]string{"write_file": "deny"}, nil, "Apply changes to disk", "edit", false, ToolActionDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EvaluateToolPolicy(tc.perms, tc.legacy, tc.tool, tc.kind, tc.readOnly); got != tc.want {
				t.Fatalf("EvaluateToolPolicy(%v, %v, %q, %q, %v) = %q, want %q", tc.perms, tc.legacy, tc.tool, tc.kind, tc.readOnly, got, tc.want)
			}
		})
	}
	if !HasRestrictiveToolPolicy(map[string]string{"run_shell": "deny"}, nil) {
		t.Fatal("expected HasRestrictiveToolPolicy=true for deny")
	}
	if HasRestrictiveToolPolicy(map[string]string{"run_shell": "allow"}, nil) {
		t.Fatal("expected HasRestrictiveToolPolicy=false when all rules are allow")
	}
}

func TestCleanAndMaterializeSkillsPersistsDiskFingerprint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	skills := []protocol.BridgeRuntimeSkill{{Name: "vehicle-config", Content: "# sku\nuse script"}}
	if err := CleanAndMaterializeSkills(dir, skills); err != nil {
		t.Fatalf("first materialize: %v", err)
	}
	// Plant a sentinel file inside the skill dir and clear in-memory hash cache to simulate container wake.
	sentinel := filepath.Join(dir, "vehicle-config", "sentinel.csv")
	if err := os.WriteFile(sentinel, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsMu.Lock()
	delete(skillsHashes, dir)
	skillsMu.Unlock()

	if err := CleanAndMaterializeSkills(dir, skills); err != nil {
		t.Fatalf("second materialize after wake: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("expected disk .fingerprint hit to skip rm -rf and preserve extracted files: %v", err)
	}
}

func TestMergeSessionSystemPromptAndEffectiveCollab(t *testing.T) {
	if got, ov := MergeSessionSystemPrompt("base", false, SessionTurnConfig{SystemPrompt: "extra", SystemPromptMode: "append"}); got != "base\n\nextra" || ov {
		t.Fatalf("append mismatch: got=%q ov=%v", got, ov)
	}
	if got, ov := MergeSessionSystemPrompt("base", false, SessionTurnConfig{SystemPrompt: "only", SystemPromptMode: "override"}); got != "only" || !ov {
		t.Fatalf("override mismatch: got=%q ov=%v", got, ov)
	}
	if got, ov := MergeSessionSystemPrompt("base", false, SessionTurnConfig{SystemPrompt: "legacy"}); got != "legacy" || !ov {
		t.Fatalf("default legacy override mismatch: got=%q ov=%v", got, ov)
	}

	bFalse, bTrue := false, true
	cfgOn := bridgecfg.Config{Collab: bridgecfg.CollabConfig{Enabled: true, AllowedAgents: []string{"worker-a", "worker-b"}}}
	if en, _ := EffectiveSessionCollab(cfgOn, nil, SessionTurnConfig{CollabEnabled: &bFalse}); en {
		t.Fatal("expected session collab_enabled=false to disable collab")
	}
	if en, csv := EffectiveSessionCollab(cfgOn, nil, SessionTurnConfig{CollabAllowedAgents: []string{"worker-a"}}); !en || csv != "worker-a" {
		t.Fatalf("expected narrowed allowlist worker-a, got en=%v csv=%q", en, csv)
	}
	if en, _ := EffectiveSessionCollab(cfgOn, nil, SessionTurnConfig{CollabAllowedAgents: []string{"worker-c"}}); en {
		t.Fatal("expected disjoint intersection to disable collab")
	}
	cfgOff := bridgecfg.Config{}
	if en, _ := EffectiveSessionCollab(cfgOff, nil, SessionTurnConfig{CollabEnabled: &bTrue, CollabAllowedAgents: []string{"worker-a"}}); en {
		t.Fatal("expected session unable to escalate collab when agent has collab disabled")
	}
}
