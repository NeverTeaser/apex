package service

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type fakeAXClient struct {
	AXClient
	lastWorkspace, lastGateway, lastTask, existingWS map[string]any
	extraWorkspaces, deletedWorkspaces, deletedTasks []string
	deletedWorkspace                                 string
	createWSErr, deleteWSErr, lastDeleteWSCtxErr     error
}

func (f *fakeAXClient) ListTasks(context.Context, string) (map[string]any, error) {
	return map[string]any{"tasks": []any{}}, nil
}
func (f *fakeAXClient) GetTask(_ context.Context, ns, n string) (map[string]any, error) {
	for _, d := range f.deletedTasks {
		if d == n {
			return nil, errors.New("rpc error: code = NotFound desc = task " + ns + "/" + n + " not found")
		}
	}
	return map[string]any{"metadata": map[string]any{"name": n, "atespace": ns}}, nil
}
func (f *fakeAXClient) DeleteTask(_ context.Context, _, n string) error {
	f.deletedTasks = append(f.deletedTasks, n)
	return nil
}
func (f *fakeAXClient) CreateTask(_ context.Context, t map[string]any) (map[string]any, error) {
	f.lastTask = t
	return t, nil
}
func (f *fakeAXClient) ResumeTask(context.Context, string, string) (map[string]any, error) {
	return f.lastTask, nil
}
func (f *fakeAXClient) CreateWorkspace(_ context.Context, ws map[string]any) (map[string]any, error) {
	if f.createWSErr != nil {
		return nil, f.createWSErr
	}
	f.lastWorkspace = ws
	return ws, nil
}
func (f *fakeAXClient) CreateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	f.lastGateway = gw
	return gw, nil
}
func (f *fakeAXClient) UpdateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	f.lastGateway = gw
	return gw, nil
}
func (f *fakeAXClient) DeleteWorkspace(ctx context.Context, _, n string) error {
	f.lastDeleteWSCtxErr = ctx.Err()
	if f.deleteWSErr != nil {
		return f.deleteWSErr
	}
	f.deletedWorkspace, f.existingWS, f.deletedWorkspaces = n, nil, append(f.deletedWorkspaces, n)
	return nil
}
func (f *fakeAXClient) GetWorkspace(context.Context, string, string) (map[string]any, error) {
	return f.existingWS, pick(f.existingWS != nil, error(nil), errors.New("not found"))
}
func (f *fakeAXClient) ListGateways(context.Context, string) (map[string]any, error) {
	return map[string]any{"gateways": pick(f.lastGateway != nil, []any{f.lastGateway}, []any{})}, nil
}
func (f *fakeAXClient) ListWorkspaces(context.Context, string) (map[string]any, error) {
	items := []any{}
	for _, n := range append([]string{"platform-go-ws", "platform-omp-ws", "platform-pi-ws", "platform-ai-client", "ws-user-repo"}, f.extraWorkspaces...) {
		items = append(items, map[string]any{"metadata": map[string]any{"name": n}})
	}
	return map[string]any{"workspaces": items}, nil
}

type fakeSecretStore struct{ saved map[string]string }

func (f *fakeSecretStore) UpsertCredentialSecret(_ context.Context, ns, name, key, value string) error {
	if f.saved == nil {
		f.saved = map[string]string{}
	}
	f.saved[ns+"/"+name+"/"+key] = value
	return nil
}
func (f *fakeSecretStore) GetCredentialSecret(_ context.Context, ns, name, key string) (string, error) {
	v, ok := f.saved[ns+"/"+name+"/"+key]
	return v, pick(ok, error(nil), errors.New("not found"))
}

func testHubCfg() config.Config {
	return config.Config{DefaultAtespace: "default", DefaultSecret: "platform-ai-creds", PlatformHost: "ax-platform.ax-system.svc.cluster.local", PlatformPort: 8080, BridgeToken: "test-token", DefaultImage: "img-base@sha256:111", OMPImage: "img-omp@sha256:222", PiImage: "img-pi@sha256:333", DefaultTaskCPU: "2", DefaultTaskMemory: "2Gi"}
}

