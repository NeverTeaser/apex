package ax

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

func startFakeAXGRPC(t *testing.T, handler func(method string, req map[string]any) (map[string]any, error)) (*Client, func()) {
	t.Helper()
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(protosetBytes, &fds); err != nil {
		t.Fatalf("unmarshal protoset: %v", err)
	}
	files, err := protodesc.NewFiles(&fds)
	if err != nil {
		t.Fatalf("protodesc.NewFiles: %v", err)
	}
	desc, err := files.FindDescriptorByName("ax.v1alpha1.AX")
	if err != nil {
		t.Fatalf("find service: %v", err)
	}
	svc := desc.(protoreflect.ServiceDescriptor)
	methods := map[string]protoreflect.MethodDescriptor{}
	for i := range svc.Methods().Len() {
		m := svc.Methods().Get(i)
		methods[string(m.Name())] = m
	}
	types := dynamicpb.NewTypes(files)
	marshaler := protojson.MarshalOptions{Resolver: types}
	unmarshaler := protojson.UnmarshalOptions{Resolver: types}

	srv := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		fullMethod, ok := grpc.MethodFromServerStream(stream)
		if !ok {
			return fmt.Errorf("missing method")
		}
		name := strings.TrimPrefix(fullMethod, "/ax.v1alpha1.AX/")
		md := methods[name]
		if md == nil {
			return fmt.Errorf("unknown method %s", name)
		}
		reqMsg := dynamicpb.NewMessage(md.Input())
		if err := stream.RecvMsg(reqMsg); err != nil {
			return err
		}
		rawReq, err := marshaler.Marshal(reqMsg)
		if err != nil {
			return err
		}
		reqMap := map[string]any{}
		if len(rawReq) > 0 {
			_ = json.Unmarshal(rawReq, &reqMap)
		}
		respMap, err := handler(name, reqMap)
		if err != nil {
			return err
		}
		rawResp, err := json.Marshal(respMap)
		if err != nil {
			return err
		}
		respMsg := dynamicpb.NewMessage(md.Output())
		if err := unmarshaler.Unmarshal(rawResp, respMsg); err != nil {
			return err
		}
		return stream.SendMsg(respMsg)
	}))

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(lis) }()

	client, err := New(lis.Addr().String())
	if err != nil {
		srv.Stop()
		_ = lis.Close()
		t.Fatalf("ax.New: %v", err)
	}
	return client, func() {
		_ = client.Close()
		srv.Stop()
		_ = lis.Close()
	}
}

func TestListPaginationMergesAllPages(t *testing.T) {
	var calls atomic.Int32
	client, cleanup := startFakeAXGRPC(t, func(method string, req map[string]any) (map[string]any, error) {
		calls.Add(1)
		if ps, _ := req["pageSize"].(float64); int(ps) != axListPageSize {
			return nil, fmt.Errorf("expected pageSize=%d, got %v", axListPageSize, req["pageSize"])
		}
		tok, _ := req["pageToken"].(string)
		switch method {
		case "ListTasks":
			switch tok {
			case "":
				return map[string]any{
					"tasks":         []any{map[string]any{"metadata": map[string]any{"name": "task-1", "atespace": "default"}}},
					"nextPageToken": "p2",
				}, nil
			case "p2":
				return map[string]any{
					"tasks":         []any{map[string]any{"metadata": map[string]any{"name": "task-2", "atespace": "default"}}},
					"nextPageToken": "p3",
				}, nil
			case "p3":
				return map[string]any{
					"tasks": []any{map[string]any{"metadata": map[string]any{"name": "task-3", "atespace": "default"}}},
				}, nil
			}
		case "ListWorkspaces":
			switch tok {
			case "":
				return map[string]any{
					"workspaces":    []any{map[string]any{"metadata": map[string]any{"name": "ws-1", "atespace": "default"}}},
					"nextPageToken": "w2",
				}, nil
			case "w2":
				return map[string]any{
					"workspaces": []any{map[string]any{"metadata": map[string]any{"name": "ws-2", "atespace": "default"}}},
				}, nil
			}
		case "ListGateways":
			switch tok {
			case "":
				return map[string]any{
					"gateways":      []any{map[string]any{"metadata": map[string]any{"name": "gw-1", "atespace": "default"}}},
					"nextPageToken": "g2",
				}, nil
			case "g2":
				return map[string]any{
					"gateways": []any{map[string]any{"metadata": map[string]any{"name": "gw-2", "atespace": "default"}}},
				}, nil
			}
		}
		return map[string]any{}, nil
	})
	defer cleanup()

	ctx := context.Background()
	tasksResp, err := client.ListTasks(ctx, "default")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	tasks, _ := tasksResp["tasks"].([]any)
	if len(tasks) != 3 {
		t.Fatalf("expected 3 merged tasks, got %d (%v)", len(tasks), tasksResp)
	}
	if _, hasTok := tasksResp["nextPageToken"]; hasTok {
		t.Fatalf("expected nextPageToken stripped from merged response")
	}

	wsResp, err := client.ListWorkspaces(ctx, "default")
	if err != nil {
		t.Fatalf("ListWorkspaces: %v", err)
	}
	if ws, _ := wsResp["workspaces"].([]any); len(ws) != 2 {
		t.Fatalf("expected 2 merged workspaces, got %d", len(ws))
	}

	gwResp, err := client.ListGateways(ctx, "default")
	if err != nil {
		t.Fatalf("ListGateways: %v", err)
	}
	if gws, _ := gwResp["gateways"].([]any); len(gws) != 2 {
		t.Fatalf("expected 2 merged gateways, got %d", len(gws))
	}
	if calls.Load() != 7 {
		t.Fatalf("expected 7 total paginated RPCs, got %d", calls.Load())
	}
}

func TestListPaginationBreaksRepeatedTokenLoop(t *testing.T) {
	var calls atomic.Int32
	client, cleanup := startFakeAXGRPC(t, func(_ string, _ map[string]any) (map[string]any, error) {
		calls.Add(1)
		return map[string]any{
			"tasks":         []any{map[string]any{"metadata": map[string]any{"name": "t1"}}},
			"nextPageToken": "stuck-token",
		}, nil
	})
	defer cleanup()

	resp, err := client.ListTasks(context.Background(), "default")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected cycle breaker to stop after 2 calls, got %d", calls.Load())
	}
	if items, _ := resp["tasks"].([]any); len(items) != 2 {
		t.Fatalf("expected 2 items collected before cycle break, got %d", len(items))
	}
}
