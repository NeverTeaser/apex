package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

const maxTeamRosterSize = 20

func (s *HubService) sanitizeTeamRoster(ctx context.Context, ns string, allowedTemplates []string, raw []domain.TeamExpert) ([]domain.TeamExpert, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > maxTeamRosterSize {
		return nil, errInvalid("预置专家名册最多支持 %d 个角色", maxTeamRosterSize)
	}
	seen := make(map[string]bool, len(raw))
	out := make([]domain.TeamExpert, 0, len(raw))
	for _, item := range raw {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if bad := swarmcore.ValidMemberName(name); bad != "" {
			return nil, errInvalid("专家角色标识 %q 无效：%s", item.Name, bad)
		}
		if seen[name] {
			return nil, errInvalid("专家名册中存在重复角色标识 @%s", name)
		}
		seen[name] = true

		runner := strings.TrimSpace(item.Runner)
		if runner != "" {
			if !s.isKnownTemplateForAtespace(ctx, ns, runner) {
				return nil, errInvalid("专家 @%s 指定了未知的运行时模板 %q", name, runner)
			}
			if len(allowedTemplates) > 0 && !slices.Contains(allowedTemplates, runner) {
				return nil, errInvalid("专家 @%s 的运行时 %q 不在团队允许列表中", name, runner)
			}
		}

		mcID := strings.TrimSpace(item.ModelConfigID)
		modelID := strings.TrimSpace(item.Model)
		if mcID != "" {
			mc, merr := s.resolveModelConfigForTenant(ctx, ns, mcID)
			if merr != nil {
				return nil, merr
			}
			if mc != nil && modelID == "" {
				modelID = mc.ModelID
			}
		}

		var mcpBindings []domain.MCPBinding
		seenMCP := map[string]bool{}
		for _, b := range item.MCPBindings {
			id := strings.TrimSpace(b.MCPID)
			if id == "" || seenMCP[id] {
				continue
			}
			seenMCP[id] = true
			mcpBindings = append(mcpBindings, domain.MCPBinding{
				MCPID:        id,
				AllowedTools: dedupeTrimStrings(b.AllowedTools),
			})
		}

		out = append(out, domain.TeamExpert{
			Name:          name,
			Title:         clipStr(strings.TrimSpace(item.Title), 64),
			Description:   clipStr(strings.TrimSpace(item.Description), 300),
			SystemPrompt:  strings.TrimSpace(item.SystemPrompt),
			Runner:        runner,
			ModelConfigID: mcID,
			Model:         modelID,
			SkillIDs:      dedupeTrimStrings(item.SkillIDs),
			MCPBindings:   mcpBindings,
			AutoJoin:      item.AutoJoin,
		})
	}
	return out, nil
}

func findRosterExpert(team *domain.AgentTeam, name string) *domain.TeamExpert {
	if team == nil || len(team.Roster) == 0 {
		return nil
	}
	target := strings.ToLower(strings.TrimSpace(name))
	for i := range team.Roster {
		if strings.EqualFold(team.Roster[i].Name, target) {
			cp := team.Roster[i]
			return &cp
		}
	}
	return nil
}

func buildExpertSystemPrompt(e *domain.TeamExpert) string {
	if e == nil {
		return ""
	}
	var parts []string
	if e.Title != "" || e.Description != "" {
		header := fmt.Sprintf("你是预置专家 @%s", e.Name)
		if e.Title != "" {
			header += "（" + e.Title + "）"
		}
		if e.Description != "" {
			header += "。职责：" + e.Description
		}
		parts = append(parts, header)
	}
	if strings.TrimSpace(e.SystemPrompt) != "" {
		parts = append(parts, strings.TrimSpace(e.SystemPrompt))
	}
	return strings.Join(parts, "\n\n")
}