func TestSessionHubLifecycleAndRouting(t *testing.T) {
	hub, waitDone := NewSessionHub(), make(chan error, 1)
	if online, _, _ := hub.IsOnline("default", "agent-1"); online {
		t.Fatal("expected offline initially")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		waitDone <- hub.WaitForBridge(ctx, "default", "agent-1")
	}()
	time.Sleep(10 * time.Millisecond)
	sess, cleanup := hub.RegisterBridge("default", "agent-1", "omp")
	defer cleanup()
	if err := <-waitDone; err != nil {
		t.Fatal(err)
	}
	if online, runner, _ := hub.IsOnline("default", "agent-1"); !online || runner != "omp" {
		t.Fatalf("online=%v runner=%q", online, runner)
	}
	evCh, reqCleanup, err := hub.OpenRequest("default", "agent-1", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-123", Content: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	defer reqCleanup()
	if msg := <-sess.Downlink; msg.ReqID != "req-123" || msg.Content != "hello" {
		t.Fatalf("downlink=%+v", msg)
	}
	hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "agent-1", ReqID: "req-123", Type: protocol.EventDelta, Content: "world"})
	if ev := <-evCh; ev.Content != "world" {
		t.Fatalf("ev=%+v", ev)
	}
}

func TestRegisterTemplateValidation(t *testing.T) {
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "")
	for _, tc := range []domain.AgentTemplate{{ID: "omp", Command: "echo hi"}, {ID: "my-agent", Command: "echo hi", Image: "localhost:5000/my-agent:latest"}, {ID: "pi", BaseRunner: "pi"}, {ID: "omp-custom", BaseRunner: "omp", MCPJSON: "{not-valid-json"}} {
		if _, err := svc.RegisterTemplate(context.Background(), tc); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("want ErrInvalidArgument for %+v, got %v", tc, err)
		}
	}
	hasPi := false
	for _, tpl := range svc.builtinTemplates() {
		hasPi = hasPi || (tpl.ID == "pi" && tpl.DefaultWorkspace == "platform-pi-ws")
	}
	if !hasPi {
		t.Fatal("missing builtin pi template")
	}
}

func TestCreateWorkspaceSetupFields(t *testing.T) {
	fakeAX := &fakeAXClient{}
	svc := NewHubService(testHubCfg(), fakeAX, nil, nil, NewSessionHub(), nil, "")
	if _, err := svc.CreateWorkspace(context.Background(), domain.CreateWorkspaceRequest{
		Name: "ws-demo", GatewayName: "platform-ai-gw", BaseRunner: "omp", CPULimit: "4", MemoryLimit: "4Gi",
		GitRepos:      []domain.WorkspaceGitRepo{{Repo: "https://github.com/example/demo.git", Dir: "src", Ref: "main"}},
		SetupCommands: []string{"pip install -q pytest", "echo ready > /workspace/.ready"}, Files: []domain.TemplateFile{{Path: "init.sh", Content: "#!/bin/sh\necho hi\n"}},
	}); err != nil {
		t.Fatal(err)
	}
	spec := mapObj(fakeAX.lastWorkspace, "spec")
	setup := mapObj(spec, "setup")
	if gitList, cmds := setup["git"].([]any), setup["commands"].([]string); mapStr(spec, "profile", "image") != "img-omp@sha256:222" || len(gitList) != 1 || gitList[0].(map[string]any)["name"] != "demo" || len(cmds) != 3 || cmds[1] != "pip install -q pytest" || len(setup["files"].([]any)) != 2 {
		t.Fatalf("unexpected workspace spec: %+v", spec)
	}
}

func TestCollabGuardrailsAndDiscovery(t *testing.T) {
	svc := NewHubService(testHubCfg(), nil, nil, nil, NewSessionHub(), nil, "")
	if cards := svc.ListCollabAgents(context.Background(), "default", "", "leader-1", ""); len(cards) < 3 {
		t.Fatalf("cards=%+v", cards)
	}
	for _, req := range []domain.CollabCallRequest{{CallerTask: "sub-demo-pi", TargetTemplate: "omp", Prompt: "recurse"}, {CallerTask: "agent-a", TaskName: "agent-a", Prompt: "self"}} {
		if _, err := svc.CallSubAgent(context.Background(), req); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("req=%+v got %v", req, err)
		}
	}
}

