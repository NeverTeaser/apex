package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/collab"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *HubService) buildHarnessSwarmTools(ha domain.HarnessAgent, dl protocol.DownlinkMessage) ([]map[string]any, string, func(context.Context, string, string) (string, int)) {
	swarmID := strings.TrimSpace(dl.SwarmID)
	teamID := strings.TrimSpace(dl.TeamID)
	member := cmp.Or(strings.TrimSpace(dl.SwarmMember), domain.SwarmCoordinator)
	ns := ha.Atespace
	sid := defaultStr(dl.SessionID, "default")

	execFn := func(ctx context.Context, name, rawArgs string) (string, int) {
		switch name {
		case "swarm_add":
			var a domain.SwarmAddRequest
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
				return fmt.Sprintf("invalid swarm_add args: %v", err), 1
			}
			a.SwarmID, a.TeamID, a.SessionID, a.Atespace, a.CallerTask, a.CallerMember = swarmID, teamID, sid, ns, ha.Name, member
			res, err := s.SwarmAdd(ctx, a)
			if err != nil {
				return fmt.Sprintf("swarm_add failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "swarm_post":
			var a struct {
				Text      string   `json:"text"`
				Channel   string   `json:"channel,omitempty"`
				Artifacts []string `json:"artifacts,omitempty"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.Text) == "" {
				return "swarm_post requires text", 1
			}
			arts := make([]protocol.ArtifactInfo, 0, len(a.Artifacts))
			for _, ak := range a.Artifacts {
				if k := strings.TrimSpace(ak); k != "" {
					arts = append(arts, protocol.ArtifactInfo{Key: k, Filename: path.Base(k)})
				}
			}
			post, err := s.SwarmPost(ctx, domain.SwarmPostRequest{
				SwarmID: swarmID, TeamID: teamID, SessionID: sid, Atespace: ns,
				CallerTask: ha.Name, CallerMember: member,
				Text: a.Text, Channel: a.Channel, Artifacts: arts,
			})
			if err != nil {
				return fmt.Sprintf("swarm_post failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(post, "", "  ")
			return string(b), 0

		case "swarm_read":
			var a struct {
				Since    *int   `json:"since,omitempty"`
				Limit    int    `json:"limit,omitempty"`
				Mentions bool   `json:"mentions,omitempty"`
				Channel  string `json:"channel,omitempty"`
			}
			_ = json.Unmarshal([]byte(rawArgs), &a)
			res, err := s.SwarmRead(ctx, swarmID, ns, member, a.Since, a.Limit, a.Mentions, a.Channel)
			if err != nil {
				return fmt.Sprintf("swarm_read failed: %v", err), 1
			}
			if txt, _ := res["text"].(string); txt != "" {
				return runtime.TruncateToolText(txt, 32*1024), 0
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return runtime.TruncateToolText(string(b), 32*1024), 0

		case "swarm_wait":
			var a struct {
				Since          *int `json:"since,omitempty"`
				All            bool `json:"all,omitempty"`
				TimeoutSeconds int  `json:"timeout_seconds,omitempty"`
			}
			_ = json.Unmarshal([]byte(rawArgs), &a)
			res, err := s.SwarmWait(ctx, swarmID, ns, member, a.Since, !a.All, a.TimeoutSeconds)
			if err != nil {
				return fmt.Sprintf("swarm_wait failed: %v", err), 1
			}
			if txt, _ := res["text"].(string); txt != "" {
				return runtime.TruncateToolText(txt, 32*1024), 0
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "swarm_status":
			res, err := s.SwarmStatus(ctx, swarmID, ns, member)
			if err != nil {
				return fmt.Sprintf("swarm_status failed: %v", err), 1
			}
			if txt, _ := res["text"].(string); txt != "" {
				return txt, 0
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "swarm_title":
			var a struct {
				Title string `json:"title"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.Title) == "" {
				return "swarm_title requires title", 1
			}
			sw, err := s.SwarmTitle(ctx, swarmID, ns, member, "", a.Title)
			if err != nil {
				return fmt.Sprintf("swarm_title failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(map[string]any{"swarm_id": sw.ID, "title": sw.Title}, "", "  ")
			return string(b), 0

		case "swarm_plan":
			var plan domain.SwarmPlan
			if err := json.Unmarshal([]byte(rawArgs), &plan); err != nil {
				return fmt.Sprintf("invalid swarm_plan json: %v", err), 1
			}
			saved, err := s.SwarmPlan(ctx, swarmID, ns, member, "", plan)
			if err != nil {
				return fmt.Sprintf("swarm_plan failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(saved, "", "  ")
			return string(b), 0

		case "swarm_model":
			var a domain.SwarmModelRequest
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
				return fmt.Sprintf("invalid swarm_model args: %v", err), 1
			}
			a.SwarmID, a.Atespace, a.CallerMember = swarmID, ns, member
			res, err := s.SwarmModel(ctx, a)
			if err != nil {
				return fmt.Sprintf("swarm_model failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "swarm_kill":
			var a domain.SwarmKillRequest
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.Name) == "" {
				return "swarm_kill requires name", 1
			}
			a.SwarmID, a.Atespace, a.CallerMember = swarmID, ns, member
			res, err := s.SwarmKill(ctx, a)
			if err != nil {
				return fmt.Sprintf("swarm_kill failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "swarm_channel":
			var a domain.SwarmChannelRequest
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
				return fmt.Sprintf("invalid swarm_channel args: %v", err), 1
			}
			a.SwarmID, a.Atespace, a.CallerMember = swarmID, ns, member
			res, err := s.SwarmChannel(ctx, a)
			if err != nil {
				return fmt.Sprintf("swarm_channel failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return string(b), 0

		case "hub_list_agents":
			cards := s.ListCollabAgentsForSession(ctx, ns, teamID, ha.Name, "", sid, dl.ReqID)
			b, _ := json.MarshalIndent(map[string]any{"agents": cards}, "", "  ")
			return string(b), 0

		case "hub_fetch_artifact":
			var a collab.FetchArtifactArgs
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.ArtifactKey) == "" {
				return "hub_fetch_artifact requires artifact_key", 1
			}
			key := strings.TrimLeft(strings.TrimSpace(a.ArtifactKey), "/")
			if !strings.HasPrefix(key, ns+"/") && !strings.HasPrefix(key, "tasks/"+ns+"/") {
				return "forbidden: artifact key outside current tenant", 1
			}
			if s.store == nil {
				return "artifact object store unavailable", 1
			}
			raw, _, err := s.store.GetObject(ctx, key)
			if err != nil {
				return fmt.Sprintf("hub_fetch_artifact failed: %v", err), 1
			}
			return runtime.TruncateToolText(string(raw), 32*1024), 0

		default:
			return fmt.Sprintf("unknown swarm tool %q", name), 1
		}
	}
	return collab.SwarmOpenAIToolsSchema(), collab.SwarmSystemHint, execFn
}
