package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestProp_BUG01_CoreDNSIPAliasRoundTrip(t *testing.T) {
	testutil.Check(t, "BUG-01 IP alias bijection", 101, 200,
		func(rng *rand.Rand) [2]string {
			return [2]string{testutil.RandIPv4(rng), testutil.RandIdent(rng, 3, 10) + ".internal"}
		}, nil,
		func(in [2]string) error {
			host, legacy := ipToAliasDomain(net.ParseIP(in[0]), in[1]), ipToAliasDomain(net.ParseIP(in[0]), DefaultEgressAliasDomain)
			g1, ok1 := aliasDomainToIP(host, in[1])
			g2, ok2 := aliasDomainToIP(legacy, in[1])
			if !strings.HasSuffix(host, "."+in[1]) || !ok1 || g1 != in[0] || !ok2 || g2 != in[0] {
				return fmt.Errorf("ip=%s dom=%s host=%s g1=%q(%v) g2=%q(%v)", in[0], in[1], host, g1, ok1, g2, ok2)
			}
			return nil
		})
}

func TestProp_BUG02_MinIODeployManifestPinned(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "minio.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if img, ok := strings.CutPrefix(strings.TrimSpace(line), "image:"); ok {
			img = strings.TrimSpace(img)
			if strings.HasSuffix(img, ":latest") || strings.HasPrefix(img, "minio/minio:") || img == "minio/minio" || (!strings.Contains(img, ":") && !strings.Contains(img, "@sha256:")) {
				t.Fatalf("BUG-02 unpinned/deprecated MinIO image %q", img)
			}
		}
	}
}

func TestProp_BUG04_ActiveRunSuffixReconstruction(t *testing.T) {
	type arg struct {
		n, split int
		chunks   []string
	}
	testutil.Check(t, "BUG-04 suffix fold equivalence", 104, 150,
		func(rng *rand.Rand) arg {
			n := 1 + rng.Intn(40)
			cs := make([]string, n)
			for i := range cs {
				cs[i] = testutil.RandString(rng, testutil.AlphaNum, 1, 12)
			}
			return arg{n, rng.Intn(n + 3), cs}
		}, nil,
		func(in arg) error {
			now, evs := time.Now().UTC(), make([]domain.RunEventRecord, in.n)
			for i, c := range in.chunks {
				tp := pick(i%3 == 0, protocol.EventThinking, protocol.EventDelta)
				evs[i] = domain.RunEventRecord{Seq: i + 1, RunID: "r1", EventType: tp, CreatedAt: now, Event: protocol.BridgeEvent{ReqID: "r1", Type: tp, Content: c}}
			}
			full, _, lastSeq := FoldEventsToTurn(evs, "builtin", "s1")
			tb := NewTurnBuilder("builtin")
			for _, pass := range []bool{true, false} {
				for _, e := range evs {
					if (e.Seq <= in.split) == pass {
						tb.Apply(e.Event)
					}
				}
			}
			rebuilt := tb.Build(now)
			if lastSeq != in.n || rebuilt.Content != full.Content || len(rebuilt.Steps) != len(full.Steps) {
				return fmt.Errorf("split=%d lastSeq=%d mismatch", in.split, lastSeq)
			}
			return nil
		})
}

func TestProp_BUG05_DispatchAsyncLeavesRequestsClean(t *testing.T) {
	testutil.Check(t, "BUG-05 DispatchAsync clean", 105, 100, func(rng *rand.Rand) int { return 1 + rng.Intn(20) }, nil,
		func(n int) error {
			hub := NewSessionHub()
			sess, cleanup := hub.RegisterBridge("default", "w1", "builtin")
			defer cleanup()
			for i := range n {
				if err := hub.DispatchAsync("default", "w1", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: fmt.Sprintf("a-%d", i), Content: "hi"}); err != nil {
					return err
				}
				<-sess.Downlink
			}
			hub.mu.RLock()
			rc := len(hub.requests)
			hub.mu.RUnlock()
			if rc != 0 {
				return fmt.Errorf("leaked %d hub.requests", rc)
			}
			return nil
		})
}