func TestUpsertGatewayWithGitCredentials(t *testing.T) {
	fakeAX, fakeSec := &fakeAXClient{}, &fakeSecretStore{}
	svc := NewHubService(testHubCfg(), fakeAX, fakeSec, nil, NewSessionHub(), nil, "")
	if _, err := svc.UpsertGateway(context.Background(), domain.CreateGatewayRequest{Name: "gw-git-test", AIHostname: "api.openai.com", GitHostname: "https://github.com/org/repo", GitUsername: "x-access-token", GitToken: "ghp_secret123"}); err != nil {
		t.Fatal(err)
	}
	if got, want := fakeSec.saved["default/gw-git-test-git-creds/git-auth"], base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_secret123")); got != want {
		t.Fatalf("git secret=%q want %q", got, want)
	}
	foundGit := false
	for _, item := range mapObj(fakeAX.lastGateway, "spec")["egress"].([]any) {
		m := item.(map[string]any)
		if h, ok := m["https"].(map[string]any); ok {
			for _, host := range h["hostnames"].([]string) {
				if host == "github.com" {
					if _, hasEffects := h["effects"]; !hasEffects {
						t.Fatal("github.com not deduplicated from extraHTTPS")
					}
					foundGit = true
				}
			}
		}
		if h, ok := m["http"].(map[string]any); ok && h["effects"] != nil {
			t.Fatal("http rule must never include replaceHeaders")
		}
	}
	if !foundGit {
		t.Fatal("missing credential-injected github.com rule")
	}
}

func TestCreateWorkspacePlainHTTPGitUsesSignedProxy(t *testing.T) {
	fakeAX, fakeSec := &fakeAXClient{}, &fakeSecretStore{}
	svc := NewHubService(testHubCfg(), fakeAX, fakeSec, nil, NewSessionHub(), nil, "")
	if _, err := svc.CreateWorkspace(context.Background(), domain.CreateWorkspaceRequest{Name: "demo-repo", GatewayName: "platform-ai-gw", BaseRunner: "omp", GitRepos: []domain.WorkspaceGitRepo{{Repo: "http://git.example.com/ai/demo-repo.git", Ref: "main", Username: "oauth2", Token: "glpat-secret"}}}); err != nil {
		t.Fatal(err)
	}
	setup := mapObj(fakeAX.lastWorkspace, "spec", "setup")
	repoURL := setup["git"].([]any)[0].(map[string]any)["repo"].(string)
	if !strings.Contains(repoURL, "/internal/git-proxy/") || !strings.Contains(repoURL, "/git.example.com/ai/demo-repo.git") || strings.Contains(repoURL, "glpat-secret") || !strings.Contains(strings.Join(setup["commands"].([]string), "\n"), "remote set-url origin 'http://git.example.com/ai/demo-repo.git'") {
		t.Fatalf("repoURL=%q cmds=%v", repoURL, setup["commands"])
	}
}

func TestWorkspaceBundleUploadAndFailedCleanup(t *testing.T) {
	fakeAX := &fakeAXClient{existingWS: map[string]any{"metadata": map[string]any{"name": "ws-uploaded"}, "status": map[string]any{"phase": "Failed", "lastSetupError": "git fetch: exit status 128"}}}
	svc := NewHubService(testHubCfg(), fakeAX, nil, testutil.NewMemObj(), NewSessionHub(), nil, "")
	if _, err := svc.CreateWorkspaceBundle(context.Background(), []BundleInputFile{{RelPath: "../../etc/passwd", Content: []byte("bad")}}, false); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
	bundle, err := svc.CreateWorkspaceBundle(context.Background(), []BundleInputFile{{RelPath: "myproj/README.md", Content: []byte("# hello")}, {RelPath: "myproj/src/main.py", Content: []byte("print('ok')")}}, false)
	if err != nil || bundle.FileCount != 2 || !strings.HasPrefix(bundle.BundleID, "wsb-") {
		t.Fatalf("bundle=%+v err=%v", bundle, err)
	}
	if _, err := svc.CreateWorkspace(context.Background(), domain.CreateWorkspaceRequest{Name: "ws-uploaded", GatewayName: "platform-ai-gw", BaseRunner: "omp", UploadBundles: []domain.WorkspaceUploadBundle{{BundleID: bundle.BundleID, TargetDir: "app", FileCount: bundle.FileCount}}, SetupCommands: []string{"ls -la /workspace/app"}}); err != nil {
		t.Fatal(err)
	}
	if cmds := mapObj(fakeAX.lastWorkspace, "spec", "setup")["commands"].([]string); fakeAX.deletedWorkspace != "ws-uploaded" || len(cmds) < 3 || !strings.Contains(cmds[1], "/internal/ws-bundles/") || !strings.Contains(cmds[1], "/workspace/app") {
		t.Fatalf("deleted=%q cmds=%+v", fakeAX.deletedWorkspace, cmds)
	}
}

