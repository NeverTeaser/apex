package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReview_HandleStreamRunConcurrentSubscribersNoMapRace(t *testing.T) {
	meta, hub := testutil.NewMemMeta(), service.NewSessionHub()
	meta.Users["u-admin"] = domain.User{ID: "u-admin", Username: "admin", Role: "admin"}
	meta.AddKey("kak_sse_race_key", domain.APIKey{ID: "k-sse", UserID: "u-admin", Scopes: []string{"*"}})
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, hub, nil, "# Spec").WithMetadataStore(meta)
	srv := NewServer(svc, nil, nil)
	ctx := context.Background()
	svc.StartRunWithOptions(ctx, service.StartRunOptions{RunID: "run-sse-race", Atespace: "default", TaskName: "t1", Prompt: "go"})

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/rpc/v1/run.stream", strings.NewReader(`{"id":"run-sse-race"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer kak_sse_race_key")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
		}()
	}
	time.Sleep(25 * time.Millisecond)

	sharedMeta := map[string]any{"model": "gpt-5"}
	for i := 1; i <= 20; i++ {
		hub.PublishRunRecord(domain.RunEventRecord{
			Seq:       i,
			RunID:     "run-sse-race",
			EventType: protocol.EventDelta,
			Event:     protocol.BridgeEvent{ReqID: "run-sse-race", Type: protocol.EventDelta, Content: "x", Meta: sharedMeta},
		})
	}
	hub.PublishRunRecord(domain.RunEventRecord{
		Seq:       21,
		RunID:     "run-sse-race",
		EventType: protocol.EventDone,
		Event:     protocol.BridgeEvent{ReqID: "run-sse-race", Type: protocol.EventDone, Meta: sharedMeta},
	})
	wg.Wait()
	if _, mutated := sharedMeta["seq"]; mutated {
		t.Fatalf("handleStreamRun mutated shared Event.Meta in place: %v", sharedMeta)
	}
}
