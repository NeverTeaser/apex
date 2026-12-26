package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	swarmTickInterval = 5 * time.Second
	swarmRetryBackoff = 15 * time.Second
)

// StartSwarmLoop runs the background doorbell & stall-monitor control loop.
func (s *HubService) StartSwarmLoop(ctx context.Context) {
	if !s.swarmLoopRunning.CompareAndSwap(false, true) {
		return
	}
	defer s.swarmLoopRunning.Store(false)
	ticker := time.NewTicker(swarmTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case swarmID := <-s.swarmWake:
			if strings.TrimSpace(swarmID) != "" {
				s.sweepSwarm(ctx, swarmID)
			} else {
				s.sweepAllActiveSwarms(ctx)
			}
		case <-ticker.C:
			s.sweepAllActiveSwarms(ctx)
		}
	}
}

func (s *HubService) kickSwarmSweep(swarmID string) {
	if s.swarmWake == nil {
		return
	}
	select {
	case s.swarmWake <- strings.TrimSpace(swarmID):
	default:
	}
	// If StartSwarmLoop wasn't launched (e.g. unit tests without main loop), run a one-shot async sweep.
	if !s.swarmLoopRunning.Load() && strings.TrimSpace(swarmID) != "" {
		id := strings.TrimSpace(swarmID)
		s.goBackground(func() {
			sctx, cancel := s.shutdownContext()
			defer cancel()
			s.sweepSwarm(sctx, id)
		})
	}
}

func (s *HubService) sweepAllActiveSwarms(ctx context.Context) {
	ss, ok := s.swarmStore()
	if !ok {
		return
	}
	swarms, err := ss.ListActiveSwarms(ctx, 100)
	if err != nil {
		return
	}
	for _, sw := range swarms {
		if ctx.Err() != nil {
			return
		}
		s.sweepSwarm(ctx, sw.ID)
	}
}

// SweepSwarm runs one control-plane doorbell & stall-monitor pass for swarmID (exported for deterministic tests).
func (s *HubService) SweepSwarm(ctx context.Context, swarmID string) {
	s.sweepSwarm(ctx, swarmID)
}