func TestListWorkspacesHidesSystemBuiltins(t *testing.T) {
	resp, err := NewHubService(config.Config{DefaultAtespace: "default"}, &fakeAXClient{}, nil, nil, NewSessionHub(), nil, "").ListWorkspaces(context.Background(), "default")
	if err != nil {
		t.Fatal(err)
	}
	if items := resp["workspaces"].([]any); len(items) != 1 || mapStr(items[0].(map[string]any), "metadata", "name") != "ws-user-repo" {
		t.Fatalf("workspaces=%+v", items)
	}
}

func TestSessionHubSupersedesOldBridgeStream(t *testing.T) {
	hub := NewSessionHub()
	sess1, cleanup1 := hub.RegisterBridge("default", "leader-1", "omp")
	sess2, cleanup2 := hub.RegisterBridge("default", "leader-1", "omp")
	defer cleanup2()
	select {
	case <-sess1.Done:
	default:
		t.Fatal("old session Done not closed")
	}
	cleanup1()
	if online, runner, _ := hub.IsOnline("default", "leader-1"); !online || runner != "omp" {
		t.Fatal("expected sess2 online")
	}
	select {
	case <-sess2.Done:
		t.Fatal("sess2 Done closed")
	default:
	}
}

func TestSessionHubDispatchAsync(t *testing.T) {
	hub := NewSessionHub()
	sess, cleanup := hub.RegisterBridge("default", "sub-1", "pi")
	defer cleanup()
	if err := hub.DispatchAsync("default", "sub-1", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-async-99", Content: "work in background"}); err != nil {
		t.Fatal(err)
	}
	if msg := <-sess.Downlink; msg.ReqID != "req-async-99" || msg.Content != "work in background" {
		t.Fatalf("downlink=%+v", msg)
	}
	hub.mu.RLock()
	subs := len(hub.requests)
	hub.mu.RUnlock()
	if subs != 0 {
		t.Fatalf("orphan requests=%d", subs)
	}
}

func TestInvokeTaskIdleTimeoutResetsOnEvents(t *testing.T) {
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, &fakeAXClient{}, nil, nil, hub, nil, "")
	svc.idleTimeoutUnit = 15 * time.Millisecond
	sess, cleanup := hub.RegisterBridge("default", "worker-idle", "pi")
	defer cleanup()
	go func() {
		msg := <-sess.Downlink
		for range 4 {
			time.Sleep(5 * time.Millisecond)
			hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "worker-idle", ReqID: msg.ReqID, Type: protocol.EventDelta, Content: "step "})
		}
		hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "worker-idle", ReqID: msg.ReqID, Type: protocol.EventDone})
	}()
	autoResume := false
	if res, err := svc.invokeTaskWithTeam(context.Background(), "default", "worker-idle", "", domain.InvokeRequest{Message: "work", AutoResume: &autoResume, TimeoutSeconds: 1}); err != nil || !strings.Contains(res.Content, "step") {
		t.Fatalf("active run: err=%v content=%q", err, res.Content)
	}
	go func() { <-sess.Downlink }()
	if _, err := svc.invokeTaskWithTeam(context.Background(), "default", "worker-idle", "", domain.InvokeRequest{Message: "hang", AutoResume: &autoResume, TimeoutSeconds: 1}); !errors.Is(err, domain.ErrTimeout) || !strings.Contains(err.Error(), "no activity") {
		t.Fatalf("want idle timeout, got %v", err)
	}
}