func TestProp_BUG06_InvokeIdleTimeoutResets(t *testing.T) {
	testutil.Check(t, "BUG-06 idle timeout reset", 106, 20, func(rng *rand.Rand) int { return 2 + rng.Intn(5) }, nil,
		func(steps int) error {
			hub := NewSessionHub()
			svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "")
			svc.idleTimeoutUnit = 10 * time.Millisecond
			sess, cleanup := hub.RegisterBridge("default", "a1", "builtin")
			defer cleanup()
			go func() {
				m := <-sess.Downlink
				for range steps {
					time.Sleep(4 * time.Millisecond)
					hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "a1", ReqID: m.ReqID, Type: protocol.EventDelta, Content: "x"})
				}
				hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "a1", ReqID: m.ReqID, Type: protocol.EventDone})
			}()
			ar := false
			if res, err := svc.invokeTaskWithTeam(context.Background(), "default", "a1", "", domain.InvokeRequest{Message: "go", AutoResume: &ar, TimeoutSeconds: 1}); err != nil || len(res.Content) != steps {
				return fmt.Errorf("steps=%d err=%w content=%q", steps, err, res.Content)
			}
			return nil
		})
}

func TestProp_BUG07_BUG12_TerminalAtomicityAndSingleBoardCard(t *testing.T) {
	testutil.Check(t, "BUG-07/BUG-12 finish vs cancel", 107, 60, func(rng *rand.Rand) bool { return rng.Intn(2) == 0 }, nil,
		func(cancelFirst bool) error {
			store := testutil.NewMemMeta()
			store.Teams["t1"] = domain.AgentTeam{ID: "t1", Atespace: "default", Name: "T1", LeaderTask: "lead"}
			store.Runs["r1"] = &domain.AgentRun{ID: "r1", Atespace: "default", TaskName: "w1", TeamID: "t1", SessionID: "s1", Source: domain.RunSourceCollab, Status: "running", CreatedAt: time.Now().UTC()}
			svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
			var wg sync.WaitGroup
			var cancelErr error
			wg.Go(func() {
				if !cancelFirst {
					time.Sleep(time.Microsecond)
				}
				_, cancelErr = svc.CancelRun(context.Background(), "default", "w1", "r1")
			})
			wg.Go(func() {
				if cancelFirst {
					time.Sleep(time.Microsecond)
				}
				svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: "w1", ReqID: "r1", Type: protocol.EventDone})
				svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: "w1", ReqID: "r1", Type: protocol.EventDone})
			})
			wg.Wait()
			r := store.Runs["r1"]
			if (r.Status != "completed" && r.Status != "canceled") || (r.Status == "completed" && !errors.Is(cancelErr, domain.ErrConflict)) || len(store.Board["t1"]) != 1 {
				return fmt.Errorf("status=%q cancelErr=%w cards=%d", r.Status, cancelErr, len(store.Board["t1"]))
			}
			return nil
		})
}

func TestProp_BUG09_ArtifactTenantPrefixIsolation(t *testing.T) {
	testutil.Check(t, "BUG-09 ListArtifacts tenant prefix", 109, 100,
		func(rng *rand.Rand) [2]string {
			return [2]string{testutil.RandIdent(rng, 3, 10), testutil.RandIdent(rng, 3, 10)}
		}, nil,
		func(in [2]string) error {
			var capPrefix string
			store := testutil.NewMemObj()
			store.OnList = func(p string) { capPrefix = p }
			svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, store, NewSessionHub(), nil, "")
			ctx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Role: "admin"}, AuthType: "api_key", TenantID: in[0], Scopes: []string{"*"}, AllowedAgents: []string{in[1]}}), in[0])
			if _, _, err := svc.ListArtifacts(ctx, "", ""); err != nil || capPrefix != in[0]+"/" {
				return fmt.Errorf("prefix=%q want %q err=%w", capPrefix, in[0]+"/", err)
			}
			return nil
		})
}