func (s *HubService) sweepSwarm(ctx context.Context, swarmID string) {
	ss, ok := s.swarmStore()
	if !ok || strings.TrimSpace(swarmID) == "" {
		return
	}
	unlock := s.swarmLocks.Lock("swarm:" + swarmID)
	defer unlock()

	sw, err := ss.GetSwarm(ctx, swarmID)
	if err != nil || sw == nil {
		return
	}
	now := s.swarmNow()
	if sw.Done != nil && now.Sub(sw.Done.At) > time.Hour {
		return
	}
	members, err := ss.ListSwarmMembers(ctx, sw.ID)
	if err != nil || len(members) == 0 {
		return
	}
	posts, err := ss.ListSwarmPosts(ctx, sw.ID, 0, swarmSnapshotPosts)
	if err != nil {
		return
	}

	// 1. Reconcile active_run_id if a run already reached terminal state (e.g. after replica restart).
	reconciledAny := false
	for i := range members {
		m := &members[i]
		if m.Killed || m.ActiveRunID == "" {
			continue
		}
		if s.isSwarmRunFinished(ctx, *sw, *m, now) {
			_ = ss.ReleaseSwarmMemberTurn(ctx, sw.ID, m.Name, m.ActiveRunID)
			m.ActiveRunID = ""
			reconciledAny = true
		}
	}
	if reconciledAny {
		if latest, lerr := ss.ListSwarmPosts(ctx, sw.ID, 0, swarmSnapshotPosts); lerr == nil {
			posts = latest
		}
	}
	// Once the Swarm is marked done, never wake members or emit stalls until reopened by a follow-up.
	if sw.Done != nil {
		return
	}

	// 2. Deliver pending @mentions (doorbell) or send one silent-turn nudge.
	pendingCounts := make(map[string]int, len(members))
	for i := range members {
		m := &members[i]
		if m.Killed {
			continue
		}
		todo := swarmcore.PendingFor(*m, posts)
		pendingCounts[m.Name] = len(todo)
		if m.ActiveRunID != "" {
			continue
		}
		retryKey := sw.ID + ":" + m.Name
		s.swarmMu.Lock()
		retryUntil := s.swarmRetryAfter[retryKey]
		if !retryUntil.IsZero() && !now.Before(retryUntil) {
			delete(s.swarmRetryAfter, retryKey)
			retryUntil = time.Time{}
		}
		endedWokeSeq := s.swarmEndedTurn[retryKey]
		s.swarmMu.Unlock()
		if !retryUntil.IsZero() {
			continue
		}
		if len(todo) > 0 {
			lastSeq := todo[len(todo)-1].Seq
			runID := NewReqID()
			prevRead, prevWoke := m.LastReadSeq, m.WokeAtSeq
			claimed, cerr := ss.ClaimSwarmMemberTurn(ctx, sw.ID, m.Name, runID, lastSeq, lastSeq)
			if cerr != nil || !claimed {
				continue
			}
			m.ActiveRunID, m.LastReadSeq, m.WokeAtSeq = runID, max(m.LastReadSeq, lastSeq), lastSeq
			shown := todo
			earlier := 0
			if len(shown) > 8 {
				earlier = len(shown) - 8
				shown = shown[len(shown)-8:]
			}
			revived := !s.isHarnessAgent(ctx, sw.Atespace, m.TaskName)
			if revived {
				online, _, _ := s.hub.IsOnline(sw.Atespace, m.TaskName)
				revived = !online
			}
			prompt := swarmcore.BuildWakePrompt(*m, shown, sw.Title, earlier, revived)
			if m.Role == domain.SwarmCoordinator && sw.TeamID != "" {
				if tm := s.findTeam(ctx, sw.TeamID); tm != nil && len(tm.Roster) > 0 {
					joined := make(map[string]bool, len(members))
					for _, x := range members {
						joined[strings.ToLower(x.Name)] = true
					}
					if sec := swarmcore.FormatRosterSection(tm.Roster, joined); sec != "" {
						prompt += "\n\n" + sec
					}
				}
			}
			s.launchSwarmMemberTurn(*sw, *m, runID, prompt, revived, func() {
				s.rollbackSwarmClaim(sw.ID, m.Name, runID, lastSeq, prevRead, prevWoke)
			})
			continue
		}
		// Silent-turn nudge: worker ended its turn without posting since wokeAtSeq.
		if m.Role == "worker" && !m.Done && sw.Done == nil && m.WokeAtSeq > 0 && endedWokeSeq == m.WokeAtSeq && m.NudgedAtSeq != m.WokeAtSeq {
			posted := slices.ContainsFunc(posts, func(p domain.SwarmPost) bool {
				return p.Agent == m.Name && p.Seq > m.WokeAtSeq
			})
			if !posted {
				runID := NewReqID()
				claimed, cerr := ss.ClaimSwarmMemberTurn(ctx, sw.ID, m.Name, runID, m.LastReadSeq, 0)
				if cerr == nil && claimed {
					m.NudgedAtSeq = m.WokeAtSeq
					m.ActiveRunID = runID
					_ = ss.UpsertSwarmMember(ctx, *m)
					prompt := swarmcore.BuildNudgePrompt(*m, m.Parent)
					s.launchSwarmMemberTurn(*sw, *m, runID, prompt, false, nil)
				}
			}
		}
	}

	// 3. Stall monitor evaluation.
	states, _, _ := s.computeSwarmStates(ctx, *sw, members)
	threshold := swarmcore.StallThreshold
	if s.swarmStallThreshold > 0 {
		threshold = s.swarmStallThreshold
	}
	monIn := swarmcore.StallInput{
		States:  states,
		Pending: pendingCounts,
		Now:     now,
		Monitor: sw.Monitor,
		Done:    sw.Done != nil,
	}
	nextMon, alert := stallTickWithThreshold(monIn, threshold)
	monChanged := nextMon.Alerts != sw.Monitor.Alerts ||
		!equalTimePtr(nextMon.QuietSince, sw.Monitor.QuietSince) ||
		!equalTimePtr(nextMon.LastAlertAt, sw.Monitor.LastAlertAt)
	if monChanged {
		sw.Monitor = nextMon
		_ = ss.UpdateSwarm(ctx, *sw)
	}
	if alert && states[domain.SwarmCoordinator] != domain.SwarmMemberStateKilled {
		stallText := swarmcore.BuildStallText(members, states, posts)
		_, _ = ss.AppendSwarmPost(ctx, domain.SwarmPost{
			SwarmID: sw.ID,
			Agent:   domain.SwarmMonitor,
			Text:    stallText,
			To:      []string{domain.SwarmCoordinator},
			Kind:    "stall",
			Time:    now,
		})
		s.notifySwarmWaiters(sw.ID)
		s.kickSwarmSweep(sw.ID)
	}
}

func stallTickWithThreshold(in swarmcore.StallInput, threshold time.Duration) (domain.SwarmMonitorState, bool) {
	if threshold == swarmcore.StallThreshold || threshold <= 0 {
		return swarmcore.StallTick(in)
	}
	// Adjust QuietSince delta cleanly for custom test threshold without mutating swarmcore constants.
	if in.Monitor.QuietSince != nil && in.Now.Sub(*in.Monitor.QuietSince) >= threshold {
		shifted := in.Now.Add(-swarmcore.StallThreshold)
		in.Monitor.QuietSince = &shifted
	}
	return swarmcore.StallTick(in)
}