func TestCreateTaskCustomResourceLimits(t *testing.T) {
	fakeAX, autoResume := &fakeAXClient{}, false
	svc := NewHubService(testHubCfg(), fakeAX, nil, nil, NewSessionHub(), nil, "")
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{Name: "pi-lite-1", Runner: "pi", GatewayName: "platform-ai-gw", CPULimit: "500m", MemoryLimit: "512Mi", AutoResume: &autoResume}); err != nil {
		t.Fatal(err)
	}
	if wsName, wsLim := mapStr(fakeAX.lastWorkspace, "metadata", "name"), mapObj(fakeAX.lastWorkspace, "spec", "profile", "resources", "limits"); wsName != "platform-pi-ws-500m-512mi" || !isSystemWorkspaceName(wsName) || wsLim["cpu"] != "500m" || wsLim["memory"] != "512Mi" || mapObj(fakeAX.lastTask, "spec")["profile"] != nil {
		t.Fatalf("lite task mismatch: ws=%q lim=%+v", wsName, wsLim)
	}
	fakeAX.lastWorkspace = nil
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{Name: "pi-default-1", Runner: "pi", GatewayName: "platform-ai-gw", AutoResume: &autoResume}); err != nil || mapStr(fakeAX.lastWorkspace, "metadata", "name") != "platform-pi-ws" {
		t.Fatalf("default tier mismatch: err=%v ws=%+v", err, fakeAX.lastWorkspace)
	}
	fakeAX.existingWS = map[string]any{"metadata": map[string]any{"name": "ws-custom"}, "spec": map[string]any{"profile": axProfile("img-custom@sha256:999", "2", "2Gi")}}
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{Name: "pi-custom-override", Runner: "pi", WorkspaceName: "ws-custom", GatewayName: "platform-ai-gw", CPULimit: "1", MemoryLimit: "1Gi", AutoResume: &autoResume}); err != nil {
		t.Fatal(err)
	}
	if prof := mapObj(fakeAX.lastTask, "spec", "profile"); prof["image"] != "img-custom@sha256:999" || mapStr(prof, "resources", "limits", "cpu") != "1" || mapStr(prof, "resources", "limits", "memory") != "1Gi" {
		t.Fatalf("override prof=%+v", prof)
	}
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{Name: "pi-bad-mem", Runner: "pi", GatewayName: "platform-ai-gw", MemoryLimit: "not-a-size", AutoResume: &autoResume}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
}

func TestIsWorkspaceForTemplateAndInvalidation(t *testing.T) {
	for _, tc := range []struct {
		ws, tpl string
		want    bool
	}{
		{"ws-tpl-my-agent", "my-agent", true}, {"ws-tpl-my-agent-500m-1gi", "my-agent", true}, {"ws-tpl-my-agent-0p5-512mi", "my-agent", true},
		{"ws-tpl-my-agent-4-8gi", "my-agent", true}, {"ws-tpl-my-agent-ra1b2c3", "my-agent", true}, {"ws-tpl-my-agent-ra1b2c3-500m-1gi", "my-agent", true},
		{"ws-tpl-my-agent-v2", "my-agent", false}, {"ws-tpl-my-agent-v2-500m-1gi", "my-agent", false}, {"ws-tpl-other-500m-1gi", "my-agent", false},
	} {
		if got := isWorkspaceForTemplate(tc.ws, tc.tpl); got != tc.want {
			t.Errorf("isWorkspaceForTemplate(%q,%q)=%v want %v", tc.ws, tc.tpl, got, tc.want)
		}
	}
	v1 := templateDefaultWorkspace(domain.AgentTemplate{ID: "foo", BaseRunner: "cli-json", DefaultImage: "img@sha256:111", Files: []domain.TemplateFile{{Path: "agent.py", Content: "print('v1')"}}})
	v2 := templateDefaultWorkspace(domain.AgentTemplate{ID: "foo", BaseRunner: "cli-json", DefaultImage: "img@sha256:111", Files: []domain.TemplateFile{{Path: "agent.py", Content: "print('v2')"}}})
	v3 := templateDefaultWorkspace(domain.AgentTemplate{ID: "foo", BaseRunner: "cli-json", DefaultImage: "img@sha256:222", Files: []domain.TemplateFile{{Path: "agent.py", Content: "print('v2')"}}})
	if v1 == v2 || v2 == v3 {
		t.Fatalf("expected distinct revisions: %s %s %s", v1, v2, v3)
	}
	fakeAX, got := &fakeAXClient{extraWorkspaces: []string{"ws-tpl-foo", "ws-tpl-foo-500m-1gi", v1 + "-500m-1gi", v2 + "-500m-1gi", "ws-tpl-foo-bar-500m-1gi"}}, map[string]bool{}
	NewHubService(config.Config{DefaultAtespace: "default", DefaultTaskCPU: "500m", DefaultTaskMemory: "1Gi"}, fakeAX, nil, nil, NewSessionHub(), nil, "").deleteTemplateWorkspaces(context.Background(), "default", "foo", v2)
	for _, n := range fakeAX.deletedWorkspaces {
		got[n] = true
	}
	if !got["ws-tpl-foo"] || !got["ws-tpl-foo-500m-1gi"] || !got[v1+"-500m-1gi"] || got[v2+"-500m-1gi"] || got["ws-tpl-foo-bar-500m-1gi"] {
		t.Fatalf("unexpected deletedWorkspaces: %v", fakeAX.deletedWorkspaces)
	}
}