func TestProp_BUG10_SingleDefaultModelPerTenant(t *testing.T) {
	testutil.Check(t, "BUG-10 single default model per tenant", 110, 80,
		func(rng *rand.Rand) []string {
			ts, out := []string{"t-a", "t-b", "t-c"}, make([]string, 2+rng.Intn(8))
			for i := range out {
				out[i] = ts[rng.Intn(len(ts))]
			}
			return out
		}, nil,
		func(seq []string) error {
			store := testutil.NewMemMeta()
			svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
			for i, ten := range seq {
				if _, err := svc.UpsertModelConfig(domain.WithActiveTenant(context.Background(), ten), domain.UpsertModelConfigRequest{ID: fmt.Sprintf("m-%d", i), Name: fmt.Sprintf("m-%d", i), ModelID: fmt.Sprintf("gpt-%d", i), BaseURL: "https://api.example.com/v1", IsDefault: true}); err != nil {
					return err
				}
			}
			counts := map[string]int{}
			for _, m := range store.Models {
				if m.IsDefault && !m.IsShared {
					if counts[m.TenantID]++; counts[m.TenantID] > 1 {
						return fmt.Errorf("tenant %q has >1 defaults", m.TenantID)
					}
				}
			}
			return nil
		})
}

func TestProp_BUG11_StaleRunPredicateAndAbortAll(t *testing.T) {
	type arg struct {
		age, idle int
		online    bool
	}
	testutil.Check(t, "BUG-11 stale predicate", 111, 200,
		func(rng *rand.Rand) arg { age := rng.Intn(1800); return arg{age, rng.Intn(age + 1), rng.Intn(2) == 0} }, nil,
		func(in arg) error {
			hub := NewSessionHub()
			if in.online {
				_, cleanup := hub.RegisterBridge("default", "a1", "builtin")
				defer cleanup()
			}
			svc, now := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, ""), time.Now().UTC()
			got := svc.isRunStale(&domain.AgentRun{ID: "r1", Atespace: "default", TaskName: "a1", Status: "running", CreatedAt: now.Add(-time.Duration(in.age) * time.Second)}, now.Add(-time.Duration(in.idle)*time.Second))
			want := in.age > 1200 || in.idle > 300 || (!in.online && in.idle > 45)
			if in.age != 1200 && in.idle != 300 && in.idle != 45 && got != want {
				return fmt.Errorf("age=%d idle=%d online=%v got=%v want=%v", in.age, in.idle, in.online, got, want)
			}
			return nil
		})
}

func TestProp_BUG21_CollabRecursionAndSelfCallGuards(t *testing.T) {
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "")
	type arg struct {
		depth int
		name  string
	}
	testutil.Check(t, "BUG-21 collab guards", 121, 150,
		func(rng *rand.Rand) arg { return arg{3 + rng.Intn(10), testutil.RandIdent(rng, 3, 12)} }, nil,
		func(in arg) error {
			for _, req := range []domain.CollabCallRequest{{CallerTask: in.name, TaskName: "other", Prompt: "hi", CallDepth: in.depth}, {CallerTask: in.name, TaskName: in.name, Prompt: "hi"}, {CallerTask: "sub-" + in.name, TargetTemplate: "pi", Prompt: "hi"}} {
				if _, err := svc.CallSubAgent(context.Background(), req); !errors.Is(err, domain.ErrInvalidArgument) {
					return fmt.Errorf("req=%+v err=%w", req, err)
				}
			}
			return nil
		})
}

func TestProp_BUG22_SanitizeSlugOptionalNeverAgent(t *testing.T) {
	safeSlug := regexp.MustCompile(`^[a-z0-9-]*$`)
	testutil.Check(t, "BUG-22 sanitizeSlugOptional", 122, 250,
		func(rng *rand.Rand) string { return testutil.RandUnicodeString(rng, 0, 40) }, testutil.ShrinkString,
		func(raw string) error {
			if got := sanitizeSlugOptional(raw, 24); len(got) > 24 || !safeSlug.MatchString(got) || (!strings.Contains(strings.ToLower(raw), "agent") && got == "agent") {
				return fmt.Errorf("raw=%q -> %q", raw, got)
			}
			return nil
		})
}

