package domain

import (
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	SwarmCoordinator = "coordinator"
	SwarmYou         = "you"
	SwarmMonitor     = "monitor"
	SwarmAll         = "all"
	SwarmMainChannel = "main"

	SwarmMemberStateStarting = "starting"
	SwarmMemberStateWorking  = "working"
	SwarmMemberStateWaiting  = "waiting"
	SwarmMemberStateBlocked  = "blocked"
	SwarmMemberStateStopped  = "stopped"
	SwarmMemberStateKilled   = "killed"
)

type SwarmChannel struct {
	Name      string `json:"name"`
	Archived  bool   `json:"archived,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
}

type SwarmPlanGoal struct {
	Title string `json:"title,omitempty"`
	Line  string `json:"line,omitempty"`
}

type SwarmPlanThread struct {
	ID    string   `json:"id,omitempty"`
	Title string   `json:"title,omitempty"`
	Goal  string   `json:"goal,omitempty"`
	Tasks []string `json:"tasks,omitempty"`
}

type SwarmPlan struct {
	Goal    *SwarmPlanGoal    `json:"goal,omitempty"`
	Tasks   map[string]string `json:"tasks,omitempty"`
	Threads []SwarmPlanThread `json:"threads,omitempty"`
}

type SwarmDone struct {
	Seq     int       `json:"seq"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
}

type SwarmMonitorState struct {
	Alerts      int        `json:"alerts"`
	LastAlertAt *time.Time `json:"last_alert_at,omitempty"`
	QuietSince  *time.Time `json:"quiet_since,omitempty"`
}

type Swarm struct {
	ID              string            `json:"id"`
	Atespace        string            `json:"atespace"`
	TeamID          string            `json:"team_id,omitempty"`
	SessionID       string            `json:"session_id,omitempty"`
	Title           string            `json:"title"`
	CoordinatorTask string            `json:"coordinator_task"`
	GatewayName     string            `json:"gateway_name,omitempty"`
	WorkspaceName   string            `json:"workspace_name,omitempty"`
	WorkspacePath   string            `json:"workspace_path,omitempty"`
	Channels        []SwarmChannel    `json:"channels"`
	Plan            *SwarmPlan        `json:"plan,omitempty"`
	Done            *SwarmDone        `json:"done,omitempty"`
	Monitor         SwarmMonitorState `json:"monitor"`
	NextSeq         int               `json:"next_seq"`
	OwnerID         string            `json:"owner_id,omitempty"`
	OwnerUsername   string            `json:"owner_username,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

type SwarmMember struct {
	SwarmID       string    `json:"swarm_id"`
	Name          string    `json:"name"`
	Role          string    `json:"role"` // coordinator | worker
	TaskName      string    `json:"task_name"`
	SessionID     string    `json:"session_id"`
	Runtime       string    `json:"runtime,omitempty"`
	ModelConfigID string    `json:"model_config_id,omitempty"`
	Model         string    `json:"model,omitempty"`
	Parent        string    `json:"parent,omitempty"`
	GroupName     string    `json:"group,omitempty"`
	Channels      []string  `json:"channels"`
	Killed        bool      `json:"killed,omitempty"`
	Done          bool      `json:"done,omitempty"`
	BriefSeq      int       `json:"brief_seq,omitempty"`
	LastReadSeq   int       `json:"last_read_seq"`
	WokeAtSeq     int       `json:"woke_at_seq,omitempty"`
	NudgedAtSeq   int       `json:"nudged_at_seq,omitempty"`
	AnsweredSeq   int       `json:"answered_seq,omitempty"`
	ActiveRunID   string    `json:"active_run_id,omitempty"`
	Workdir       string    `json:"workdir,omitempty"`
	WorkspaceMode string    `json:"workspace_mode,omitempty"`
	JoinedAt      time.Time `json:"joined_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SwarmPost struct {
	SwarmID    string                  `json:"swarm_id,omitempty"`
	Seq        int                     `json:"seq"`
	Agent      string                  `json:"agent"`
	Text       string                  `json:"text"`
	Channel    string                  `json:"channel,omitempty"`
	To         []string                `json:"to"`
	All        bool                    `json:"all,omitempty"`
	Kind       string                  `json:"kind,omitempty"` // goal | brief | done | stall | nudge | system | error
	Refs       []int                   `json:"refs,omitempty"`
	Artifacts  []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	RunID      string                  `json:"run_id,omitempty"`
	DurationMs int64                   `json:"duration_ms,omitempty"`
	Time       time.Time               `json:"time"`
}

type SwarmEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
	Last  int    `json:"last"`
}