func TestEnsureWorkspaceForRunnerRecreatesFailedSnapshot(t *testing.T) {
	fakeAX := &fakeAXClient{existingWS: map[string]any{"metadata": map[string]any{"name": "ws-tpl-broken-500m-1gi"}, "status": map[string]any{"phase": "Failed"}}}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultImage: "localhost:5000/base@sha256:aaa", PlatformHost: "hub.local", PlatformPort: 8080}, fakeAX, nil, nil, NewSessionHub(), nil, "")
	if err := svc.ensureWorkspaceForRunner(context.Background(), "default", "ws-tpl-broken-500m-1gi", "gw", "localhost:5000/custom@sha256:bbb", "cli-json", "500m", "1Gi", nil); err != nil {
		t.Fatal(err)
	}
	if cmds := mapObj(fakeAX.lastWorkspace, "spec", "setup")["commands"].([]string); fakeAX.deletedWorkspace != "ws-tpl-broken-500m-1gi" || len(cmds) == 0 || !strings.Contains(cmds[0], "command -v curl") || !strings.Contains(cmds[0], "command -v python3") {
		t.Fatalf("recreate failed: del=%q cmds=%v", fakeAX.deletedWorkspace, cmds)
	}
}

func TestIdleBridgesSkipsActiveRequests(t *testing.T) {
	hub := NewSessionHub()
	sess, cleanupBridge := hub.RegisterBridge("default", "agent-busy", "pi")
	defer cleanupBridge()
	_, cleanupReq, err := hub.OpenRequest("default", "agent-busy", protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-active", Content: "work"})
	if err != nil {
		t.Fatal(err)
	}
	setOld := func() { hub.mu.Lock(); sess.LastActive = time.Now().Add(-10 * time.Minute); hub.mu.Unlock() }
	setOld()
	if idle := hub.IdleBridges(time.Minute); len(idle) != 0 {
		t.Fatalf("busy bridge idle: %v", idle)
	}
	cleanupReq()
	setOld()
	if idle := hub.IdleBridges(time.Minute); len(idle) != 1 || idle[0][1] != "agent-busy" {
		t.Fatalf("expected idle: %v", idle)
	}
}

func TestWorkspaceDeletePreservesMetaOnAXErrorAndCreateCleansOrphan(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	fakeAX := &fakeAXClient{
		existingWS:  map[string]any{"metadata": map[string]any{"name": "demo-repo"}, "status": map[string]any{"phase": "Ready"}},
		deleteWSErr: errors.New("rpc error: code = FailedPrecondition desc = workspace default/demo-repo is referenced by task agent-1"),
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultImage: "localhost:5000/base@sha256:aaa", PlatformHost: "hub.local", PlatformPort: 8080}, fakeAX, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	if err := meta.UpsertUserWorkspace(ctx, domain.UserWorkspaceRecord{Atespace: "default", Name: "demo-repo", GatewayName: "gw"}); err != nil {
		t.Fatal(err)
	}
	// 1. Delete fails in AX -> must return ErrConflict AND keep metadata record intact.
	if err := svc.DeleteWorkspace(ctx, "default", "demo-repo"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict on referenced workspace delete, got: %v", err)
	}
	recs, err := meta.ListUserWorkspaces(ctx, "default")
	if err != nil || len(recs) != 1 || recs[0].Name != "demo-repo" {
		t.Fatalf("expected metadata record preserved when AX delete fails, got recs=%v err=%v", recs, err)
	}
	// 2. Simulate historical orphan (metadata gone, AX still Ready): CreateWorkspace cleans orphan and succeeds.
	if err := meta.DeleteUserWorkspace(ctx, "default", "demo-repo"); err != nil {
		t.Fatal(err)
	}
	fakeAX.deleteWSErr = nil
	if _, err := svc.CreateWorkspace(ctx, domain.CreateWorkspaceRequest{Name: "demo-repo", GatewayName: "gw", BaseRunner: "omp"}); err != nil {
		t.Fatalf("expected CreateWorkspace to clean orphaned AX workspace, got: %v", err)
	}
	if fakeAX.deletedWorkspace != "demo-repo" || fakeAX.lastWorkspace == nil {
		t.Fatalf("expected orphan delete + recreate, deleted=%q last=%v", fakeAX.deletedWorkspace, fakeAX.lastWorkspace)
	}
}

func TestCreateWorkspaceRollbackUsesUncanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fakeAX := &fakeAXClient{createWSErr: context.Canceled}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultImage: "localhost:5000/base@sha256:aaa", PlatformHost: "hub.local", PlatformPort: 8080}, fakeAX, nil, nil, NewSessionHub(), nil, "")
	if _, err := svc.CreateWorkspace(ctx, domain.CreateWorkspaceRequest{Name: "ws-aborted", GatewayName: "gw", BaseRunner: "builtin-react"}); err == nil {
		t.Fatal("expected CreateWorkspace error on canceled request")
	}
	if fakeAX.deletedWorkspace != "ws-aborted" {
		t.Fatalf("expected rollback DeleteWorkspace for ws-aborted, got %q", fakeAX.deletedWorkspace)
	}
	if fakeAX.lastDeleteWSCtxErr != nil {
		t.Fatalf("expected rollback DeleteWorkspace to use uncanceled context, got ctx.Err()=%v", fakeAX.lastDeleteWSCtxErr)
	}
}

