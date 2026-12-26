package swarmcore

import (
	"fmt"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

func clipLine(s string, maxRunes int) string {
	one := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	r := []rune(one)
	if len(r) <= maxRunes {
		return one
	}
	return string(r[:max(1, maxRunes-1)]) + "…"
}

func FormatPostLine(p domain.SwarmPost, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 4000
	}
	to := ""
	if p.All {
		to = " → @all"
	} else if len(p.To) > 0 {
		parts := make([]string, len(p.To))
		for i, t := range p.To {
			parts[i] = "@" + t
		}
		to = " → " + strings.Join(parts, " ")
	}
	ch := ""
	if p.Channel != "" && p.Channel != domain.SwarmMainChannel {
		ch = " [#" + p.Channel + "]"
	}
	body := p.Text
	if r := []rune(body); len(r) > maxRunes {
		body = string(r[:max(1, maxRunes-1)]) + "…"
	}
	artNote := ""
	if len(p.Artifacts) > 0 {
		keys := make([]string, 0, len(p.Artifacts))
		for _, a := range p.Artifacts {
			if a.Key != "" {
				keys = append(keys, a.Key)
			}
		}
		if len(keys) > 0 {
			artNote = " [artifacts: " + strings.Join(keys, ", ") + "]"
		}
	}
	return fmt.Sprintf("#%d %s%s%s: %s%s", p.Seq, p.Agent, to, ch, body, artNote)
}

