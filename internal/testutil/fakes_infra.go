package testutil

import (
	"fmt"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/infra/minio"
)

// MemAX is a minimal thread-safe in-memory AXClient for tests.
type MemAX struct {
	Mu                          sync.Mutex
	Tasks, Gateways, Workspaces map[string]anyM
}

func NewMemAX() *MemAX {
	return &MemAX{Tasks: map[string]anyM{}, Gateways: map[string]anyM{}, Workspaces: map[string]anyM{}}
}
func (a *MemAX) list(m map[string]anyM, ns, key string) (anyM, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	var out []any
	for k, v := range m {
		if strings.HasPrefix(k, ns+"/") {
			out = append(out, v)
		}
	}
	return anyM{key: out}, nil
}
func (a *MemAX) put(m map[string]anyM, obj anyM) (anyM, error) {
	a.Mu.Lock()
	if meta, _ := obj["metadata"].(anyM); meta != nil {
		m[fmt.Sprint(meta["atespace"])+"/"+fmt.Sprint(meta["name"])] = obj
	}
	a.Mu.Unlock()
	return obj, nil
}
func (a *MemAX) ListGateways(_ cx, ns string) (anyM, error) {
	return a.list(a.Gateways, ns, "gateways")
}
func (a *MemAX) CreateGateway(_ cx, gw anyM) (anyM, error) { return a.put(a.Gateways, gw) }
func (a *MemAX) UpdateGateway(_ cx, gw anyM) (anyM, error) { return a.put(a.Gateways, gw) }
func (a *MemAX) DeleteGateway(_ cx, ns, n string) error    { return gDelV(&a.Mu, a.Gateways, ns+"/"+n) }
func (a *MemAX) ListWorkspaces(_ cx, ns string) (anyM, error) {
	return a.list(a.Workspaces, ns, "workspaces")
}
func (a *MemAX) CreateWorkspace(_ cx, ws anyM) (anyM, error) { return a.put(a.Workspaces, ws) }
func (a *MemAX) DeleteWorkspace(_ cx, ns, n string) error {
	return gDelV(&a.Mu, a.Workspaces, ns+"/"+n)
}
func (a *MemAX) ListTasks(_ cx, ns string) (anyM, error)      { return a.list(a.Tasks, ns, "tasks") }
func (a *MemAX) CreateTask(_ cx, t anyM) (anyM, error)        { return a.put(a.Tasks, t) }
func (a *MemAX) SuspendTask(c cx, ns, n string) (anyM, error) { return a.GetTask(c, ns, n) }
func (a *MemAX) ResumeTask(c cx, ns, n string) (anyM, error)  { return a.GetTask(c, ns, n) }
func (a *MemAX) DeleteTask(_ cx, ns, n string) error          { return gDelV(&a.Mu, a.Tasks, ns+"/"+n) }
func (a *MemAX) GetWorkspace(_ cx, ns, name string) (anyM, error) {
	if w, _ := gGet(&a.Mu, a.Workspaces, ns+"/"+name); w != nil {
		return *w, nil
	}
	return nil, domain.ErrNotFound
}
func (a *MemAX) GetTask(_ cx, ns, name string) (anyM, error) {
	if t, _ := gGet(&a.Mu, a.Tasks, ns+"/"+name); t != nil {
		return *t, nil
	}
	return nil, fmt.Errorf("%w: task %s/%s not found", domain.ErrNotFound, ns, name)
}

// MemObj is a minimal in-memory ObjectStore.
type MemObj struct {
	Mu     sync.Mutex
	Data   map[string][]byte
	Types  map[string]string
	OnList func(prefix string)
}

func NewMemObj() *MemObj                            { return &MemObj{Data: map[string][]byte{}, Types: map[string]string{}} }
func (o *MemObj) Bucket() string                    { return "test-bucket" }
func (o *MemObj) Endpoint() string                  { return "http://minio.local" }
func (o *MemObj) EnsureBucket(cx) error             { return nil }
func (o *MemObj) DeleteObject(_ cx, k string) error { return gDelV(&o.Mu, o.Data, k) }
func (o *MemObj) PutObject(_ cx, k, ct string, data []byte) error {
	o.Mu.Lock()
	o.Data[k], o.Types[k] = append([]byte(nil), data...), ct
	o.Mu.Unlock()
	return nil
}
func (o *MemObj) GetObject(_ cx, k string) ([]byte, string, error) {
	o.Mu.Lock()
	defer o.Mu.Unlock()
	if d, ok := o.Data[k]; ok {
		return append([]byte(nil), d...), o.Types[k], nil
	}
	return nil, "", domain.ErrNotFound
}
func (o *MemObj) ListObjects(_ cx, prefix string) ([]minio.ObjectInfo, error) {
	if o.OnList != nil {
		o.OnList(prefix)
	}
	o.Mu.Lock()
	defer o.Mu.Unlock()
	var out []minio.ObjectInfo
	for k, d := range o.Data {
		if strings.HasPrefix(k, prefix) {
			out = append(out, minio.ObjectInfo{Key: k, Size: int64(len(d))})
		}
	}
	return out, nil
}
