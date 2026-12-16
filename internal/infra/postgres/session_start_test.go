package postgres

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/transport/httpapi"
)

type testWakeClient struct {
	service.AXClient
	resume func() error
}

func (a *testWakeClient) GetTask(_ context.Context, ns, n string) (map[string]any, error) {
	return map[string]any{"metadata": map[string]any{"name": n, "atespace": ns}}, nil
}
func (a *testWakeClient) ResumeTask(context.Context, string, string) (map[string]any, error) {
	return nil, a.resume()
}
func TestSessionWakeThroughBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h, ax := pgT{t}, &testWakeClient{}
	svc := service.NewHubService(config.Config{DefaultAtespace: "tenant"}, ax, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(isolatedStore(t)())
	server := httptest.NewServer(httpapi.NewServer(svc, nil, nil).Handler())
	defer server.Close()
	_, err := svc.CreateTaskSession(ctx, "tenant", "worker", "session", "")
	h.noErr(err)
	var bridge *http.Response
	ax.resume = func() error {
		time.Sleep(20 * time.Millisecond)
		req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/internal/bridge/stream?atespace=tenant&task=worker&runner=pi", nil)
		if err == nil {
			bridge, err = server.Client().Do(req)
		}
		return err
	}
	h.noErr(svc.EnsureBridgeOnline(ctx, "tenant", "worker", "session", true, nil))
	defer bridge.Body.Close()
	for {
		rows, err := svc.ListGlobalSessions(ctx, "tenant", "worker", "", "session", "", 10, 0)
		h.chk(err == nil && len(rows) == 1 && rows[0].LatestWake != nil, "session wake: %+v %v", rows, err)
		if wake := rows[0].LatestWake; !wake.Pending {
			h.chk(wake.Failure == "" && wake.DurationMs >= 20 && rows[0].LatestStart != nil && rows[0].LatestStart.DurationMs == wake.DurationMs, "wrong wake: %+v", wake)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
