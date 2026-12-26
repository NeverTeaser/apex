package swarmcore

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestValidMemberName(t *testing.T) {
	for _, ok := range []string{"parser", "api_v2", "a", "web-worker", "s123"} {
		if msg := ValidMemberName(ok); msg != "" {
			t.Fatalf("expected %q valid, got %q", ok, msg)
		}
	}
	for _, bad := range []string{"", "Coordinator", "coordinator", "you", "monitor", "all", "everyone", "user", "system", "1bad", "web-1", "a/b", "abcdefghijklmnopqrstuvwxy"} {
		if msg := ValidMemberName(bad); msg == "" {
			t.Fatalf("expected %q invalid", bad)
		}
	}
}

func TestParseMentionsAndRefs(t *testing.T) {
	m := ParseMentions("@Parser, check #4 and #12 with @#backend and @web-1_! Also ping @all and foo@bar.com @you.")
	if !m.All {
		t.Fatalf("expected All=true")
	}
	if !slices.Equal(m.Names, []string{"parser", "web-1", "you"}) {
		t.Fatalf("unexpected names: %v", m.Names)
	}
	if !slices.Equal(m.Channels, []string{"backend"}) {
		t.Fatalf("unexpected channels: %v", m.Channels)
	}
	refs := ParseRefs("See #4, #12, #4 and foo#99 and #1234567")
	if !slices.Equal(refs, []int{4, 12}) {
		t.Fatalf("unexpected refs: %v", refs)
	}
}

func TestDoneDetection(t *testing.T) {
	if !IsDonePost("@coordinator [done] all tests pass") {
		t.Fatalf("expected worker done post recognized")
	}
	if IsSwarmDone("@coordinator [done] all tests pass") {
		t.Fatalf("worker done with leading @mention must not end whole swarm")
	}
	if !IsDonePost("[DONE] final summary") || !IsSwarmDone("  [done] final summary") {
		t.Fatalf("expected coordinator swarm done recognized")
	}
	if got := DoneSummary("  [Done]  all good "); got != "all good" {
		t.Fatalf("unexpected summary: %q", got)
	}
}

func TestRecipientsExpansion(t *testing.T) {
	members := []domain.SwarmMember{
		{Name: "coordinator", Role: "coordinator", Channels: []string{"main"}},
		{Name: "web-1", Role: "worker", GroupName: "web", Channels: []string{"main", "ui"}},
		{Name: "web-2", Role: "worker", GroupName: "web", Channels: []string{"main", "ui"}},
		{Name: "api", Role: "worker", Channels: []string{"main", "backend"}},
		{Name: "dead", Role: "worker", GroupName: "web", Channels: []string{"main", "ui"}, Killed: true},
	}
	if got := Recipients(members, "coordinator", ParseMentions("@web please update @you")); !slices.Equal(got, []string{"web-1", "web-2", "you"}) {
		t.Fatalf("group expansion failed: %v", got)
	}
	if got := Recipients(members, "web-1", ParseMentions("@#ui sync")); !slices.Equal(got, []string{"web-2"}) {
		t.Fatalf("channel expansion should exclude sender & killed: %v", got)
	}
	if got := Recipients(members, "coordinator", ParseMentions("@all freeze")); !slices.Equal(got, []string{"web-1", "web-2", "api"}) {
		t.Fatalf("@all expansion failed: %v", got)
	}
}

