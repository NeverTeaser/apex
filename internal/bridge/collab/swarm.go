package collab

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

const (
	swarmToolsJSON = `[
{"name":"swarm_add","description":"Spawn one or more specialist worker members in this swarm and publicly post their brief on the shared board. Use n or tasks for a numbered group (name-1..name-k). Workers start immediately and report back via @mentions.","inputSchema":{"type":"object","required":["name","brief"],"properties":{"name":{"type":"string","description":"Short lowercase member or group base name (e.g. 'parser', 'verifier', 'web'). Never reuse killed names."},"brief":{"type":"string","description":"Self-contained task assignment: what the worker owns, what not to touch, and what done looks like."},"template":{"type":"string","description":"Optional runtime template ID (e.g. 'builtin-react', 'omp', 'pi', 'acp'). Defaults to caller/team default."},"model":{"type":"string","description":"Optional model ID override."},"model_config_id":{"type":"string","description":"Optional platform ModelConfig ID."},"n":{"type":"integer","description":"Optional number of identical copies to spawn (name-1..name-n, max 12)."},"tasks":{"type":"array","items":{"type":"string"},"description":"Optional per-worker task slices to spawn a sharded group (name-1..name-k)."},"channels":{"type":"array","items":{"type":"string"},"description":"Optional channels to subscribe the new member(s) to (always includes main)."}}}},
{"name":"swarm_post","description":"Post a message to the shared swarm board. @name wakes that member (or numbered group), @all wakes everyone, @#channel wakes channel subscribers, @you asks the user. Prefix with [done] when finished (workers: '@<parent> [done] ...'; coordinator final wrap-up: '[done] ...').","inputSchema":{"type":"object","required":["text"],"properties":{"text":{"type":"string","description":"Message text. Include @mentions only for members who must act next."},"channel":{"type":"string","description":"Optional channel name (default 'main')."},"artifacts":{"type":"array","items":{"type":"string"},"description":"Optional MinIO artifact keys to attach."}}}},
{"name":"swarm_read","description":"Read posts from the shared swarm board in your subscribed channels.","inputSchema":{"type":"object","properties":{"since":{"type":"integer","description":"Only return posts with seq > since. Pass 0 to read from the beginning."},"limit":{"type":"integer","description":"Max posts to return (default 40)."},"mentions":{"type":"boolean","description":"If true, only return posts mentioning you."},"channel":{"type":"string","description":"Optional channel filter."}}}},
{"name":"swarm_wait","description":"Block briefly until a new post arrives naming you (or any post when all=true). Prefer ending your turn to park instead of looping on swarm_wait.","inputSchema":{"type":"object","properties":{"since":{"type":"integer","description":"Wait for posts with seq > since (defaults to your last read seq)."},"all":{"type":"boolean","description":"Wait for any post in your channels instead of mentions only."},"timeout_seconds":{"type":"integer","description":"Max seconds to wait (5-120, default 60)."}}}},
{"name":"swarm_status","description":"Inspect the live status of all swarm members (working, waiting, blocked, stopped, killed), runtime, model, done flags, and post counts.","inputSchema":{"type":"object","properties":{}}},
{"name":"swarm_title","description":"Set a concise title for the swarm (coordinator only).","inputSchema":{"type":"object","required":["title"],"properties":{"title":{"type":"string","description":"Short descriptive title (max 80 chars)."}}}},
{"name":"swarm_plan","description":"Publish or update the structured execution plan shown in the Swarm Overview panel (coordinator only).","inputSchema":{"type":"object","properties":{"goal":{"type":"object","properties":{"title":{"type":"string"},"line":{"type":"string"}}},"tasks":{"type":"object","additionalProperties":{"type":"string"},"description":"Map of member name to short task description."},"threads":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"title":{"type":"string"},"goal":{"type":"string"},"tasks":{"type":"array","items":{"type":"string"}}}}}}}},
{"name":"swarm_model","description":"Switch a waiting or stopped member (or numbered group) to another model while preserving its conversation.","inputSchema":{"type":"object","properties":{"name":{"type":"string","description":"Target member or group name (defaults to caller)."},"model_config_id":{"type":"string","description":"Platform ModelConfig ID."},"model":{"type":"string","description":"Model ID."}}}},
{"name":"swarm_kill","description":"Permanently terminate a worker member (or numbered group) and remove its runtime. Killed names are never reused.","inputSchema":{"type":"object","required":["name"],"properties":{"name":{"type":"string","description":"Member or group base name to terminate."}}}},
{"name":"swarm_channel","description":"Manage board topic channels: list, create, subscribe, unsubscribe, or archive.","inputSchema":{"type":"object","required":["action"],"properties":{"action":{"type":"string","enum":["list","create","subscribe","unsubscribe","archive"]},"name":{"type":"string","description":"Channel name (required for actions other than list)."}}}},
{"name":"hub_list_agents","description":"Discover available specialist runtime templates and online instances allowed for this team.","inputSchema":{"type":"object","properties":{}}},
{"name":"hub_fetch_artifact","description":"Download an artifact produced by another swarm member into /workspace/inputs/ so you can inspect or reuse it.","inputSchema":{"type":"object","required":["artifact_key"],"properties":{"artifact_key":{"type":"string","description":"Artifact object key from the board."},"save_to":{"type":"string","description":"Optional relative filename under /workspace/inputs/."}}}}
]`

	SwarmSystemHint = "You are connected to Apex Agent Swarm (MCP server \"ax-hub\"). Tools: swarm_add, swarm_post, swarm_read, swarm_wait, swarm_status, swarm_title, swarm_plan, swarm_model, swarm_kill, swarm_channel, hub_list_agents, hub_fetch_artifact. @name on the board is a doorbell that wakes that member when idle — end your turn to park cleanly instead of polling. Use [done] to mark completion."
)