func equalTimePtr(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func (s *HubService) isSwarmRunFinished(ctx context.Context, sw domain.Swarm, m domain.SwarmMember, now time.Time) bool {
	if prog, ok := s.hub.GetRunProgress(m.ActiveRunID); ok && prog.Status != "" {
		return prog.Status != "running"
	}
	if s.meta == nil {
		return false
	}
	run, err := s.meta.GetRun(ctx, m.ActiveRunID)
	if err != nil {
		return false
	}
	if run == nil {
		// While an AX sandbox is waking via EnsureBridgeOnline, the run record is created once online.
		return !m.UpdatedAt.IsZero() && time.Since(m.UpdatedAt) >= swarmStartGrace
	}
	if run.Status != "running" {
		return true
	}
	// In single-replica mode, an in-process harness run missing from harnessCancels after 15s
	// was orphaned by a control-plane restart; fail & release it immediately instead of waiting 5m.
	if !strings.EqualFold(strings.TrimSpace(s.cfg.HAMode), "postgres") &&
		s.isHarnessAgent(ctx, sw.Atespace, m.TaskName) &&
		!s.isHarnessRunActive(m.ActiveRunID) &&
		time.Since(run.CreatedAt) >= 15*time.Second {
		s.failOrphanedRun(ctx, m.ActiveRunID, "控制面重启导致运行中断，已自动释放待恢复")
		return true
	}
	return s.CheckStaleRun(ctx, m.ActiveRunID)
}

func (s *HubService) rollbackSwarmClaim(swarmID, memberName, runID string, attemptedSeq, prevRead, prevWoke int) {
	ss, ok := s.swarmStore()
	if !ok {
		return
	}
	s.swarmMu.Lock()
	s.swarmRetryAfter[swarmID+":"+memberName] = s.swarmNow().Add(swarmRetryBackoff)
	s.swarmMu.Unlock()
	rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unlock := s.swarmLocks.Lock("swarm:" + swarmID)
	defer unlock()
	members, err := ss.ListSwarmMembers(rctx, swarmID)
	if err != nil {
		return
	}
	for _, m := range members {
		if m.Name == memberName {
			if m.ActiveRunID == runID {
				m.ActiveRunID = ""
			}
			if m.WokeAtSeq == attemptedSeq {
				m.LastReadSeq = prevRead
				m.WokeAtSeq = prevWoke
			}
			_ = ss.UpsertSwarmMember(rctx, m)
			break
		}
	}
}

func (s *HubService) launchSwarmMemberTurn(sw domain.Swarm, m domain.SwarmMember, runID, prompt string, _ bool, onDispatchFail func()) {
	s.goBackground(func() {
		bgCtx, cancel := s.shutdownContext()
		defer cancel()
		wakeCtx, wakeCancel := context.WithTimeout(bgCtx, 90*time.Second)
		defer wakeCancel()
		if sw.OwnerID != "" {
			wakeCtx = domain.WithAuthPrincipal(wakeCtx, domain.AuthPrincipal{
				User: domain.User{ID: sw.OwnerID, Username: sw.OwnerUsername, Role: "admin"}, AuthType: "session", TenantID: sw.Atespace,
			})
		}
		if err := s.EnsureBridgeOnline(wakeCtx, sw.Atespace, m.TaskName, m.SessionID, true, nil); err != nil {
			s.log.Warn("swarm member wake failed", "swarm_id", sw.ID, "member", m.Name, "task", m.TaskName, "error", err)
			if onDispatchFail != nil {
				onDispatchFail()
			} else if ss, ok := s.swarmStore(); ok {
				_ = ss.ReleaseSwarmMemberTurn(bgCtx, sw.ID, m.Name, runID)
			}
			return
		}
		src := domain.RunSourceCollab
		if m.Role == domain.SwarmCoordinator {
			src = domain.RunSourceTeam
		}
		traceID := s.StartRunWithOptions(wakeCtx, StartRunOptions{
			RunID:         runID,
			Atespace:      sw.Atespace,
			TaskName:      m.TaskName,
			TeamID:        sw.TeamID,
			SessionID:     m.SessionID,
			Prompt:        prompt,
			Source:        src,
			CallerType:    "swarm",
			CallerName:    sw.ID + ":" + m.Name,
			Model:         m.Model,
			ModelConfigID: m.ModelConfigID,
		})
		dl := protocol.DownlinkMessage{
			Type:        protocol.DownlinkUserMsg,
			ReqID:       runID,
			TraceID:     traceID,
			TeamID:      sw.TeamID,
			SwarmID:     sw.ID,
			SwarmMember: m.Name,
			SessionID:   m.SessionID,
			Content:     prompt,
			Model:       m.Model,
		}
		s.EnrichDownlinkForSession(wakeCtx, sw.Atespace, m.TaskName, m.SessionID, &dl)
		if err := s.DispatchAsyncRun(wakeCtx, sw.Atespace, m.TaskName, dl); err != nil {
			s.failOrphanedRun(wakeCtx, runID, err.Error())
			if onDispatchFail != nil {
				onDispatchFail()
			} else if ss, ok := s.swarmStore(); ok {
				_ = ss.ReleaseSwarmMemberTurn(bgCtx, sw.ID, m.Name, runID)
			}
		}
	})
}

func (s *HubService) cancelSwarmMemberRun(ctx context.Context, ns, taskName, runID, reason string) {
	if runID == "" {
		return
	}
	if !s.cancelHarnessRun(ctx, runID) && s.hub != nil {
		_ = s.hub.DispatchAsync(ns, taskName, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: runID})
	}
	s.failOrphanedRun(ctx, runID, reason)
}

