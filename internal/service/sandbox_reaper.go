package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

const sandboxTemplateLabelKey = "apex.io/sandbox-template"

type sandboxTemplateLookup struct {
	byTask map[string]resolvedSandboxSpec
	byHash map[string]resolvedSandboxSpec
	byName map[string]resolvedSandboxSpec
}

func axTaskCreatedAt(raw map[string]any) *time.Time {
	if raw == nil {
		return nil
	}
	return parseAXTime(cmp.Or(
		mapStr(raw, "metadata", "createdAt"),
		mapStr(raw, "metadata", "createTime"),
		mapStr(raw, "metadata", "creationTimestamp"),
	))
}

func axTaskLabel(raw map[string]any, key string) string {
	if raw == nil {
		return ""
	}
	meta := mapObj(raw, "metadata")
	if meta == nil {
		return ""
	}
	switch m := meta["labels"].(type) {
	case map[string]any:
		return strings.TrimSpace(strVal(m[key]))
	case map[string]string:
		return strings.TrimSpace(m[key])
	default:
		return ""
	}
}

func (s *HubService) buildSandboxTemplateLookup(ctx context.Context, ns string) sandboxTemplateLookup {
	res := sandboxTemplateLookup{
		byTask: map[string]resolvedSandboxSpec{},
		byHash: map[string]resolvedSandboxSpec{},
		byName: map[string]resolvedSandboxSpec{},
	}
	ns = s.normalizeAtespace(ns)
	defSpec, err := s.resolveSandboxSpecFromTemplate(ctx, ns, nil, nil)
	if err == nil {
		res.byName["default"] = defSpec
		res.byHash[defSpec.Hash] = defSpec
		if members, ok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKey(ns)); ok {
			for _, m := range members {
				if name := strings.TrimSpace(m); name != "" {
					res.byTask[name] = defSpec
				}
			}
		}
	}
	if ts, ok := s.sandboxTemplateStore(); ok {
		if tpls, terr := ts.ListSandboxTemplates(ctx, ns); terr == nil {
			for i := range tpls {
				tpl := tpls[i]
				spec, serr := s.resolveSandboxSpecFromTemplate(ctx, ns, &tpl, nil)
				if serr != nil {
					continue
				}
				res.byName[spec.Name] = spec
				res.byHash[spec.Hash] = spec
				if !spec.MatchesDefault && spec.WarmPoolSize > 0 {
					if members, mok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKeyForSpec(ns, spec)); mok {
						for _, m := range members {
							if name := strings.TrimSpace(m); name != "" {
								res.byTask[name] = spec
							}
						}
					}
				}
			}
		}
	}
	return res
}

func applySandboxTemplateSpec(inst *domain.SandboxInstance, spec resolvedSandboxSpec) {
	inst.Template = cmp.Or(inst.Template, spec.Name)
	inst.Image = cmp.Or(inst.Image, spec.Image)
	inst.CPU = cmp.Or(inst.CPU, spec.CPU)
	inst.Memory = cmp.Or(inst.Memory, spec.Memory)
	inst.GatewayName = cmp.Or(inst.GatewayName, spec.Gateway)
}

func applySandboxTemplateMetadata(inst *domain.SandboxInstance, raw map[string]any, sp *domain.StorageSpace, lookup sandboxTemplateLookup) {
	if lbl := axTaskLabel(raw, sandboxTemplateLabelKey); lbl != "" {
		inst.Template = cmp.Or(inst.Template, lbl)
	}
	if spec, ok := lookup.byTask[inst.TaskName]; ok {
		applySandboxTemplateSpec(inst, spec)
	}
	if sp != nil && sp.WarmTemplateHash != "" {
		if spec, ok := lookup.byHash[sp.WarmTemplateHash]; ok {
			applySandboxTemplateSpec(inst, spec)
		}
	}
	if inst.Template != "" {
		if spec, ok := lookup.byName[inst.Template]; ok {
			applySandboxTemplateSpec(inst, spec)
		}
	}
	if inst.Template == "" && raw != nil {
		if wsName := mapStr(raw, "spec", "workspace", "name"); wsName != "" {
			var matched *resolvedSandboxSpec
			ambiguous := false
			for _, spec := range lookup.byName {
				if workspace.SystemNameForResources("platform-go-ws", spec.CPU, spec.Memory) == wsName {
					if matched != nil {
						ambiguous = true
						break
					}
					cp := spec
					matched = &cp
				}
			}
			if matched != nil && !ambiguous {
				applySandboxTemplateSpec(inst, *matched)
			}
		}
	}
}

func (s *HubService) reapIdleWarmStorageSandboxes(ctx context.Context) int {
	return s.reapIdleWarmStorageSandboxesWithPolicies(ctx, s.loadAllSandboxPolicies(ctx))
}

func (s *HubService) reapIdleWarmStorageSandboxesWithPolicies(ctx context.Context, policies map[string]domain.SandboxPolicyRecord) int {
	st, ok := s.storageSpaceStore()
	if !ok || s.ax == nil {
		return 0
	}
	minSec := defaultStorageWarmIdleSeconds
	for _, p := range policies {
		if p.StorageWarmIdleSeconds > 0 && p.StorageWarmIdleSeconds < minSec {
			minSec = p.StorageWarmIdleSeconds
		}
	}
	now := time.Now().UTC()
	listCutoff := now.Add(-time.Duration(minSec) * time.Second)
	spaces, err := st.ListIdleWarmStorageSandboxes(ctx, listCutoff, 50)
	if err != nil {
		return 0
	}
	deleted := 0
	for _, sp := range spaces {
		if sp.WarmSandboxTask == "" || s.hub.HasActiveRun(sp.Atespace, sp.WarmSandboxTask) {
			continue
		}
		_, _, warmSec := s.effectiveIdleThresholdsForTenant(policies, sp.Atespace)
		cutoff := now.Add(-time.Duration(warmSec) * time.Second)
		if sp.WarmLastUsedAt != nil && !sp.WarmLastUsedAt.Before(cutoff) {
			continue
		}
		claimed, cerr := st.ClaimIdleWarmStorageSandbox(ctx, sp.StorageID, sp.WarmSandboxTask, cutoff)
		if cerr != nil || !claimed {
			continue
		}
		s.destroyStandaloneSandbox(sp.Atespace, sp.WarmSandboxTask)
		deleted++
	}
	return deleted
}