func TestDeleteTaskDisconnectsBridgeAndRejectsInvoke(t *testing.T) {
	ctx := context.Background()
	hub, fakeAX := NewSessionHub(), &fakeAXClient{}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, fakeAX, nil, nil, hub, nil, "")
	sess, unreg := hub.RegisterBridge("default", "agent-gone", "pi")
	defer unreg()

	if err := svc.DeleteTask(ctx, "default", "agent-gone"); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	select {
	case <-sess.Done:
	default:
		t.Fatal("expected DeleteTask to close active bridge session immediately")
	}
	if online, _, _ := hub.IsOnline("default", "agent-gone"); online {
		t.Fatal("expected deleted task bridge to be offline")
	}
	if _, err := svc.InvokeTask(ctx, "default", "agent-gone", domain.InvokeRequest{Message: "hello"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound invoking deleted task, got: %v", err)
	}
	// Even if a stale bridge lingers in hub, EnsureBridgeOnline still rejects deleted task immediately.
	_, unreg2 := hub.RegisterBridge("default", "agent-gone", "pi")
	defer unreg2()
	if err := svc.EnsureBridgeOnline(ctx, "default", "agent-gone", "s1", true, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound even with lingering bridge, got: %v", err)
	}
	if online, _, _ := hub.IsOnline("default", "agent-gone"); online {
		t.Fatal("expected EnsureTaskExists to evict stale lingering bridge")
	}
}

func TestNormalizeGitRepoURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://git.corp.example.com/ai/demo-app", "https://git.corp.example.com/ai/demo-app.git"},
		{"https://git.corp.example.com/ai/demo-app/", "https://git.corp.example.com/ai/demo-app.git"},
		{"https://git.corp.example.com/ai/demo-app.git", "https://git.corp.example.com/ai/demo-app.git"},
		{"http://git.example.com/org/repo", "http://git.example.com/org/repo.git"},
		{"ssh://git@git.corp.example.com:2222/ai/apex.git", "ssh://git@git.corp.example.com:2222/ai/apex.git"},
		{"https://git.example.com/", "https://git.example.com/"},
		{"https://git.example.com/org/repo?ref=main", "https://git.example.com/org/repo?ref=main"},
	} {
		if got := normalizeGitRepoURL(tc.in); got != tc.want {
			t.Errorf("normalizeGitRepoURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCreateTaskCustomWorkspaceOverridesImageWhenRunnerDiffers(t *testing.T) {
	ctx, bFalse := context.Background(), false
	const ompImg = "reg.local/ax-omp-runner@sha256:111"
	const piImg = "reg.local/ax-pi-runner@sha256:222"
	const goImg = "reg.local/ax-runner@sha256:333"
	fakeAX := &fakeAXClient{
		existingWS: map[string]any{
			"metadata": map[string]any{"name": "demo-repo"},
			"spec":     map[string]any{"profile": map[string]any{"image": ompImg, "resources": map[string]any{"limits": map[string]any{"cpu": "2", "memory": "2Gi"}}}},
		},
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultImage: goImg, OMPImage: ompImg, PiImage: piImg, DefaultTaskCPU: "500m", DefaultTaskMemory: "1Gi"}, fakeAX, nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(testutil.NewMemMeta()).
		WithHarnessEngine(harness.NewEngine(16, nil))

	// 1. pi runner on omp workspace (same CPU/mem) -> MUST override profile image to PiImage.
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{Name: "agent-pi", Runner: "pi", GatewayName: "gw", WorkspaceName: "demo-repo", CPULimit: "2", MemoryLimit: "2Gi", AutoResume: &bFalse}); err != nil {
		t.Fatal(err)
	}
	if gotImg := mapStr(fakeAX.lastTask, "spec", "profile", "image"); gotImg != piImg {
		t.Fatalf("expected pi runner to override omp workspace image to %q, got %q (task=%+v)", piImg, gotImg, fakeAX.lastTask)
	}

	// 2. omp runner on omp workspace (same CPU/mem) -> MUST NOT set spec.profile override so snapshot is reused.
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{Name: "agent-omp", Runner: "omp", GatewayName: "gw", WorkspaceName: "demo-repo", CPULimit: "2", MemoryLimit: "2Gi", AutoResume: &bFalse}); err != nil {
		t.Fatal(err)
	}
	if _, hasProfile := mapObj(fakeAX.lastTask, "spec")["profile"]; hasProfile {
		t.Fatalf("expected omp runner matching omp workspace to omit spec.profile, got %+v", mapObj(fakeAX.lastTask, "spec")["profile"])
	}

	// 3. cli-json runner on omp workspace (same CPU/mem) -> compatible with workspace image, omits spec.profile.
	if _, err := svc.CreateTask(ctx, domain.CreateTaskRequest{Name: "agent-cli", Runner: "cli-json", CLICommand: "echo ok", GatewayName: "gw", WorkspaceName: "demo-repo", CPULimit: "2", MemoryLimit: "2Gi", AutoResume: &bFalse}); err != nil {
		t.Fatal(err)
	}
	if _, hasProfile := mapObj(fakeAX.lastTask, "spec")["profile"]; hasProfile {
		t.Fatalf("expected cli-json runner to reuse omp workspace snapshot without override, got %+v", mapObj(fakeAX.lastTask, "spec")["profile"])
	}

	// 4. builtin-react runner always creates a stateless HarnessAgent bound to demo-repo with zero AX pod.
	fakeAX.lastTask = nil
	fakeAX.deletedTasks = append(fakeAX.deletedTasks, "agent-go")
	hTask, err := svc.CreateTask(ctx, domain.CreateTaskRequest{Name: "agent-go", Runner: "builtin-react", GatewayName: "gw", WorkspaceName: "demo-repo", CPULimit: "2", MemoryLimit: "2Gi", AutoResume: &bFalse})
	if err != nil {
		t.Fatal(err)
	}
	if hTask["execution_mode"] != "harness" || mapStr(hTask, "spec", "workspace", "name") != "demo-repo" || fakeAX.lastTask != nil {
		t.Fatalf("expected builtin-react to create harness agent without immediate AX task, got task=%+v ax=%+v", hTask, fakeAX.lastTask)
	}
}