func TestProp_BUG24_ParseEgressTargetProperties(t *testing.T) {
	type arg struct {
		ip, scheme string
		port       int
	}
	testutil.Check(t, "BUG-24 parseEgressTarget", 124, 200,
		func(rng *rand.Rand) arg {
			return arg{testutil.RandIPv4(rng), []string{"http", "https"}[rng.Intn(2)], 1 + rng.Intn(65534)}
		}, nil,
		func(in arg) error {
			rules, aliases, err := parseEgressTarget(fmt.Sprintf("%s://%s:%d/mcp", in.scheme, in.ip, in.port), "https", "egress.internal")
			wantPort := pick((in.scheme == "http" && in.port == 80) || (in.scheme == "https" && in.port == 443), 0, in.port)
			if err != nil || len(rules) != 1 || rules[0].Scheme != in.scheme || rules[0].Port != wantPort || aliases[in.ip] != rules[0].Hostname {
				return fmt.Errorf("in=%+v rules=%+v err=%w", in, rules, err)
			}
			if _, _, ierr := parseEgressTarget("https://ok.com\n1.2.3.4 evil.com", "https", "egress.internal"); ierr == nil {
				return fmt.Errorf("newline injection not rejected")
			}
			return nil
		})
}

func TestProp_BUG25_WorkspaceDefaultResourcesAndValidation(t *testing.T) {
	svc := NewHubService(config.Config{}, nil, nil, nil, NewSessionHub(), nil, "")
	if svc.defaultTaskCPU() != "500m" || svc.defaultTaskMemory() != "1Gi" {
		t.Fatal("unexpected defaults")
	}
	testutil.Check(t, "BUG-25 invalid resource rejection", 125, 150,
		func(rng *rand.Rand) string { return "bad-" + testutil.RandString(rng, testutil.AlphaLower, 1, 10) }, nil,
		func(bad string) error {
			if validateResourceLimits(bad, "1Gi") == nil || validateResourceLimits("500m", bad) == nil {
				return fmt.Errorf("accepted %q", bad)
			}
			return nil
		})
}

func TestProp_BUG29_LifecycleClampAndStartCoalescing(t *testing.T) {
	store := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	testutil.Check(t, "BUG-29 limit clamping", 129, 150, func(rng *rand.Rand) int { return rng.Intn(400) - 100 }, nil,
		func(limit int) error {
			rep, err := svc.Lifecycle(context.Background(), "default", "", "24h", "", limit, 0)
			want := pick(limit <= 0, 25, min(limit, 100))
			if err != nil || len(rep.Events) != 1 || rep.Events[0].ID != int64(want) {
				return fmt.Errorf("limit=%d got=%+v err=%w", limit, rep.Events, err)
			}
			return nil
		})
	id1, _ := store.BeginAgentStart(context.Background(), "default", "t1", "invoke", "s1")
	id2, _ := store.BeginAgentStart(context.Background(), "default", "t1", "invoke", "s1")
	if id1 == 0 || id2 != 0 {
		t.Fatalf("coalescing failed: %d %d", id1, id2)
	}
}

func TestProp_BUG31_TemplateWorkspaceHashAndSiblingSafety(t *testing.T) {
	type arg struct {
		id    string
		files []domain.TemplateFile
	}
	testutil.Check(t, "BUG-31 template workspace revision", 131, 150,
		func(rng *rand.Rand) arg {
			fs := make([]domain.TemplateFile, 2+rng.Intn(6))
			for i := range fs {
				fs[i] = domain.TemplateFile{Path: fmt.Sprintf("f%d.py", i), Content: testutil.RandString(rng, testutil.AlphaNum, 1, 32)}
			}
			return arg{testutil.RandIdent(rng, 2, 30), fs}
		}, nil,
		func(in arg) error {
			t1, rev := domain.AgentTemplate{ID: in.id, BaseRunner: "cli-json", DefaultImage: "img@sha256:1", Files: in.files}, make([]domain.TemplateFile, len(in.files))
			for i := range in.files {
				rev[len(in.files)-1-i] = in.files[i]
			}
			t2 := t1
			t2.Files = rev
			w1, w2 := templateDefaultWorkspace(t1), templateDefaultWorkspace(t2)
			if w1 != w2 || len(systemWorkspaceNameForResources(w1, "500m", "1Gi")) > 63 || !isWorkspaceForTemplate(w1+"-500m-1gi", in.id) || isWorkspaceForTemplate("ws-tpl-"+templateWorkspaceSlug(in.id)+"-sibling-500m-1gi", in.id) {
				return fmt.Errorf("w1=%q w2=%q id=%q", w1, w2, in.id)
			}
			return nil
		})
	cmd := shellDownloadCmd("http://hub/bin", "/tmp/bin")
	for _, tool := range []string{"curl", "wget", "python3"} {
		if !strings.Contains(cmd, tool) {
			t.Fatalf("missing %s fallback", tool)
		}
	}
}

