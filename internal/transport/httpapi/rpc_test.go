package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestActionJSONRPCv1CatalogOpenAPIAndSecurity(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), service.NewSessionHub()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := t.Context()

	_ = meta.CreateUser(ctx, domain.User{ID: "u-dev", Username: "alice", Role: "member"})
	_ = meta.CreateUser(ctx, domain.User{ID: "u-call", Username: "bob", Role: "member"})
	_ = meta.UpsertTenantMember(ctx, "default", "u-dev", "developer")
	_ = meta.UpsertTenantMember(ctx, "default", "u-call", "caller")
	meta.Tenants["other"] = domain.Tenant{ID: "other", Slug: "other", Name: "Other"}

	const manageKey = "kak_rpc_manage_key_01234567890"
	const invokeKey = "kak_rpc_invoke_key_01234567890"
	meta.AddKey(manageKey, domain.APIKey{ID: "k-mg", UserID: "u-dev", TenantID: "default", Scopes: []string{"manage"}, AllowedAgents: []string{"*"}})
	meta.AddKey(invokeKey, domain.APIKey{ID: "k-inv", UserID: "u-call", TenantID: "default", Scopes: []string{"invoke"}, AllowedAgents: []string{"*"}})
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "coder", "atespace": "default"}})

	sess, unreg := hub.RegisterBridge("default", "coder", "builtin-react")
	defer unreg()
	go func() {
		for dm := range sess.Downlink {
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "coder", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDelta, Content: "RPC reply OK"})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "coder", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDone, Timestamp: time.Now().UTC()})
		}
	}()

	h := NewServer(svc, nil, nil).Handler()

	// 1. Public catalog, OpenAPI JSON, and Scalar docs require no auth.
	for _, tc := range []struct {
		path, want string
	}{
		{"/rpc/v1/catalog", `"action-json-rpc"`},
		{"/rpc/v1/openapi.json?lang=zh", `"/rpc/v1/agent.invoke"`},
		{"/rpc/v1/openapi.json?lang=en", `Action-oriented JSON-RPC`},
		{"/rpc/v1/docs", `Scalar.createApiReference`},
	} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), tc.want) {
			t.Fatalf("GET %s failed: %d %s", tc.path, rr.Code, rr.Body.String())
		}
	}

	callRPC := func(key, method string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			body, _ = json.Marshal(payload)
		}
		req := httptest.NewRequest(http.MethodPost, "/rpc/v1/"+method, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 2. Unauthenticated call returns uniform RPC error envelope.
	if rr := callRPC("", "agent.list", nil); rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), `"code":"unauthorized"`) {
		t.Fatalf("expected 401 RPC error, got %d %s", rr.Code, rr.Body.String())
	}

	// 3. Unknown RPC method returns 404 RPC error envelope.
	if rr := callRPC(manageKey, "agent.doesNotExist", map[string]any{}); rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), `"code":"not_found"`) {
		t.Fatalf("expected 404 RPC error, got %d %s", rr.Code, rr.Body.String())
	}

	// 4. Invoke-scoped key can call agent.list (even with empty body) and agent.invoke,
	//    but is rejected from manage-scoped methods like memory.save and agent.delete.
	if rr := callRPC(invokeKey, "agent.list", nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"ok":true`) {
		t.Fatalf("agent.list failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := callRPC(invokeKey, "memory.save", map[string]any{"name": "x", "content": "y"}); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("invoke key should be blocked from memory.save: %d %s", rr.Code, rr.Body.String())
	}
	if rr := callRPC(invokeKey, "agent.delete", map[string]any{"task": "coder"}); rr.Code != http.StatusForbidden {
		t.Fatalf("invoke key should be blocked from agent.delete: %d %s", rr.Code, rr.Body.String())
	}

	// 5. Scoped API key cannot escape its tenant via body.tenant.
	if rr := callRPC(manageKey, "agent.list", map[string]any{"tenant": "other"}); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("cross-tenant body.tenant should be rejected: %d %s", rr.Code, rr.Body.String())
	}

	// 6. Sync agent.invoke + end_user_id in body works end-to-end.
	rrInv := callRPC(invokeKey, "agent.invoke", map[string]any{
		"task":        "coder",
		"session_id":  "s1",
		"end_user_id": "user-42",
		"message":     "hello",
	})
	if rrInv.Code != http.StatusOK || !strings.Contains(rrInv.Body.String(), `"RPC reply OK"`) {
		t.Fatalf("agent.invoke failed: %d %s", rrInv.Code, rrInv.Body.String())
	}
	if got := rrInv.Header().Get("X-End-User-Id"); got != "user-42" {
		t.Fatalf("expected X-End-User-Id=user-42, got %q", got)
	}

	// 7. Streaming agent.invokeStream returns text/event-stream with delta & done.
	rrStream := callRPC(invokeKey, "agent.invokeStream", map[string]any{
		"task":       "coder",
		"session_id": "s2",
		"message":    "stream please",
	})
	if rrStream.Code != http.StatusOK || !strings.Contains(rrStream.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(rrStream.Body.String(), "RPC reply OK") {
		t.Fatalf("agent.invokeStream failed: %d ct=%q body=%s", rrStream.Code, rrStream.Header().Get("Content-Type"), rrStream.Body.String())
	}

	// 8. Memory save -> list -> versions -> rollback round-trip via RPC.
	rrMem := callRPC(manageKey, "memory.save", map[string]any{
		"name":     "后端规范",
		"category": "project",
		"content":  "# v1\nrule A",
	})
	if rrMem.Code != http.StatusOK {
		t.Fatalf("memory.save failed: %d %s", rrMem.Code, rrMem.Body.String())
	}
	var savedEnv struct {
		OK   bool          `json:"ok"`
		Data domain.Memory `json:"data"`
	}
	if err := json.Unmarshal(rrMem.Body.Bytes(), &savedEnv); err != nil || !savedEnv.OK || savedEnv.Data.ID == "" {
		t.Fatalf("unexpected memory.save response: %s", rrMem.Body.String())
	}
	rrMemList := callRPC(invokeKey, "memory.list", map[string]any{})
	if rrMemList.Code != http.StatusOK || !strings.Contains(rrMemList.Body.String(), savedEnv.Data.ID) {
		t.Fatalf("memory.list failed: %d %s", rrMemList.Code, rrMemList.Body.String())
	}
	rrSess := callRPC(manageKey, "session.create", map[string]any{
		"task":       "coder",
		"title":      "RPC Session",
		"memory_ids": []string{savedEnv.Data.ID},
		"max_steps":  25,
	})
	if rrSess.Code != http.StatusOK || !strings.Contains(rrSess.Body.String(), `"RPC Session"`) {
		t.Fatalf("session.create failed: %d %s", rrSess.Code, rrSess.Body.String())
	}

	// 9. Subpath without trailing slash redirects cleanly preserving query string (prevents white screen on relative assets).
	rrRedir := httptest.NewRecorder()
	h.ServeHTTP(rrRedir, httptest.NewRequest(http.MethodGet, "/platform?view=sdk&standalone=1", nil))
	if rrRedir.Code != http.StatusFound || rrRedir.Header().Get("Location") != "/platform/?view=sdk&standalone=1" {
		t.Fatalf("expected 302 redirect to /platform/?view=sdk&standalone=1, got %d loc=%q", rrRedir.Code, rrRedir.Header().Get("Location"))
	}
}

func TestPublicDocsAndBrandNameSubstitution(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	cfg := config.Config{DefaultAtespace: "default", BrandName: "Acme Cloud"}
	svc := service.NewHubService(cfg, axFake, nil, nil, service.NewSessionHub(), nil, "# Apex 自定义 Agent 开发与接入规范（v1）\n注册到 **Apex** 后生效").WithMetadataStore(meta)
	h := NewServer(svc, nil, nil).Handler()

	// 1. Unauthenticated system.spec returns branded markdown.
	reqSpec := httptest.NewRequest(http.MethodPost, "/rpc/v1/system.spec", strings.NewReader(`{}`))
	reqSpec.Header.Set("Content-Type", "application/json")
	rrSpec := httptest.NewRecorder()
	h.ServeHTTP(rrSpec, reqSpec)
	if rrSpec.Code != http.StatusOK || !strings.Contains(rrSpec.Body.String(), "Acme Cloud 自定义 Agent 开发与接入规范") || strings.Contains(rrSpec.Body.String(), "Apex") {
		t.Fatalf("unexpected public system.spec response: code=%d body=%s", rrSpec.Code, rrSpec.Body.String())
	}

	// 2. Unauthenticated OpenAPI and Scalar docs reflect configured BrandName.
	rrOA := httptest.NewRecorder()
	h.ServeHTTP(rrOA, httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang=zh", nil))
	if rrOA.Code != http.StatusOK || !strings.Contains(rrOA.Body.String(), "Acme Cloud Action JSON-RPC v1") {
		t.Fatalf("unexpected OpenAPI title: code=%d", rrOA.Code)
	}
	rrDocs := httptest.NewRecorder()
	h.ServeHTTP(rrDocs, httptest.NewRequest(http.MethodGet, "/rpc/v1/docs", nil))
	if rrDocs.Code != http.StatusOK || !strings.Contains(rrDocs.Body.String(), "Acme Cloud JSON-RPC v1 Docs") {
		t.Fatalf("unexpected RPC docs HTML: code=%d", rrDocs.Code)
	}
}

func TestOpenAPIAllEndpointsHaveTypedSchemasAndBilingualFieldDocs(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, service.NewSessionHub(), nil, "# Spec").WithMetadataStore(meta)
	h := NewServer(svc, nil, nil).Handler()

	for _, lang := range []string{"zh", "en"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang="+lang, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("openapi lang=%s failed: %d", lang, rr.Code)
		}
		var oa map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &oa); err != nil {
			t.Fatalf("unmarshal openapi lang=%s: %v", lang, err)
		}
		paths, _ := oa["paths"].(map[string]any)
		if len(paths) < 90 {
			t.Fatalf("expected >=90 RPC paths, got %d", len(paths))
		}
		missing := map[string]bool{}
		cjkInEN := map[string]string{}
		var opaque []string

		var walk func(s map[string]any)
		walk = func(s map[string]any) {
			if s == nil {
				return
			}
			if props, ok := s["properties"].(map[string]any); ok {
				for name, raw := range props {
					child, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					desc, _ := child["description"].(string)
					if strings.TrimSpace(desc) == "" {
						missing[name] = true
					} else if lang == "en" && containsCJK(desc) {
						cjkInEN[name] = desc
					}
					walk(child)
					if items, ok := child["items"].(map[string]any); ok {
						walk(items)
					}
					if ap, ok := child["additionalProperties"].(map[string]any); ok {
						walk(ap)
					}
				}
			}
		}

		for pathKey, itemRaw := range paths {
			item, _ := itemRaw.(map[string]any)
			post, _ := item["post"].(map[string]any)
			rb, _ := post["requestBody"].(map[string]any)
			rbContent, _ := rb["content"].(map[string]any)
			rbJSON, _ := rbContent["application/json"].(map[string]any)
			reqSchema, _ := rbJSON["schema"].(map[string]any)
			walk(reqSchema)

			resps, _ := post["responses"].(map[string]any)
			r200, _ := resps["200"].(map[string]any)
			r200Content, _ := r200["content"].(map[string]any)
			if r200JSON, ok := r200Content["application/json"].(map[string]any); ok {
				respSchema, _ := r200JSON["schema"].(map[string]any)
				walk(respSchema)
				rProps, _ := respSchema["properties"].(map[string]any)
				dataSchema, _ := rProps["data"].(map[string]any)
				if dProps, _ := dataSchema["properties"].(map[string]any); len(dProps) == 0 {
					opaque = append(opaque, pathKey)
				}
			}
		}
		if len(opaque) > 0 {
			t.Errorf("lang=%s found %d opaque data={} responses: %v", lang, len(opaque), opaque)
		}
		if len(missing) > 0 {
			keys := make([]string, 0, len(missing))
			for k := range missing {
				keys = append(keys, k)
			}
			t.Errorf("lang=%s found %d undocumented fields: %v", lang, len(keys), keys)
		}
		if len(cjkInEN) > 0 {
			t.Errorf("lang=en contains Chinese descriptions in %d fields: %v", len(cjkInEN), cjkInEN)
		}
	}
}

func TestCustomBrandNameDocsAndSpec(t *testing.T) {
	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default", BrandName: "NovaHub"},
		testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil,
		"# Apex Spec\n\nWelcome to Apex.",
	)
	h := NewServer(svc, nil, nil).Handler()

	rrZh := httptest.NewRecorder()
	h.ServeHTTP(rrZh, httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang=zh", nil))
	if rrZh.Code != http.StatusOK || !strings.Contains(rrZh.Body.String(), "NovaHub Action JSON-RPC v1 接口文档") {
		t.Fatalf("zh openapi missing custom brand: %d %s", rrZh.Code, rrZh.Body.String()[:min(200, rrZh.Body.Len())])
	}

	rrEn := httptest.NewRecorder()
	h.ServeHTTP(rrEn, httptest.NewRequest(http.MethodGet, "/rpc/v1/openapi.json?lang=en", nil))
	if rrEn.Code != http.StatusOK || !strings.Contains(rrEn.Body.String(), `"title":"NovaHub Action JSON-RPC v1"`) {
		t.Fatalf("en openapi missing custom brand: %d", rrEn.Code)
	}

	rrDocs := httptest.NewRecorder()
	h.ServeHTTP(rrDocs, httptest.NewRequest(http.MethodGet, "/rpc/v1/docs", nil))
	if rrDocs.Code != http.StatusOK || !strings.Contains(rrDocs.Body.String(), "<title>NovaHub JSON-RPC v1 Docs</title>") || !strings.Contains(rrDocs.Body.String(), `var bn="NovaHub"`) {
		t.Fatalf("rpc docs HTML missing custom brand: %d", rrDocs.Code)
	}

	rrSpec := httptest.NewRecorder()
	reqSpec := httptest.NewRequest(http.MethodPost, "/rpc/v1/system.spec", bytes.NewReader([]byte(`{}`)))
	h.ServeHTTP(rrSpec, reqSpec)
	if rrSpec.Code != http.StatusOK || !strings.Contains(rrSpec.Body.String(), "# NovaHub Spec") || strings.Contains(rrSpec.Body.String(), "Apex") {
		t.Fatalf("system.spec did not render custom brand: %d %s", rrSpec.Code, rrSpec.Body.String())
	}
}

func TestRPCExamplesMatchSchemasAndNoObsoleteAPIs(t *testing.T) {
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, service.NewSessionHub(), nil, "# Spec").WithMetadataStore(testutil.NewMemMeta())
	srv := NewServer(svc, nil, nil)
	h := srv.Handler()

	// 1. Removed stub endpoint must return 404.
	rrDead := httptest.NewRecorder()
	h.ServeHTTP(rrDead, httptest.NewRequest(http.MethodPost, "/rpc/v1/system.newApiStatus", strings.NewReader(`{}`)))
	if rrDead.Code != http.StatusNotFound {
		t.Fatalf("system.newApiStatus should be removed, got %d", rrDead.Code)
	}

	// 2. Validate catalog localization and check every RPC method's Example against its InputSchema.
	usedFields := map[string]bool{}
	var collectFields func(s map[string]any)
	collectFields = func(s map[string]any) {
		if s == nil {
			return
		}
		if props, ok := s["properties"].(map[string]any); ok {
			for k, raw := range props {
				usedFields[k] = true
				if child, ok := raw.(map[string]any); ok {
					collectFields(child)
					if items, ok := child["items"].(map[string]any); ok {
						collectFields(items)
					}
					if ap, ok := child["additionalProperties"].(map[string]any); ok {
						collectFields(ap)
					}
				}
			}
		}
	}

	var validateExample func(method, prefix string, ex any, schema map[string]any)
	validateExample = func(method, prefix string, ex any, schema map[string]any) {
		if ex == nil || schema == nil {
			return
		}
		if m, ok := ex.(map[string]any); ok {
			props, _ := schema["properties"].(map[string]any)
			if len(props) == 0 && schema["additionalProperties"] != nil {
				return
			}
			for k, v := range m {
				rawProp, exists := props[k]
				if !exists {
					t.Errorf("%s example key %q not in input_schema.properties", method, prefix+k)
					continue
				}
				prop, _ := rawProp.(map[string]any)
				if enumVals, ok := prop["enum"].([]any); ok && len(enumVals) > 0 {
					matched := false
					for _, ev := range enumVals {
						if ev == v {
							matched = true
							break
						}
					}
					if !matched {
						t.Errorf("%s example key %q value %v not in enum %v", method, prefix+k, v, enumVals)
					}
				}
				validateExample(method, prefix+k+".", v, prop)
			}
		}
		if arr, ok := ex.([]any); ok {
			if items, ok := schema["items"].(map[string]any); ok {
				for _, elem := range arr {
					validateExample(method, prefix+"[].", elem, items)
				}
			}
		}
	}

	for _, lang := range []string{"zh", "en"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/rpc/v1/catalog?lang="+lang, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("catalog lang=%s failed: %d", lang, rr.Code)
		}
		var cat struct {
			Methods []struct {
				Method       string         `json:"method"`
				InputSchema  map[string]any `json:"input_schema"`
				OutputSchema map[string]any `json:"output_schema"`
				Example      any            `json:"example"`
			} `json:"methods"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &cat); err != nil {
			t.Fatalf("unmarshal catalog lang=%s: %v", lang, err)
		}
		for _, m := range cat.Methods {
			if m.Method == "system.newApiStatus" {
				t.Errorf("obsolete method %s still in catalog", m.Method)
			}
			validateExample(m.Method, "", m.Example, m.InputSchema)
			collectFields(m.InputSchema)
			collectFields(m.OutputSchema)
			if m.Method == "agent.create" {
				props, _ := m.InputSchema["properties"].(map[string]any)
				for _, removed := range []string{"ai_base_url", "api_protocol", "auth_header_mode"} {
					if _, exists := props[removed]; exists {
						t.Errorf("agent.create still exposes removed field %q", removed)
					}
				}
				mcProp, _ := props["model_config_id"].(map[string]any)
				desc, _ := mcProp["description"].(string)
				if strings.TrimSpace(desc) == "" {
					t.Errorf("catalog lang=%s agent.create.model_config_id missing localized description", lang)
				}
				if lang == "en" && containsCJK(desc) {
					t.Errorf("catalog lang=en agent.create.model_config_id has CJK description: %q", desc)
				}
			}
			if m.Method == "session.configure" {
				props, _ := m.InputSchema["properties"].(map[string]any)
				for _, ro := range []string{"snapshot_key", "snapshot_sha256", "compaction_summary"} {
					if _, exists := props[ro]; exists {
						t.Errorf("session.configure exposes read-only field %q", ro)
					}
				}
			}
			if m.Method == "template.register" {
				props, _ := m.InputSchema["properties"].(map[string]any)
				for _, ro := range []string{"builtin", "files_count", "owner_id", "created_at"} {
					if _, exists := props[ro]; exists {
						t.Errorf("template.register exposes read-only field %q", ro)
					}
				}
			}
		}
	}

	// 3. No duplicate keys across rpcFieldDocsA and rpcFieldDocsB, and no dead dictionary entries.
	for k := range rpcFieldDocsA {
		if _, dup := rpcFieldDocsB[k]; dup {
			t.Errorf("duplicate field doc key %q in both rpcFieldDocsA and rpcFieldDocsB", k)
		}
	}
	for _, dict := range []map[string][2]string{rpcFieldDocsA, rpcFieldDocsB} {
		for k := range dict {
			if !usedFields[k] && k != "code" && k != "ok" {
				t.Errorf("unused field doc key %q not present in any RPC schema", k)
			}
		}
	}
}