// reapOrphanWarmPoolSandboxes destroys lingering sbw-* tasks in AX that are older than
// orphanWarmSandboxMinAge and are no longer referenced by any active warm pool, storage space,
// agent/session lease, or active execution.
func (s *HubService) reapOrphanWarmPoolSandboxes(ctx context.Context) int {
	if s.ax == nil {
		return 0
	}
	total := 0
	for _, ns := range s.allSandboxTenants(ctx) {
		if ctx.Err() != nil {
			break
		}
		total += s.reapOrphanWarmPoolSandboxesForTenant(ctx, ns)
	}
	return total
}

func (s *HubService) reapOrphanWarmPoolSandboxesForTenant(ctx context.Context, ns string) int {
	ns = s.normalizeAtespace(ns)
	resp, err := s.ax.ListTasks(ctx, ns)
	if err != nil {
		return 0
	}
	now := time.Now().UTC()
	var candidates []string
	eachAXItem(resp, "tasks", func(m map[string]any, name string) {
		if !strings.HasPrefix(name, "sbw-") || !isInternalLazySandboxTask(m) {
			return
		}
		if s.hub.HasActiveRun(ns, name) {
			return
		}
		created := axTaskCreatedAt(m)
		if created == nil || now.Sub(*created) < orphanWarmSandboxMinAge {
			return
		}
		candidates = append(candidates, name)
	})
	if len(candidates) == 0 {
		return 0
	}

	referenced := map[string]bool{}
	defMembers, ok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKey(ns))
	if !ok {
		return 0
	}
	for _, m := range defMembers {
		referenced[strings.TrimSpace(m)] = true
	}
	if ts, hasTS := s.sandboxTemplateStore(); hasTS {
		tpls, terr := ts.ListSandboxTemplates(ctx, ns)
		if terr != nil {
			return 0
		}
		for i := range tpls {
			tpl := tpls[i]
			if tpl.WarmPoolSize <= 0 {
				continue
			}
			spec, serr := s.resolveSandboxSpecFromTemplate(ctx, ns, &tpl, nil)
			if serr != nil || spec.MatchesDefault {
				continue
			}
			members, mok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKeyForSpec(ns, spec))
			if !mok {
				return 0
			}
			for _, m := range members {
				referenced[strings.TrimSpace(m)] = true
			}
		}
	}
	if bs, hasBS := s.meta.(boundStorageSandboxStore); hasBS {
		spaces, serr := bs.ListBoundStorageSandboxes(ctx, ns)
		if serr != nil {
			return 0
		}
		for _, sp := range spaces {
			if sp.WarmSandboxTask != "" {
				referenced[sp.WarmSandboxTask] = true
			}
			if sp.RecoverySandboxTask != "" {
				referenced[sp.RecoverySandboxTask] = true
			}
		}
	} else if st, hasST := s.storageSpaceStore(); hasST {
		spaces, serr := st.ListStorageSpaces(ctx, ns, "", "*", 500)
		if serr != nil {
			return 0
		}
		for _, sp := range spaces {
			if sp.WarmSandboxTask != "" {
				referenced[sp.WarmSandboxTask] = true
			}
			if sp.RecoverySandboxTask != "" {
				referenced[sp.RecoverySandboxTask] = true
			}
		}
	}
	if hs, hasHS := s.harnessStore(); hasHS {
		agents, aerr := hs.ListHarnessAgents(ctx, ns)
		if aerr != nil {
			return 0
		}
		ls, hasLS := s.lazySandboxStore()
		for _, ag := range agents {
			if ag.SandboxTaskName != "" {
				referenced[ag.SandboxTaskName] = true
			}
			if hasLS {
				leases, lerr := ls.ListSessionSandboxesForTask(ctx, ns, ag.Name)
				if lerr != nil {
					return 0
				}
				for _, l := range leases {
					if l.SandboxTaskName != "" {
						referenced[l.SandboxTaskName] = true
					}
				}
			}
		}
	}
	if as, hasAS := s.meta.(activeSandboxExecTaskStore); hasAS {
		tasks, eerr := as.ListActiveSandboxExecutionTasks(ctx, ns)
		if eerr != nil {
			return 0
		}
		for _, taskName := range tasks {
			if taskName != "" {
				referenced[taskName] = true
			}
		}
	} else if es, hasES := s.sandboxExecutionStore(); hasES {
		execs, eerr := es.ListSandboxExecutions(ctx, ns, "", "*", 200)
		if eerr != nil {
			return 0
		}
		for _, ex := range execs {
			if ex.SandboxTask != "" && (ex.Status == domain.SandboxExecQueued || ex.Status == domain.SandboxExecRunning) {
				referenced[ex.SandboxTask] = true
			}
		}
	}

	deleted := 0
	for _, name := range candidates {
		if referenced[name] || s.hub.HasActiveRun(ns, name) {
			continue
		}
		s.destroyStandaloneSandbox(ns, name)
		deleted++
	}
	return deleted
}