func TestProp_BUG32_MapEndUserSessionIDIsolation(t *testing.T) {
	testutil.Check(t, "BUG-32 MapEndUserSessionID isolation", 132, 250,
		func(rng *rand.Rand) [3]string {
			return [3]string{testutil.RandIdent(rng, 2, 20), testutil.RandIdent(rng, 2, 20), testutil.RandIdent(rng, 1, 48)}
		}, nil,
		func(in [3]string) error {
			u1, u2, sid := in[0], pick(in[0] == in[1], in[1]+"x", in[1]), in[2]
			_, m1, err1 := MapEndUserSessionID(domain.WithEndUserID(context.Background(), u1), sid)
			_, m2, err2 := MapEndUserSessionID(domain.WithEndUserID(context.Background(), u2), sid)
			_, m1Again, err3 := MapEndUserSessionID(domain.WithEndUserID(context.Background(), u1), m1)
			if err1 != nil || err2 != nil || err3 != nil || m1 == m2 || len(m1) > 64 || len(m2) > 64 || m1Again != m1 {
				return fmt.Errorf("u1=%q u2=%q m1=%q m2=%q again=%q", u1, u2, m1, m2, m1Again)
			}
			return nil
		})
}

func TestProp_BUG33_IdleSkipAndEnvSecretMasking(t *testing.T) {
	testutil.Check(t, "BUG-33 reserved env & masking", 133, 150,
		func(rng *rand.Rand) [2]string {
			return [2]string{[]string{"AX_", "AI_", "AGENT_"}[rng.Intn(3)] + strings.ToUpper(testutil.RandString(rng, testutil.AlphaLower, 2, 10)), testutil.RandString(rng, testutil.AlphaNum, 8, 24)}
		}, nil,
		func(in [2]string) error {
			if !isReservedSystemEnvKey(in[0]) {
				return fmt.Errorf("reserved key %q missed", in[0])
			}
			taskObj := map[string]any{"spec": map[string]any{"env": []any{
				map[string]any{"name": "AX_BRIDGE_TOKEN", "value": in[1]}, map[string]any{"name": "AX_MCP_JSON", "value": `{"s":{"env":{"K":"` + in[1] + `"}}}`},
				map[string]any{"name": "AX_SECRET_ENV_KEYS", "value": "MY_SECRET"}, map[string]any{"name": "MY_SECRET", "value": in[1]},
			}}}
			maskTaskSecretEnv(taskObj)
			for _, raw := range taskObj["spec"].(map[string]any)["env"].([]any) {
				if em := raw.(map[string]any); em["name"] != "AX_SECRET_ENV_KEYS" && em["value"] != "••••••••" {
					return fmt.Errorf("secret %q leaked", em["name"])
				}
			}
			return nil
		})
}

func TestProp_BUG34_IntersectAllowlistsLattice(t *testing.T) {
	universe := []string{"read", "write", "exec", "search", "delete", "deploy"}
	allowedBy := func(list []string, x string) bool {
		if len(list) == 0 {
			return true
		}
		for _, v := range list {
			if v == x {
				return true
			}
		}
		return false
	}
	testutil.Check(t, "BUG-34 intersectAllowlists lattice", 134, 250,
		func(rng *rand.Rand) [2][]string {
			return [2][]string{testutil.RandSubset(rng, universe), testutil.RandSubset(rng, universe)}
		}, nil,
		func(in [2][]string) error {
			got := intersectAllowlists(in[0], in[1])
			for _, x := range universe {
				if allowedBy(got, x) != (allowedBy(in[0], x) && allowedBy(in[1], x)) {
					return fmt.Errorf("a=%v b=%v got=%v tool=%q", in[0], in[1], got, x)
				}
			}
			return nil
		})
}