func TestOpenAsks(t *testing.T) {
	members := []domain.SwarmMember{
		{Name: "coordinator", Role: "coordinator"},
		{Name: "api", Role: "worker"},
		{Name: "ui", Role: "worker"},
	}
	states := map[string]string{
		"coordinator": domain.SwarmMemberStateWaiting,
		"api":         domain.SwarmMemberStateWaiting,
		"ui":          domain.SwarmMemberStateWorking,
	}
	posts := []domain.SwarmPost{
		{Seq: 1, Agent: "you", Text: "@coordinator go", To: []string{"coordinator"}, Kind: "goal"},
		{Seq: 2, Agent: "api", Text: "@you which DB?", To: []string{"you"}},
		{Seq: 3, Agent: "ui", Text: "@you dark mode?", To: []string{"you"}},
		{Seq: 4, Agent: "coordinator", Text: "@you approve deploy?", To: []string{"you"}},
	}
	// ui is still working so excluded; api and coordinator are waiting.
	if asks := OpenAsks(false, members, posts, states); !slices.Equal(asks, []int{2, 4}) {
		t.Fatalf("expected [2 4], got %v", asks)
	}
	// If coordinator writes back to api, api's ask is resolved by peer.
	posts2 := append(slices.Clone(posts), domain.SwarmPost{Seq: 5, Agent: "coordinator", Text: "@api use postgres", To: []string{"api"}})
	if asks := OpenAsks(false, members, posts2, states); !slices.Equal(asks, []int{4}) {
		t.Fatalf("expected [4] after peer answered api, got %v", asks)
	}
	// If you posts on board, all earlier asks clear.
	posts3 := append(slices.Clone(posts2), domain.SwarmPost{Seq: 6, Agent: "you", Text: "@coordinator yes", To: []string{"coordinator"}})
	if asks := OpenAsks(false, members, posts3, states); len(asks) != 0 {
		t.Fatalf("expected cleared asks after user post, got %v", asks)
	}
}

func TestStallTick(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	states := map[string]string{
		"coordinator": domain.SwarmMemberStateWaiting,
		"api":         domain.SwarmMemberStateWaiting,
	}
	mon := domain.SwarmMonitorState{}
	// First quiet observation sets QuietSince, no alert yet.
	mon, alert := StallTick(StallInput{States: states, Now: base, Monitor: mon})
	if alert || mon.QuietSince == nil {
		t.Fatalf("expected quiet clock start, alert=%v mon=%+v", alert, mon)
	}
	// Before threshold: still no alert.
	mon, alert = StallTick(StallInput{States: states, Now: base.Add(2 * time.Minute), Monitor: mon})
	if alert {
		t.Fatalf("should not alert before threshold")
	}
	// At threshold: alert #1.
	mon, alert = StallTick(StallInput{States: states, Now: base.Add(StallThreshold), Monitor: mon})
	if !alert || mon.Alerts != 1 {
		t.Fatalf("expected alert #1, alert=%v mon=%+v", alert, mon)
	}
	// Within repeat window: suppressed.
	mon, alert = StallTick(StallInput{States: states, Now: base.Add(StallThreshold + 5*time.Minute), Monitor: mon})
	if alert {
		t.Fatalf("expected suppressed within repeat window")
	}
	// After repeat window: alert #2.
	mon, alert = StallTick(StallInput{States: states, Now: base.Add(StallThreshold + StallRepeat), Monitor: mon})
	if !alert || mon.Alerts != 2 {
		t.Fatalf("expected alert #2, alert=%v mon=%+v", alert, mon)
	}
	// Someone working resets alerts and quiet clock.
	workingStates := map[string]string{"coordinator": domain.SwarmMemberStateWorking, "api": domain.SwarmMemberStateWaiting}
	mon, alert = StallTick(StallInput{States: workingStates, Now: base.Add(20 * time.Minute), Monitor: mon})
	if alert || mon.Alerts != 0 || mon.QuietSince != nil {
		t.Fatalf("working should reset monitor, got %+v", mon)
	}
}

func TestPromptHelpers(t *testing.T) {
	p := BuildStallText(
		[]domain.SwarmMember{{Name: "coordinator", Role: "coordinator"}, {Name: "api", Role: "worker"}},
		map[string]string{"coordinator": domain.SwarmMemberStateWaiting, "api": domain.SwarmMemberStateBlocked},
		[]domain.SwarmPost{{Seq: 7}},
	)
	if !strings.Contains(p, "@coordinator [stall]") || !strings.Contains(p, "api (waiting on user)") || !strings.Contains(p, "#7") {
		t.Fatalf("unexpected stall text: %s", p)
	}
}
