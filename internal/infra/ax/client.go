package ax

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

//go:embed ax.protoset
var protosetBytes []byte

type Client struct {
	conn      *grpc.ClientConn
	methods   map[string]protoreflect.MethodDescriptor
	unmarshal protojson.UnmarshalOptions
	marshal   protojson.MarshalOptions
}

func New(target string) (*Client, error) {
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(protosetBytes, &fds); err != nil {
		return nil, fmt.Errorf("unmarshal ax.protoset: %w", err)
	}
	files, err := protodesc.NewFiles(&fds)
	var desc protoreflect.Descriptor
	if err == nil {
		desc, err = files.FindDescriptorByName("ax.v1alpha1.AX")
	}
	svc, ok := desc.(protoreflect.ServiceDescriptor)
	if err != nil || !ok {
		return nil, fmt.Errorf("load service ax.v1alpha1.AX: %w", err)
	}
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("dial ax-server %s: %w", target, err)
	}
	methods, types := make(map[string]protoreflect.MethodDescriptor, svc.Methods().Len()), dynamicpb.NewTypes(files)
	for i := range svc.Methods().Len() {
		methods[string(svc.Methods().Get(i).Name())] = svc.Methods().Get(i)
	}
	return &Client{conn: conn, methods: methods, unmarshal: protojson.UnmarshalOptions{Resolver: types}, marshal: protojson.MarshalOptions{Resolver: types}}, nil
}
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}
func (c *Client) InvokeJSON(ctx context.Context, methodName string, reqObj any) (map[string]any, error) {
	method := c.methods[methodName]
	if method == nil {
		return nil, fmt.Errorf("unknown AX RPC method %q", methodName)
	}
	reqMsg, respMsg := dynamicpb.NewMessage(method.Input()), dynamicpb.NewMessage(method.Output())
	var raw []byte
	var err error
	if reqObj != nil {
		if raw, err = json.Marshal(reqObj); err == nil {
			err = c.unmarshal.Unmarshal(raw, reqMsg)
		}
	}
	if err == nil {
		err = c.conn.Invoke(ctx, "/ax.v1alpha1.AX/"+methodName, reqMsg, respMsg)
	}
	var out map[string]any
	if err == nil {
		if raw, err = c.marshal.Marshal(respMsg); err == nil {
			err = json.Unmarshal(raw, &out)
		}
	}
	return out, err
}

const (
	axListPageSize = 200
	axMaxListPages = 50
)

func (c *Client) listAllPages(ctx context.Context, methodName, ns, itemsKey string) (map[string]any, error) {
	var merged []any
	var lastResp map[string]any
	token := ""
	seenTokens := map[string]struct{}{}
	for range axMaxListPages {
		req := map[string]any{"atespace": ns, "page_size": axListPageSize}
		if token != "" {
			req["page_token"] = token
		}
		resp, err := c.InvokeJSON(ctx, methodName, req)
		if err != nil {
			return nil, err
		}
		lastResp = resp
		if items, ok := resp[itemsKey].([]any); ok {
			merged = append(merged, items...)
		}
		next, _ := resp["nextPageToken"].(string)
		if next == "" {
			next, _ = resp["next_page_token"].(string)
		}
		if next == "" {
			break
		}
		if _, dup := seenTokens[next]; dup {
			break
		}
		seenTokens[next] = struct{}{}
		token = next
	}
	if lastResp == nil {
		lastResp = map[string]any{}
	}
	delete(lastResp, "nextPageToken")
	delete(lastResp, "next_page_token")
	if len(merged) > 0 {
		lastResp[itemsKey] = merged
	}
	return lastResp, nil
}
func (c *Client) ListGateways(ctx context.Context, ns string) (map[string]any, error) {
	return c.listAllPages(ctx, "ListGateways", ns, "gateways")
}
func (c *Client) GetGateway(ctx context.Context, ns, n string) (map[string]any, error) {
	return c.InvokeJSON(ctx, "GetGateway", map[string]any{"atespace": ns, "name": n})
}
func (c *Client) CreateGateway(ctx context.Context, gw map[string]any) (map[string]any, error) {
	return c.InvokeJSON(ctx, "CreateGateway", map[string]any{"gateway": gw})
}
func (c *Client) UpdateGateway(ctx context.Context, gw map[string]any) (map[string]any, error) {
	return c.InvokeJSON(ctx, "UpdateGateway", map[string]any{"gateway": gw})
}
func (c *Client) DeleteGateway(ctx context.Context, ns, n string) error {
	_, err := c.InvokeJSON(ctx, "DeleteGateway", map[string]any{"atespace": ns, "name": n})
	return err
}
func (c *Client) ListWorkspaces(ctx context.Context, ns string) (map[string]any, error) {
	return c.listAllPages(ctx, "ListWorkspaces", ns, "workspaces")
}
func (c *Client) GetWorkspace(ctx context.Context, ns, n string) (map[string]any, error) {
	return c.InvokeJSON(ctx, "GetWorkspace", map[string]any{"atespace": ns, "name": n})
}
func (c *Client) CreateWorkspace(ctx context.Context, ws map[string]any) (map[string]any, error) {
	return c.InvokeJSON(ctx, "CreateWorkspace", map[string]any{"workspace": ws})
}
func (c *Client) DeleteWorkspace(ctx context.Context, ns, n string) error {
	_, err := c.InvokeJSON(ctx, "DeleteWorkspace", map[string]any{"atespace": ns, "name": n})
	return err
}
func (c *Client) ListTasks(ctx context.Context, ns string) (map[string]any, error) {
	return c.listAllPages(ctx, "ListTasks", ns, "tasks")
}
func (c *Client) GetTask(ctx context.Context, ns, n string) (map[string]any, error) {
	return c.InvokeJSON(ctx, "GetTask", map[string]any{"atespace": ns, "name": n})
}
func (c *Client) CreateTask(ctx context.Context, task map[string]any) (map[string]any, error) {
	return c.InvokeJSON(ctx, "CreateTask", map[string]any{"task": task})
}
func (c *Client) SuspendTask(ctx context.Context, ns, n string) (map[string]any, error) {
	return c.InvokeJSON(ctx, "SuspendTask", map[string]any{"atespace": ns, "name": n})
}
func (c *Client) ResumeTask(ctx context.Context, ns, n string) (map[string]any, error) {
	return c.InvokeJSON(ctx, "ResumeTask", map[string]any{"atespace": ns, "name": n})
}
func (c *Client) DeleteTask(ctx context.Context, ns, n string) error {
	_, err := c.InvokeJSON(ctx, "DeleteTask", map[string]any{"atespace": ns, "name": n})
	return err
}
