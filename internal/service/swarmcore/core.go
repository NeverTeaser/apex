// Package swarmcore holds the pure, I/O-free rules of Apex Agent Swarm:
// mention parsing, recipient routing, member name validation, [done] detection,
// open human asks, mention graph edges, and stall monitoring.
package swarmcore

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	StallThreshold = 3 * time.Minute
	StallRepeat    = 10 * time.Minute
	StallMaxAlerts = 3
)

var (
	nameRE          = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
	groupNumRE      = regexp.MustCompile(`-\d+$`)
	mentionRE       = regexp.MustCompile(`(^|[^A-Za-z0-9_@#./-])@(#?)([A-Za-z][A-Za-z0-9_-]*)`)
	trailingPunctRE = regexp.MustCompile(`[-_]+$`)
	refsRE          = regexp.MustCompile(`(^|[^A-Za-z0-9_&#])#(\d{1,6})\b`)
	donePostRE      = regexp.MustCompile(`^\s*(?:@#?[A-Za-z][A-Za-z0-9_-]*[\s,:]*)*\[[dD][oO][nN][eE]\]`)
	swarmDoneRE     = regexp.MustCompile(`^\s*\[[dD][oO][nN][eE]\]`)
	doneHeadRE      = regexp.MustCompile(`^\s*\[[dD][oO][nN][eE]\]\s*`)
	leadingMention  = regexp.MustCompile(`^@\S+\s*`)

	reservedNames = map[string]bool{
		domain.SwarmCoordinator: true,
		domain.SwarmYou:         true,
		domain.SwarmMonitor:     true,
		domain.SwarmAll:         true,
		"everyone":              true,
		"swarm":                 true,
		"user":                  true,
		"me":                    true,
		"system":                true,
	}
)

type Mentions struct {
	Names    []string
	Channels []string
	All      bool
}

func ValidMemberName(name string) string {
	if !nameRE.MatchString(name) {
		return "名称仅允许小写字母开头，由小写字母、数字、- 和 _ 组成，最长 24 位"
	}
	if reservedNames[name] {
		return `"` + name + `" 为保留名称`
	}
	if groupNumRE.MatchString(name) {
		return "以 -<数字> 结尾的名称归属于编号分组，请改用 n 或 tasks 参数"
	}
	return ""
}

func ValidChannelName(name string) string {
	if !nameRE.MatchString(name) {
		return "频道名称仅允许小写字母开头，由小写字母、数字、- 和 _ 组成，最长 24 位"
	}
	return ""
}

func ParseMentions(text string) Mentions {
	out := Mentions{Names: []string{}, Channels: []string{}}
	for _, m := range mentionRE.FindAllStringSubmatch(text, -1) {
		word := trailingPunctRE.ReplaceAllString(strings.ToLower(m[3]), "")
		if word == "" {
			continue
		}
		switch {
		case m[2] != "":
			if !slices.Contains(out.Channels, word) {
				out.Channels = append(out.Channels, word)
			}
		case word == domain.SwarmAll || word == "everyone":
			out.All = true
		default:
			if !slices.Contains(out.Names, word) {
				out.Names = append(out.Names, word)
			}
		}
	}
	return out
}

