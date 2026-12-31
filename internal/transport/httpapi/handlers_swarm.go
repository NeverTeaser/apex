package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func parseBridgeArtifacts(raw json.RawMessage) []protocol.ArtifactInfo {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var arts []protocol.ArtifactInfo
	var rawArts []protocol.ArtifactInfo
	if err := json.Unmarshal(raw, &rawArts); err == nil {
		for _, a := range rawArts {
			a.Key, a.Filename = strings.TrimSpace(a.Key), strings.TrimSpace(a.Filename)
			if a.Filename == "" && a.Key != "" {
				a.Filename = path.Base(strings.TrimRight(a.Key, "/"))
			}
			if a.Filename == "" || a.Filename == "." || a.Filename == "/" {
				continue
			}
			if a.DownloadPath == "" && a.Key != "" && !strings.HasPrefix(a.Key, "/") {
				a.DownloadPath = "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(a.Key)
			}
			arts = append(arts, a)
		}
		return arts
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err == nil {
		for _, k := range keys {
			k = strings.TrimRight(strings.TrimSpace(k), "/")
			fn := path.Base(k)
			if k == "" || fn == "" || fn == "." || fn == "/" {
				continue
			}
			dp := ""
			if !strings.HasPrefix(k, "/") {
				dp = "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(k)
			}
			arts = append(arts, protocol.ArtifactInfo{Key: k, Filename: fn, DownloadPath: dp})
		}
	}
	return arts
}

func (s *Server) handleSwarmAdd(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		handleDecode(w, r, func(req domain.SwarmAddRequest) (domain.SwarmAddResult, error) {
			return s.svc.SwarmAdd(r.Context(), req)
		})
	}
}

func (s *Server) handleSwarmPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	type bridgeSwarmPostReq struct {
		SwarmID      string          `json:"swarm_id"`
		TeamID       string          `json:"team_id"`
		SessionID    string          `json:"session_id"`
		Atespace     string          `json:"atespace"`
		CallerTask   string          `json:"caller_task"`
		CallerMember string          `json:"caller_member"`
		Text         string          `json:"text"`
		Channel      string          `json:"channel"`
		Kind         string          `json:"kind"`
		Artifacts    json.RawMessage `json:"artifacts,omitempty"`
	}
	handleDecode(w, r, func(req bridgeSwarmPostReq) (domain.SwarmPost, error) {
		return s.svc.SwarmPost(r.Context(), domain.SwarmPostRequest{
			SwarmID: req.SwarmID, TeamID: req.TeamID, SessionID: req.SessionID,
			Atespace: req.Atespace, CallerTask: req.CallerTask, CallerMember: req.CallerMember,
			Text: req.Text, Channel: req.Channel, Kind: req.Kind,
			Artifacts: parseBridgeArtifacts(req.Artifacts),
		})
	})
}

func (s *Server) handleSwarmRead(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	var since *int
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			since = &v
		}
	}
	mentions := q.Get("mentions") == "1" || strings.EqualFold(q.Get("mentions"), "true")
	res, err := s.svc.SwarmRead(r.Context(), strings.TrimSpace(q.Get("swarm_id")), strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("member")), since, queryInt(r, "limit", 40), mentions, strings.TrimSpace(q.Get("channel")))
	respond(w, res, err)
}

func (s *Server) handleSwarmWait(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	var since *int
	if raw := strings.TrimSpace(q.Get("since")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			since = &v
		}
	}
	all := q.Get("all") == "1" || strings.EqualFold(q.Get("all"), "true")
	res, err := s.svc.SwarmWait(r.Context(), strings.TrimSpace(q.Get("swarm_id")), strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("member")), since, !all, queryInt(r, "timeout", 60))
	respond(w, res, err)
}

func (s *Server) handleSwarmStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	res, err := s.svc.SwarmStatus(r.Context(), strings.TrimSpace(q.Get("swarm_id")), strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("member")))
	respond(w, res, err)
}

func (s *Server) handleSwarmTitle(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	type reqT struct {
		SwarmID      string `json:"swarm_id"`
		Atespace     string `json:"atespace"`
		CallerMember string `json:"caller_member"`
		Title        string `json:"title"`
	}
	handleDecode(w, r, func(req reqT) (*domain.Swarm, error) {
		return s.svc.SwarmTitle(r.Context(), req.SwarmID, req.Atespace, req.CallerMember, "", req.Title)
	})
}

func (s *Server) handleSwarmPlan(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	type reqT struct {
		SwarmID      string                   `json:"swarm_id"`
		Atespace     string                   `json:"atespace"`
		CallerMember string                   `json:"caller_member"`
		Goal         *domain.SwarmPlanGoal    `json:"goal,omitempty"`
		Tasks        map[string]string        `json:"tasks,omitempty"`
		Threads      []domain.SwarmPlanThread `json:"threads,omitempty"`
	}
	handleDecode(w, r, func(req reqT) (*domain.SwarmPlan, error) {
		return s.svc.SwarmPlan(r.Context(), req.SwarmID, req.Atespace, req.CallerMember, "", domain.SwarmPlan{
			Goal: req.Goal, Tasks: req.Tasks, Threads: req.Threads,
		})
	})
}

func (s *Server) handleSwarmModel(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		handleDecode(w, r, func(req domain.SwarmModelRequest) (map[string]any, error) {
			return s.svc.SwarmModel(r.Context(), req)
		})
	}
}

func (s *Server) handleSwarmKill(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		handleDecode(w, r, func(req domain.SwarmKillRequest) (map[string]any, error) {
			return s.svc.SwarmKill(r.Context(), req)
		})
	}
}

func (s *Server) handleSwarmChannel(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		handleDecode(w, r, func(req domain.SwarmChannelRequest) (map[string]any, error) {
			return s.svc.SwarmChannel(r.Context(), req)
		})
	}
}