// onSwarmRunCompleted reconciles swarm member state when a run finishes.
// Returns true if the run belonged to a Swarm (so legacy postTeamBoardForTerminalRun is skipped).
func (s *HubService) onSwarmRunCompleted(ctx context.Context, run *domain.AgentRun, status, content string, arts []protocol.ArtifactInfo, errMsg string) bool {
	if run == nil || run.ID == "" {
		return false
	}
	ss, ok := s.swarmStore()
	if !ok {
		return false
	}
	mem, err := ss.FindSwarmMemberByRun(ctx, run.ID)
	if err != nil || mem == nil {
		return false
	}
	_ = ss.ReleaseSwarmMemberTurn(ctx, mem.SwarmID, mem.Name, run.ID)
	s.swarmMu.Lock()
	if status == "completed" {
		s.swarmEndedTurn[mem.SwarmID+":"+mem.Name] = mem.WokeAtSeq
	} else {
		delete(s.swarmEndedTurn, mem.SwarmID+":"+mem.Name)
	}
	delete(s.swarmRetryAfter, mem.SwarmID+":"+mem.Name)
	s.swarmMu.Unlock()

	func() {
		unlock := s.swarmLocks.Lock("swarm:" + mem.SwarmID)
		defer unlock()

		sw, serr := ss.GetSwarm(ctx, mem.SwarmID)
		if serr != nil || sw == nil {
			return
		}
		members, _ := ss.ListSwarmMembers(ctx, sw.ID)
		posts, _ := ss.ListSwarmPosts(ctx, sw.ID, 0, swarmSnapshotPosts)

		if status != "completed" {
			target := defaultStr(mem.Parent, domain.SwarmCoordinator)
			if mem.Role == domain.SwarmCoordinator {
				target = domain.SwarmYou
			}
			_, _ = ss.AppendSwarmPost(ctx, domain.SwarmPost{
				SwarmID:    sw.ID,
				Agent:      mem.Name,
				Text:       fmt.Sprintf("@%s 执行异常（%s）: %s", target, status, defaultStr(errMsg, status)),
				To:         []string{target},
				Kind:       "error",
				RunID:      run.ID,
				DurationMs: run.DurationMs,
				Time:       s.swarmNow(),
			})
		} else if mem.Role == domain.SwarmCoordinator && sw.Done == nil {
			// If coordinator answered directly without spawning any workers and didn't post to the board,
			// auto-wrap its direct reply as a [done] summary so simple tasks complete cleanly.
			hasWorkers := slices.ContainsFunc(members, func(x domain.SwarmMember) bool { return x.Role == "worker" && !x.Killed })
			postedSinceWake := slices.ContainsFunc(posts, func(p domain.SwarmPost) bool { return p.Agent == domain.SwarmCoordinator && p.Seq > mem.WokeAtSeq })
			if !hasWorkers && !postedSinceWake && strings.TrimSpace(content) != "" {
				post, perr := ss.AppendSwarmPost(ctx, domain.SwarmPost{
					SwarmID:    sw.ID,
					Agent:      domain.SwarmCoordinator,
					Text:       "[done] " + strings.TrimSpace(content),
					To:         []string{},
					Kind:       "done",
					Artifacts:  arts,
					RunID:      run.ID,
					DurationMs: run.DurationMs,
					Time:       s.swarmNow(),
				})
				if perr == nil {
					sw.Done = &domain.SwarmDone{Seq: post.Seq, At: post.Time, Summary: clipStr(strings.TrimSpace(content), 2000)}
					_ = ss.UpdateSwarm(ctx, *sw)
					s.clearSwarmRuntimeState(sw.ID, "")
				}
			}
		}
	}()

	s.notifySwarmWaiters(mem.SwarmID)
	s.kickSwarmSweep(mem.SwarmID)
	return true
}