func ParseRefs(text string) []int {
	out := []int{}
	for _, m := range refsRE.FindAllStringSubmatch(text, -1) {
		n, err := strconv.Atoi(m[2])
		if err == nil && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func IsDonePost(text string) bool {
	return donePostRE.MatchString(text)
}

func IsSwarmDone(text string) bool {
	return swarmDoneRE.MatchString(text)
}

func DoneSummary(text string) string {
	return strings.TrimSpace(doneHeadRE.ReplaceAllString(text, ""))
}

func BriefBody(text string) string {
	return strings.TrimSpace(leadingMention.ReplaceAllString(text, ""))
}

// Recipients resolves the exact member names (plus "you") that a post rings,
// expanding direct names, numbered groups, @#channels, and @all while omitting sender and killed members.
func Recipients(members []domain.SwarmMember, from string, m Mentions) []string {
	var out []string
	add := func(n string) {
		if n != "" && n != from && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	byName := make(map[string]domain.SwarmMember, len(members))
	live := make([]domain.SwarmMember, 0, len(members))
	for _, mem := range members {
		byName[mem.Name] = mem
		if !mem.Killed {
			live = append(live, mem)
		}
	}
	for _, n := range m.Names {
		if n == domain.SwarmYou {
			add(domain.SwarmYou)
			continue
		}
		if d, ok := byName[n]; ok && !d.Killed {
			add(d.Name)
		}
		for _, x := range live {
			if x.GroupName == n {
				add(x.Name)
			}
		}
	}
	for _, ch := range m.Channels {
		for _, x := range live {
			if slices.Contains(x.Channels, ch) {
				add(x.Name)
			}
		}
	}
	if m.All {
		for _, x := range live {
			add(x.Name)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

// PendingFor returns unread posts after m.LastReadSeq that ring member m.
func PendingFor(m domain.SwarmMember, posts []domain.SwarmPost) []domain.SwarmPost {
	var out []domain.SwarmPost
	for _, p := range posts {
		if p.Seq > m.LastReadSeq && p.Agent != m.Name && slices.Contains(p.To, m.Name) {
			out = append(out, p)
		}
	}
	return out
}

// OpenAsks computes post seqs that still wait for human ("you") action.
func OpenAsks(swarmDone bool, members []domain.SwarmMember, posts []domain.SwarmPost, states map[string]string) []int {
	out := []int{}
	if swarmDone {
		return out
	}
	byName := make(map[string]domain.SwarmMember, len(members))
	coordAnswered := 0
	for _, m := range members {
		byName[m.Name] = m
		if m.Name == domain.SwarmCoordinator {
			coordAnswered = m.AnsweredSeq
		}
	}
	writtenTo := map[string]bool{}
	for i := len(posts) - 1; i >= 0; i-- {
		p := posts[i]
		if p.Agent == domain.SwarmYou {
			break
		}
		m, ok := byName[p.Agent]
		if p.Kind == "" && slices.Contains(p.To, domain.SwarmYou) && ok && !m.Killed && !m.Done &&
			p.Seq > m.AnsweredSeq && p.Seq > coordAnswered &&
			(m.Role != "worker" || !writtenTo[m.Name]) {
			st := states[m.Name]
			if st != domain.SwarmMemberStateWorking && st != domain.SwarmMemberStateStarting {
				out = append(out, p.Seq)
			}
		}
		for _, to := range p.To {
			if to != p.Agent {
				writtenTo[to] = true
			}
		}
	}
	slices.Reverse(out)
	return out
}

// ComputeEdges builds ordered directed mention edges weighted by post count.
func ComputeEdges(posts []domain.SwarmPost) []domain.SwarmEdge {
	idx := map[string]int{}
	out := make([]domain.SwarmEdge, 0, 16)
	for _, p := range posts {
		for _, to := range p.To {
			k := p.Agent + "\x00" + to
			if pos, ok := idx[k]; ok {
				out[pos].Count++
				out[pos].Last = p.Seq
			} else {
				idx[k] = len(out)
				out = append(out, domain.SwarmEdge{From: p.Agent, To: to, Count: 1, Last: p.Seq})
			}
		}
	}
	return out
}

type StallInput struct {
	States  map[string]string
	Pending map[string]int
	Now     time.Time
	Monitor domain.SwarmMonitorState
	Done    bool
}

// StallTick evaluates one monitor sweep: alerts when nobody is working or starting,
// nothing is queued for delivery, and that quiet period has held for StallThreshold.
func StallTick(in StallInput) (domain.SwarmMonitorState, bool) {
	mon := in.Monitor
	liveCount := 0
	working := false
	delivering := false
	for name, st := range in.States {
		if st == domain.SwarmMemberStateKilled || st == domain.SwarmMemberStateStopped {
			continue
		}
		liveCount++
		if st == domain.SwarmMemberStateWorking || st == domain.SwarmMemberStateStarting {
			working = true
		}
		if st == domain.SwarmMemberStateWaiting && in.Pending[name] > 0 {
			delivering = true
		}
	}
	if in.Done || liveCount == 0 {
		mon.QuietSince = nil
		return mon, false
	}
	if working {
		mon.Alerts = 0
		mon.QuietSince = nil
		return mon, false
	}
	if delivering {
		mon.QuietSince = nil
		return mon, false
	}
	if mon.QuietSince == nil {
		t := in.Now.UTC()
		mon.QuietSince = &t
		return mon, false
	}
	if in.Now.Sub(*mon.QuietSince) < StallThreshold {
		return mon, false
	}
	if mon.Alerts >= StallMaxAlerts {
		return mon, false
	}
	if mon.LastAlertAt != nil && in.Now.Sub(*mon.LastAlertAt) < StallRepeat {
		return mon, false
	}
	t := in.Now.UTC()
	mon.Alerts++
	mon.LastAlertAt = &t
	return mon, true
}

// MemberDepth returns how deeply nested a member is under coordinator (coordinator=0, direct worker=1, helper=2, ...).
func MemberDepth(members []domain.SwarmMember, name string) int {
	byName := make(map[string]domain.SwarmMember, len(members))
	for _, m := range members {
		byName[m.Name] = m
	}
	depth := 0
	cur := name
	seen := map[string]bool{}
	for cur != "" && cur != domain.SwarmCoordinator && !seen[cur] {
		seen[cur] = true
		m, ok := byName[cur]
		if !ok || m.Parent == "" {
			break
		}
		depth++
		cur = m.Parent
	}
	return depth
}

// LiveChannels filters chans to keep #main and non-archived channels.
func LiveChannels(all []domain.SwarmChannel, chans []string) []string {
	open := map[string]bool{domain.SwarmMainChannel: true}
	for _, c := range all {
		if !c.Archived && c.Name != "" {
			open[c.Name] = true
		}
	}
	out := make([]string, 0, len(chans))
	for _, ch := range chans {
		if open[ch] && !slices.Contains(out, ch) {
			out = append(out, ch)
		}
	}
	if !slices.Contains(out, domain.SwarmMainChannel) {
		out = append([]string{domain.SwarmMainChannel}, out...)
	}
	return out
}