type SwarmBlockedMember struct {
	MemberName string `json:"member_name"`
	TaskName   string `json:"task_name"`
	RunID      string `json:"run_id"`
	ApprovalID string `json:"approval_id"`
	Tool       string `json:"tool,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

type SwarmInfo struct {
	ID              string               `json:"id"`
	Atespace        string               `json:"atespace"`
	TeamID          string               `json:"team_id,omitempty"`
	SessionID       string               `json:"session_id,omitempty"`
	Title           string               `json:"title"`
	CoordinatorTask string               `json:"coordinator_task"`
	CreatedAt       time.Time            `json:"created_at"`
	UpdatedAt       time.Time            `json:"updated_at"`
	Done            *SwarmDone           `json:"done,omitempty"`
	Counts          map[string]int       `json:"counts"`
	Stalls          int                  `json:"stalls"`
	Asks            []int                `json:"asks"`
	Blocked         []SwarmBlockedMember `json:"blocked,omitempty"`
}

type SwarmMemberView struct {
	Name              string     `json:"name"`
	Role              string     `json:"role"`
	TaskName          string     `json:"task_name"`
	SessionID         string     `json:"session_id"`
	Runtime           string     `json:"runtime,omitempty"`
	ModelConfigID     string     `json:"model_config_id,omitempty"`
	Model             string     `json:"model,omitempty"`
	Parent            string     `json:"parent,omitempty"`
	Group             string     `json:"group,omitempty"`
	State             string     `json:"state"`
	Done              bool       `json:"done"`
	Posts             int        `json:"posts"`
	LastPostAt        *time.Time `json:"last_post_at,omitempty"`
	Activity          string     `json:"activity,omitempty"`
	ActiveRunID       string     `json:"active_run_id,omitempty"`
	PendingApprovalID string     `json:"pending_approval_id,omitempty"`
	Unread            int        `json:"unread"`
	Brief             string     `json:"brief,omitempty"`
	Channels          []string   `json:"channels"`
	Workdir           string     `json:"workdir,omitempty"`
	JoinedAt          time.Time  `json:"joined_at"`
}

type SwarmSnapshot struct {
	ETag      string            `json:"etag"`
	Unchanged bool              `json:"unchanged,omitempty"`
	Swarm     *SwarmInfo        `json:"swarm,omitempty"`
	Members   []SwarmMemberView `json:"members,omitempty"`
	Posts     []SwarmPost       `json:"posts,omitempty"`
	Total     int               `json:"total,omitempty"`
	Edges     []SwarmEdge       `json:"edges,omitempty"`
	Channels  []SwarmChannel    `json:"channels,omitempty"`
	Plan      *SwarmPlan        `json:"plan,omitempty"`
}

type SwarmAddRequest struct {
	SwarmID       string   `json:"swarm_id,omitempty"`
	TeamID        string   `json:"team_id,omitempty"`
	SessionID     string   `json:"session_id,omitempty"`
	Atespace      string   `json:"atespace,omitempty"`
	CallerTask    string   `json:"caller_task,omitempty"`
	CallerMember  string   `json:"caller_member,omitempty"`
	Name          string   `json:"name"`
	Brief         string   `json:"brief"`
	Title         string   `json:"title,omitempty"`
	Template      string   `json:"template,omitempty"`
	Runtime       string   `json:"runtime,omitempty"`
	ModelConfigID string   `json:"model_config_id,omitempty"`
	Model         string   `json:"model,omitempty"`
	N             int      `json:"n,omitempty"`
	Tasks         []string `json:"tasks,omitempty"`
	Channels      []string `json:"channels,omitempty"`
	WorkspaceMode string   `json:"workspace,omitempty"`
}

type SwarmAddedMember struct {
	Name      string `json:"name"`
	TaskName  string `json:"task_name"`
	SessionID string `json:"session_id"`
	Runtime   string `json:"runtime,omitempty"`
	Model     string `json:"model,omitempty"`
}

type SwarmAddResult struct {
	SwarmID string             `json:"swarm_id"`
	Title   string             `json:"title"`
	Added   []SwarmAddedMember `json:"added"`
	Errors  []string           `json:"errors,omitempty"`
}

type SwarmPostRequest struct {
	SwarmID      string                  `json:"swarm_id,omitempty"`
	TeamID       string                  `json:"team_id,omitempty"`
	SessionID    string                  `json:"session_id,omitempty"`
	Atespace     string                  `json:"atespace,omitempty"`
	CallerTask   string                  `json:"caller_task,omitempty"`
	CallerMember string                  `json:"caller_member,omitempty"`
	As           string                  `json:"as,omitempty"`
	Text         string                  `json:"text"`
	Channel      string                  `json:"channel,omitempty"`
	Kind         string                  `json:"kind,omitempty"`
	Artifacts    []protocol.ArtifactInfo `json:"artifacts,omitempty"`
}

type SwarmChannelRequest struct {
	SwarmID      string `json:"swarm_id,omitempty"`
	Atespace     string `json:"atespace,omitempty"`
	CallerMember string `json:"caller_member,omitempty"`
	As           string `json:"as,omitempty"`
	Action       string `json:"action"` // list | create | subscribe | unsubscribe | archive
	Name         string `json:"name,omitempty"`
}

type SwarmModelRequest struct {
	SwarmID       string `json:"swarm_id,omitempty"`
	Atespace      string `json:"atespace,omitempty"`
	CallerMember  string `json:"caller_member,omitempty"`
	As            string `json:"as,omitempty"`
	Name          string `json:"name,omitempty"`
	ModelConfigID string `json:"model_config_id,omitempty"`
	Model         string `json:"model,omitempty"`
}

type SwarmKillRequest struct {
	SwarmID      string `json:"swarm_id,omitempty"`
	Atespace     string `json:"atespace,omitempty"`
	CallerMember string `json:"caller_member,omitempty"`
	As           string `json:"as,omitempty"`
	Name         string `json:"name"`
}

type SwarmStartRequest struct {
	TeamID    string `json:"team_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Goal      string `json:"goal"`
	Title     string `json:"title,omitempty"`
}
