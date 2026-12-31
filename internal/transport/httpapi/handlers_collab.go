package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *Server) handleCollabListAgents(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, map[string]any{"agents": s.svc.ListCollabAgentsForSession(r.Context(), strings.TrimSpace(q.Get("atespace")), strings.TrimSpace(q.Get("team")), strings.TrimSpace(q.Get("caller")), strings.TrimSpace(q.Get("caller_agent")), strings.TrimSpace(q.Get("session_id")), strings.TrimSpace(q.Get("parent_run_id")))})
}
func (s *Server) handleCollabCallAgent(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		handleDecode(w, r, func(req domain.CollabCallRequest) (domain.CollabCallResult, error) {
			return s.svc.CallSubAgent(r.Context(), req)
		})
	}
}
func (s *Server) handleCollabProbeRun(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	ctx := r.Context()
	if ns := strings.TrimSpace(q.Get("atespace")); ns != "" {
		ctx = domain.WithActiveTenant(ctx, ns)
	}
	if q.Get("wait") == "1" || strings.EqualFold(q.Get("wait"), "true") {
		sec, _ := strconv.Atoi(q.Get("timeout"))
		if sec <= 0 || sec > 30 {
			sec = 25
		}
		res, err := s.svc.WaitProbeCollabRun(ctx, r.PathValue("id"), time.Duration(sec)*time.Second)
		respond(w, res, err)
		return
	}
	res, err := s.svc.ProbeCollabRun(ctx, r.PathValue("id"))
	respond(w, res, err)
}
func (s *Server) handleCollabBoardRead(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentBridgeAuth(w, r) {
		return
	}
	q := r.URL.Query()
	ctx := r.Context()
	if ns := strings.TrimSpace(q.Get("atespace")); ns != "" {
		ctx = domain.WithActiveTenant(ctx, ns)
	}
	teamID := strings.TrimSpace(q.Get("team"))
	if teamID == "" {
		teamID = "global"
	}
	writeJSON(w, http.StatusOK, map[string]any{"team_id": teamID, "messages": s.svc.GetTeamBoard(ctx, teamID, queryInt(r, "limit", 20))})
}
func (s *Server) handleCollabBoardPost(w http.ResponseWriter, r *http.Request) {
	if s.requireAgentBridgeAuth(w, r) {
		type bridgeBoardPostReq struct {
			TeamID    string          `json:"team_id"`
			SessionID string          `json:"session_id,omitempty"`
			From      string          `json:"from"`
			To        string          `json:"to"`
			Kind      string          `json:"kind"`
			Content   string          `json:"content"`
			Artifacts json.RawMessage `json:"artifacts,omitempty"`
		}
		handleDecode(w, r, func(req bridgeBoardPostReq) (domain.TeamBoardMessage, error) {
			var arts []protocol.ArtifactInfo
			if len(req.Artifacts) > 0 && string(req.Artifacts) != "null" {
				var rawArts []protocol.ArtifactInfo
				if err := json.Unmarshal(req.Artifacts, &rawArts); err == nil {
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
				} else {
					var keys []string
					if err2 := json.Unmarshal(req.Artifacts, &keys); err2 == nil {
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
				}
			}
			return s.svc.PostTeamBoard(r.Context(), req.TeamID, domain.TeamBoardMessage{SessionID: req.SessionID, From: req.From, To: req.To, Kind: req.Kind, Content: req.Content, Artifacts: arts})
		})
	}
}
func (s *Server) handleBridgeDownloadArtifact(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.requireBridgeAuthClaims(w, r)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if err := s.svc.AuthorizeBridgeArtifactDownload(r.Context(), claims, key); err != nil {
		writeDomainError(w, err)
		return
	}
	data, ct, err := s.svc.DownloadArtifact(r.Context(), key)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) //nolint:gosec // internal bridge-authenticated binary artifact download
}
