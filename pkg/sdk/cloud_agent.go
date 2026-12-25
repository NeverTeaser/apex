package sdk

import "context"

func (c *Client) SnapshotSession(ctx context.Context, task, sessionID string, suspend bool, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "session.snapshot", map[string]any{"task": task, "session_id": sessionID, "suspend": suspend}, opts...)
}

func (c *Client) GetSessionWorkspaceTree(ctx context.Context, task, sessionID, subPath string, maxEntries int, opts ...CallOption) (map[string]any, error) {
	body := map[string]any{"task": task, "session_id": sessionID}
	if subPath != "" {
		body["path"] = subPath
	}
	if maxEntries > 0 {
		body["max_entries"] = maxEntries
	}
	return rpc[map[string]any](ctx, c, "session.workspaceTree", body, opts...)
}

func (c *Client) ReadSessionWorkspaceFile(ctx context.Context, task, sessionID, filePath string, maxBytes int, opts ...CallOption) (map[string]any, error) {
	body := map[string]any{"task": task, "session_id": sessionID, "path": filePath}
	if maxBytes > 0 {
		body["max_bytes"] = maxBytes
	}
	return rpc[map[string]any](ctx, c, "session.workspaceFile", body, opts...)
}

func (c *Client) GetSessionWorkspaceDiff(ctx context.Context, task, sessionID, subPath string, opts ...CallOption) (map[string]any, error) {
	body := map[string]any{"task": task, "session_id": sessionID}
	if subPath != "" {
		body["path"] = subPath
	}
	return rpc[map[string]any](ctx, c, "session.workspaceDiff", body, opts...)
}

func (c *Client) ListTriggers(ctx context.Context, opts ...CallOption) ([]map[string]any, error) {
	return rpcField[[]map[string]any](ctx, c, "trigger.list", map[string]any{}, "triggers", opts...)
}

func (c *Client) UpsertTrigger(ctx context.Context, req map[string]any, opts ...CallOption) (map[string]any, error) {
	return rpc[map[string]any](ctx, c, "trigger.upsert", req, opts...)
}

func (c *Client) DeleteTrigger(ctx context.Context, id string, opts ...CallOption) (bool, error) {
	res, err := rpc[map[string]any](ctx, c, "trigger.delete", map[string]any{"id": id}, opts...)
	if err != nil {
		return false, err
	}
	ok, _ := res["deleted"].(bool)
	return ok, nil
}

func (c *Client) FireTrigger(ctx context.Context, id, event string, payload map[string]any, opts ...CallOption) (map[string]any, error) {
	body := map[string]any{"id": id, "event": event}
	if len(payload) > 0 {
		body["payload"] = payload
	}
	return rpc[map[string]any](ctx, c, "trigger.fire", body, opts...)
}