func BuildWakePrompt(m domain.SwarmMember, posts []domain.SwarmPost, title string, earlierCount int, revived bool) string {
	lines := make([]string, len(posts))
	for i, p := range posts {
		lines[i] = FormatPostLine(p, 3000)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[swarm %q] New on the board for @%s:\n\n%s", clipLine(title, 60), m.Name, strings.Join(lines, "\n\n"))
	if earlierCount > 0 {
		fmt.Fprintf(&b, "\n\n(%d earlier posts for you; call swarm_read with since=%d to inspect them.)", earlierCount, posts[0].Seq-1)
	}
	if revived {
		b.WriteString("\n\nYour runtime resumed after pausing; call swarm_read(since=0) if you need full context.")
	}
	b.WriteString("\n\nRespond via swarm_post with @<name> to wake the next actor, or call swarm_read to inspect full board history. End your turn once done so you park cleanly.")
	return b.String()
}

func BuildNudgePrompt(m domain.SwarmMember, parent string) string {
	if parent == "" {
		parent = domain.SwarmCoordinator
	}
	return fmt.Sprintf(
		"[swarm] @%s, your previous turn ended without posting to the board, so nobody knows your outcome. "+
			"Call swarm_post now: use \"@%s [done] <what you did, artifacts/files, remaining issues>\" if your piece is finished, "+
			"or \"@%s <question/blocker>\" if you need input.",
		m.Name, parent, parent,
	)
}

func BuildStallText(members []domain.SwarmMember, states map[string]string, posts []domain.SwarmPost) string {
	var waiting, open []string
	for _, m := range members {
		if m.Name == domain.SwarmCoordinator || m.Killed {
			continue
		}
		st := states[m.Name]
		switch st {
		case domain.SwarmMemberStateBlocked:
			waiting = append(waiting, m.Name+" (waiting on user)")
		case domain.SwarmMemberStateWaiting:
			waiting = append(waiting, m.Name)
		}
		if m.Role == "worker" && !m.Done {
			open = append(open, m.Name)
		}
	}
	recentStart := max(0, len(posts)-3)
	recent := make([]string, 0, len(posts)-recentStart)
	for _, p := range posts[recentStart:] {
		recent = append(recent, fmt.Sprintf("#%d", p.Seq))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "@%s [stall] Nobody has worked for %d minutes. ", domain.SwarmCoordinator, int(StallThreshold.Minutes()))
	if len(waiting) > 0 {
		fmt.Fprintf(&b, "Waiting: %s. ", strings.Join(waiting, ", "))
	}
	if len(open) > 0 {
		fmt.Fprintf(&b, "Not done yet: %s. ", strings.Join(open, ", "))
	}
	if len(recent) > 0 {
		fmt.Fprintf(&b, "Last posts: %s. ", strings.Join(recent, " "))
	}
	b.WriteString(`Ping whoever should act next, or post "[done] <summary>" if the job is finished.`)
	return b.String()
}

func FormatRosterSection(roster []domain.TeamExpert, joined map[string]bool) string {
	if len(roster) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("团队预置专家名册（调用 swarm_add(name=\"<标识>\", brief=\"...\") 即可按名册自动继承该专家的专属提示词、运行时、模型、Skills 与 MCP）：\n")
	for _, e := range roster {
		if joined != nil && joined[strings.ToLower(e.Name)] {
			continue
		}
		var meta []string
		if e.Title != "" {
			meta = append(meta, e.Title)
		}
		if e.Runner != "" {
			meta = append(meta, "runtime="+e.Runner)
		}
		if e.Model != "" {
			meta = append(meta, "model="+e.Model)
		}
		if len(e.SkillIDs) > 0 {
			meta = append(meta, fmt.Sprintf("%d skills", len(e.SkillIDs)))
		}
		if len(e.MCPBindings) > 0 {
			meta = append(meta, fmt.Sprintf("%d MCP", len(e.MCPBindings)))
		}
		if e.AutoJoin {
			meta = append(meta, "默认优先参与")
		}
		line := "- @" + e.Name
		if len(meta) > 0 {
			line += " (" + strings.Join(meta, ", ") + ")"
		}
		if e.Description != "" {
			line += "：" + clipLine(e.Description, 140)
		}
		b.WriteString(line + "\n")
	}
	res := strings.TrimSpace(b.String())
	if !strings.Contains(res, "\n") {
		return ""
	}
	return res
}

func BuildCoordinatorSystemPrompt(teamName, teamID string, roster ...[]domain.TeamExpert) string {
	rosterBlock := ""
	if len(roster) > 0 && len(roster[0]) > 0 {
		if sec := FormatRosterSection(roster[0], nil); sec != "" {
			rosterBlock = "\n\n" + sec + "\n优先按需召唤名册中的预置专家（尤其标有「默认优先参与」的角色）；若任务需要名册之外的临时角色，也可继续动态调用 swarm_add 创建。"
		}
	}
	return fmt.Sprintf(`你是协作团队「%s」(team_id=%s) 的协调者（@coordinator）。

工作原则（多智能体协作模式）：
1. 简单、单步可答的问题可以直接回答并调用 swarm_post 发布 "[done] <结论>"；
2. 复杂或可并行拆分的任务，不要自己包揽执行，拆分为不冲突的子任务交给 Worker：
   - 优先查看团队预置专家名册，或用 hub_list_agents 查看可用运行时模板（如 builtin-react/omp/pi/acp）及模型；
   - 用 swarm_title 设置简洁标题，用 swarm_add 一次添加所有初始 Worker（给足上下文、职责边界、禁止触碰的范围与验收标准；同类分片可用 n 或 tasks）；
   - 用 swarm_plan 写入目标（goal）、成员任务（tasks）与工作线程（threads），便于用户在协作面板跟踪进度；
   - 添加完 Worker 后简短告知用户协作已启动，立即结束本轮回合进入待命（waiting）。
3. 门铃驱动循环：
   - 结束回合即可休眠，切勿死循环调用 swarm_read 或 swarm_wait 轮询；
   - 成员通过 @coordinator 唤醒你，你评审结果、引用 #seq 给出反馈、派发下一步或 @其他成员衔接，然后再次结束回合；
   - 只有真正需要人类决策时才在消息中 @you。
4. 收尾验收：所有子任务验收通过后，调用 swarm_post 发送无前置 @ 的 "[done] <最终结构化汇总与产物路径>" 结束协作。%s`, teamName, teamID, rosterBlock)
}

func BuildWorkerPrompt(swarmTitle string, members []domain.SwarmMember, m domain.SwarmMember, briefSeq int, brief, adder string) string {
	if adder == "" {
		adder = domain.SwarmCoordinator
	}
	var others []string
	for _, x := range members {
		if !x.Killed && x.Name != m.Name {
			others = append(others, "@"+x.Name)
		}
	}
	peerStr := "@" + adder
	if len(others) > 0 {
		peerStr = strings.Join(others, " ")
	}
	return fmt.Sprintf(`You are @%s, a worker member of swarm %q. @%s added you. Active board members: %s.

Your brief (#%d, from @%s) — this is everything you receive, read it carefully:

%s

Swarm operating rules:
- Perform your assigned work directly with your own tools. Use the board only for concise coordination.
- Use swarm_post("@<name> <text>") to write to the board: @name wakes that member (or numbered group), @all wakes everyone (use sparingly for shared contracts/decisions), @#channel wakes channel subscribers, @you asks the user. Reference earlier posts with #<seq>.
- When your piece is done, call swarm_post with "@%s [done] <concise summary of what you did, files/artifacts produced, and any open items>", then end your turn.
- Ending your turn parks you cleanly; any post mentioning @%s will wake you automatically. Never busy-loop on swarm_read waiting for replies.
- Use hub_fetch_artifact to inspect artifacts shared by other members instead of rewriting them.
- If your task splits cleanly into independent sub-pieces, you may add helpers with swarm_add (they report back to @%s, and you integrate their work and report upward).`,
		m.Name, swarmTitle, adder, peerStr, briefSeq, adder, brief, adder, m.Name, m.Name,
	)
}