var (
	cachedSwarmToolDefs []map[string]any
	swarmCLISubcommands = map[string]string{
		"add": "swarm_add", "post": "swarm_post", "read": "swarm_read", "wait": "swarm_wait",
		"status": "swarm_status", "title": "swarm_title", "plan": "swarm_plan",
		"model": "swarm_model", "kill": "swarm_kill", "channel": "swarm_channel",
		"list-agents": "hub_list_agents", "fetch": "hub_fetch_artifact",
	}
)

func init() { _ = json.Unmarshal([]byte(swarmToolsJSON), &cachedSwarmToolDefs) }

func SwarmToolDefs() []map[string]any { return cachedSwarmToolDefs }

func SwarmOpenAIToolsSchema() []map[string]any {
	out := make([]map[string]any, len(cachedSwarmToolDefs))
	for i, d := range cachedSwarmToolDefs {
		out[i] = map[string]any{"type": "function", "function": map[string]any{"name": d["name"], "description": d["description"], "parameters": d["inputSchema"]}}
	}
	return out
}

func (c *Client) swarmMeta(ctx context.Context) (string, string, string) {
	cc := runtime.CollabFrom(ctx)
	team, _, _ := c.callerMeta(ctx)
	return cmp.Or(cc.SwarmID, c.swarmID), cmp.Or(cc.SwarmMember, c.swarmMember), team
}

func (c *Client) IsSwarmMode(ctx context.Context) bool {
	sid, _, _ := c.swarmMeta(ctx)
	return sid != ""
}

func (c *Client) executeSwarmTool(ctx context.Context, name string, rawArgs []byte) (string, error) {
	swID, member, team := c.swarmMeta(ctx)
	if swID == "" && team == "" {
		return "", fmt.Errorf("not inside an active swarm (missing swarm_id)")
	}
	var payload map[string]any
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &payload)
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["swarm_id"] = swID
	payload["caller_member"] = member
	payload["caller_task"] = c.callerTask
	payload["atespace"] = c.atespace
	if team != "" {
		payload["team_id"] = team
	}
	if c.sessionID != "" {
		payload["session_id"] = c.sessionID
	}

	switch name {
	case "swarm_add":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/add", payload)
	case "swarm_post":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/post", payload)
	case "swarm_read":
		q := url.Values{"swarm_id": {swID}, "member": {member}, "atespace": {c.atespace}}
		if v, ok := payload["since"]; ok {
			q.Set("since", fmt.Sprint(v))
		}
		if v, ok := payload["limit"]; ok {
			q.Set("limit", fmt.Sprint(v))
		}
		if v, ok := payload["mentions"]; ok && fmt.Sprint(v) == "true" {
			q.Set("mentions", "1")
		}
		if v, _ := payload["channel"].(string); strings.TrimSpace(v) != "" {
			q.Set("channel", strings.TrimSpace(v))
		}
		return c.doJSON(ctx, c.httpClient, http.MethodGet, "/internal/swarm/read?"+q.Encode(), nil)
	case "swarm_wait":
		q := url.Values{"swarm_id": {swID}, "member": {member}, "atespace": {c.atespace}}
		if v, ok := payload["since"]; ok {
			q.Set("since", fmt.Sprint(v))
		}
		if v, ok := payload["all"]; ok && fmt.Sprint(v) == "true" {
			q.Set("all", "1")
		}
		if v, ok := payload["timeout_seconds"]; ok {
			q.Set("timeout", fmt.Sprint(v))
		}
		return c.doJSON(ctx, c.httpClient, http.MethodGet, "/internal/swarm/wait?"+q.Encode(), nil)
	case "swarm_status":
		q := url.Values{"swarm_id": {swID}, "member": {member}, "atespace": {c.atespace}}
		return c.doJSON(ctx, c.httpClient, http.MethodGet, "/internal/swarm/status?"+q.Encode(), nil)
	case "swarm_title":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/title", payload)
	case "swarm_plan":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/plan", payload)
	case "swarm_model":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/model", payload)
	case "swarm_kill":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/kill", payload)
	case "swarm_channel":
		return c.doJSON(ctx, c.httpClient, http.MethodPost, "/internal/swarm/channel", payload)
	default:
		return "", fmt.Errorf("unknown swarm tool: %s", name)
	}
}

func RunSwarmCLI(args []string, cfg bridgecfg.Config) int {
	if len(args) == 0 || swarmCLISubcommands[args[0]] == "" {
		fmt.Fprintln(os.Stderr, "usage: swarm <add|post|read|wait|status|title|plan|model|kill|channel|list-agents|fetch> [json-args]")
		return 2
	}
	raw := "{}"
	if len(args) >= 2 {
		raw = args[1]
	}
	if out, err := NewClient(cfg).ExecuteTool(context.Background(), swarmCLISubcommands[args[0]], []byte(raw)); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	} else {
		fmt.Println(out)
		return 0
	}
}
