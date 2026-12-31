package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/gateway"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

type workspaceCreateOpts struct {
	Atespace, Name, GatewayName, Image, Runner, CPULimit, MemoryLimit, AgentsMD string
	GitRepos                                                                    []domain.WorkspaceGitRepo
	SetupCommands                                                               []string
	ExtraFiles                                                                  []domain.TemplateFile
}

func (s *HubService) ListWorkspaces(ctx context.Context, atespace string) (map[string]any, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (map[string]any, error) {
		axResp, err := wrapUp(s.ax.ListWorkspaces(ctx, ns))
		if err != nil {
			return nil, err
		} else if s.meta == nil {
			var filtered []any
			eachAXItem(axResp, "workspaces", func(m map[string]any, name string) { appendIf(&filtered, !workspace.IsSystemName(name), any(m)) })
			return map[string]any{"workspaces": nonNil(filtered)}, nil
		}
		axByName := map[string]map[string]any{}
		eachAXItem(axResp, "workspaces", func(m map[string]any, name string) {
			if name != "" {
				axByName[name] = m
			}
		})
		records, err := wrapUp(s.meta.ListUserWorkspaces(ctx, ns))
		if err != nil {
			return nil, err
		}
		visible := make([]any, 0, len(records))
		for _, rec := range records {
			item := axByName[rec.Name]
			if item == nil {
				item = axResource("Workspace", rec.Atespace, rec.Name, map[string]any{"profile": axProfile(rec.Image, rec.CPULimit, rec.MemoryLimit), "setup": map[string]any{"gateway": map[string]any{"name": rec.GatewayName}, "git": workspace.GitMaps(rec.GitRepos), "commands": rec.SetupCommands, "files": workspace.FileMaps(rec.Files)}})
				mapObj(item, "metadata")["createTime"] = rec.CreatedAt.Format(time.RFC3339)
				item["status"], item["upload_bundles"] = map[string]any{"phase": "Pending"}, rec.UploadBundles
			} else {
				mapSetIf(item, "upload_bundles", len(rec.UploadBundles) > 0, rec.UploadBundles)
			}
			item["description"], item["base_runner"], item["agents_md"], item["user_git_repos"], item["user_setup_commands"], item["startup_script"], item["env_profile_ids"], item["mounts"], item["user_files"], item["owner_id"], item["owner_username"] = rec.Description, rec.BaseRunner, rec.AgentsMD, rec.GitRepos, rec.SetupCommands, rec.StartupScript, rec.EnvProfileIDs, rec.Mounts, rec.Files, rec.OwnerID, rec.OwnerUsername
			visible = append(visible, item)
		}
		return map[string]any{"workspaces": visible}, nil
	})
}

func (s *HubService) CreateWorkspace(ctx context.Context, req domain.CreateWorkspaceRequest) (map[string]any, error) {
	name, gwName, baseRunner, explicitImg := strings.TrimSpace(req.Name), strings.TrimSpace(req.GatewayName), strings.TrimSpace(req.BaseRunner), strings.TrimSpace(req.Image)
	if err := firstErr(
		invalidIf(name == "" || gwName == "", "name and gateway_name are required"),
		invalidIf(!taskNameRegexp.MatchString(name), "Workspace 名称仅允许小写字母、数字和连字符"),
		invalidIf(workspace.IsSystemName(name), "%q 为系统内置保留工作区名，请使用其他名称", name),
	); err != nil {
		return nil, err
	}
	return withTenant(ctx, s, req.Atespace, "developer", false, func(atespace string) (map[string]any, error) {
		if explicitImg != "" {
			resolved, err := s.resolveImageRef(ctx, explicitImg)
			if err != nil {
				return nil, err
			}
			explicitImg = resolved
		}
		if gwName == s.DefaultGatewayName() {
			s.ensureTenantDefaultGateway(ctx, atespace)
		}
		image := s.runnerImage(baseRunner, explicitImg)
		cleanFiles, err := workspace.CleanPresetFiles(req.Files, true)
		if err != nil {
			return nil, err
		}
		var cleanGit, setupGit []domain.WorkspaceGitRepo
		var postCloneCmds, bundleCmds []string
		for i, g := range req.GitRepos {
			repo := normalizeGitRepoURL(g.Repo)
			if repo == "" {
				continue
			}
			base := strings.TrimSuffix(path.Base(strings.TrimRight(repo, "/")), ".git")
			gName, gitDir, isPlainHTTP, gitHost, gitSecretName := defaultStr(g.Name, pick(base == "" || base == "." || base == "/", fmt.Sprintf("repo-%d", i+1), base)), strings.TrimLeft(strings.TrimSpace(g.Dir), "/"), strings.HasPrefix(strings.ToLower(repo), "http://"), gateway.NormalizeHostname(repo), ""
			if tok := strings.TrimSpace(g.Token); tok != "" {
				if gitHost == "" {
					return nil, errInvalid("无法从仓库地址 %q 解析域名", repo)
				}
				gitSecretName = gateway.GitHostSecretName(atespace, gwName, gitHost)
				if err := s.putScopedSecret(ctx, atespace, gitSecretName, "git-auth", base64.StdEncoding.EncodeToString([]byte(defaultStr(g.Username, pick(gitHost == "github.com", "x-access-token", "oauth2"))+":"+tok))); err != nil {
					return nil, err
				} else if !isPlainHTTP {
					s.ensureTenantCredentialPolicy(ctx, atespace)
					if err := s.upsertGatewayAuthRule(ctx, atespace, gwName, gitHost, "Authorization", "Basic ", gitSecretName, "git-auth", false); err != nil {
						return nil, err
					}
				}
			} else if isPlainHTTP && gitHost != "" && s.secrets != nil {
				// INV-17c: Only reuse tenant-scoped Git secret for this tenant.
				if cand := gateway.GitHostSecretName(atespace, gwName, gitHost); func() bool {
					v, e := s.secrets.GetCredentialSecret(ctx, "default", cand, "git-auth")
					return e == nil && v != ""
				}() {
					gitSecretName = cand
				}
			}
			setupEntry := domain.WorkspaceGitRepo{Name: gName, Repo: repo, Dir: gitDir, Ref: strings.TrimSpace(g.Ref), Depth: max(1, g.Depth), Username: strings.TrimSpace(g.Username)}
			cleanGit = append(cleanGit, setupEntry)
			if isPlainHTTP && gitSecretName != "" {
				if u, uerr := url.Parse(repo); uerr == nil && u.Host != "" {
					setupEntry.Repo = fmt.Sprintf("%s/internal/git-proxy/%s/%s/%s/%s", s.cfg.BridgeBaseURL(), s.GitProxySignature(gitSecretName, u.Host), url.PathEscape(gitSecretName), url.PathEscape(u.Host), strings.TrimPrefix(u.Path, "/"))
					postCloneCmds = append(postCloneCmds, fmt.Sprintf("git -C '/workspace/%s' remote set-url origin '%s' 2>/dev/null || true", defaultStr(gitDir, gName), strings.ReplaceAll(repo, "'", "'\"'\"'")))
				}
			}
			setupGit = append(setupGit, setupEntry)
		}
		var cleanBundles []domain.WorkspaceUploadBundle
		for _, b := range req.UploadBundles {
			if bid := strings.TrimSpace(b.BundleID); bid != "" {
				storedDir, dest, derr := ResolveBundleTargetDir(b.TargetDir)
				if err := firstErr(invalidIf(!bundleIDRegexp.MatchString(bid), "非法上传包 ID %q", bid), invalidIf(derr != nil, "非法目标路径 %q: %v", b.TargetDir, derr)); err != nil {
					return nil, err
				}
				cleanBundles = append(cleanBundles, domain.WorkspaceUploadBundle{BundleID: bid, TargetDir: storedDir, FileCount: b.FileCount, TotalBytes: b.TotalBytes, SampleFiles: b.SampleFiles})
				dlURL := fmt.Sprintf("%s/internal/ws-bundles/%s/%s", s.cfg.BridgeBaseURL(), s.WorkspaceBundleSignature(bid), bid)
				bundleCmds = append(bundleCmds, fmt.Sprintf("mkdir -p '%s' && python3 -c \"import io, tarfile, urllib.request; raw = urllib.request.urlopen('%s').read(); tf = tarfile.open(fileobj=io.BytesIO(raw), mode='r:gz'); tf.extractall('%s')\"", dest, dlURL, dest))
			}
		}
		cleanCmds, cpuLimit, memLimit := append(append(slices.Clone(postCloneCmds), bundleCmds...), trimNonEmptyStrings(req.SetupCommands)...), defaultStr(req.CPULimit, s.defaultTaskCPU()), defaultStr(req.MemoryLimit, s.defaultTaskMemory())
		exRec, _ := s.findUserWorkspaceRecord(ctx, atespace, name)
		prevRec := ptrOr(exRec, domain.UserWorkspaceRecord{})
		ownerID, ownerUsername := preserveOwner(ctx, prevRec.OwnerID, prevRec.OwnerUsername)
		if ex, gerr := s.ax.GetWorkspace(ctx, atespace, name); gerr == nil && ex != nil {
			phase, lastErr := strings.ToLower(fmt.Sprint(mapObj(ex, "status")["phase"])), strings.TrimSpace(fmt.Sprint(mapObj(ex, "status")["lastSetupError"]))
			isOrphan := s.meta != nil && exRec == nil
			if req.Overwrite || isOrphan || strings.Contains(phase, "fail") || (lastErr != "" && lastErr != "<nil>") {
				if derr := s.ax.DeleteWorkspace(ctx, atespace, name); derr != nil && !isNotFoundError(derr) {
					return nil, wrapWorkspaceAXErr(derr)
				}
			}
		}
		resp, err := s.createWorkspaceInternal(ctx, workspaceCreateOpts{Atespace: atespace, Name: name, GatewayName: gwName, Image: image, Runner: baseRunner, CPULimit: cpuLimit, MemoryLimit: memLimit, AgentsMD: req.AgentsMD, GitRepos: setupGit, SetupCommands: cleanCmds, ExtraFiles: cleanFiles})
		if err != nil {
			if !isAlreadyExists(err) {
				cleanCtx, cancelClean := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				_ = s.ax.DeleteWorkspace(cleanCtx, atespace, name)
				cancelClean()
			}
			return nil, wrapWorkspaceAXErr(err)
		}
		cleanMounts, merr := normalizeWorkspaceMounts(req.Mounts)
		if merr != nil {
			return nil, merr
		}
		if s.meta != nil {
			_ = s.meta.UpsertUserWorkspace(ctx, domain.UserWorkspaceRecord{Atespace: atespace, Name: name, Description: strings.TrimSpace(req.Description), GatewayName: gwName, BaseRunner: baseRunner, Image: image, CPULimit: cpuLimit, MemoryLimit: memLimit, AgentsMD: req.AgentsMD, GitRepos: cleanGit, UploadBundles: cleanBundles, SetupCommands: req.SetupCommands, StartupScript: strings.TrimSpace(req.StartupScript), EnvProfileIDs: dedupeTrimStrings(req.EnvProfileIDs), Mounts: cleanMounts, Files: cleanFiles, OwnerID: ownerID, OwnerUsername: ownerUsername, CreatedAt: time.Now().UTC()})
		}
		return resp, nil
	})
}

func (s *HubService) DeleteWorkspace(ctx context.Context, atespace, name string) error {
	ns, err := s.tenantScope(ctx, atespace, "developer", false)
	if err != nil {
		return err
	}
	if err = s.ax.DeleteWorkspace(ctx, ns, name); err != nil && !isNotFoundError(err) {
		return wrapWorkspaceAXErr(err)
	}
	if s.meta != nil {
		if merr := s.meta.DeleteUserWorkspace(ctx, ns, name); merr != nil {
			return errUp(merr)
		}
	}
	return nil
}

func wrapWorkspaceAXErr(err error) error {
	if err == nil {
		return nil
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "already exists") || strings.Contains(low, "failedprecondition") || strings.Contains(low, "in use") || strings.Contains(low, "referenced") {
		return errWrap(domain.ErrConflict, "%v", err)
	}
	return errUp(err)
}

// normalizeGitRepoURL appends ".git" to HTTP(S) repository URLs that omit it so Git servers
// behind reverse proxies (e.g. GitLab) do not 301-redirect HTTPS clones to plain HTTP and drop auth headers.
func normalizeGitRepoURL(raw string) string {
	repo := strings.TrimSpace(raw)
	if repo == "" {
		return ""
	}
	u, err := url.Parse(repo)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return repo
	}
	trimmedPath := strings.TrimRight(u.Path, "/")
	if trimmedPath == "" || strings.HasSuffix(strings.ToLower(trimmedPath), ".git") {
		return repo
	}
	u.Path = trimmedPath + ".git"
	return u.String()
}

func isWorkspaceFailed(phase string) bool {
	low := strings.ToLower(strings.TrimSpace(phase))
	return strings.Contains(low, "fail") || strings.Contains(low, "error")
}

func isWorkspacePreparing(ws map[string]any, phase string) bool {
	low := strings.ToLower(strings.TrimSpace(phase))
	if low == "" {
		_, hasStatus := ws["status"]
		return hasStatus
	}
	return strings.Contains(low, "prepar") || strings.Contains(low, "pending") || strings.Contains(low, "creating") || strings.Contains(low, "init")
}

func isWorkspaceStillPreparingErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "still preparing")
}

func (s *HubService) waitWorkspaceReady(ctx context.Context, atespace, wsName string) error {
	deadline := time.Now().Add(3 * time.Minute)
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()
	for {
		existing, err := s.ax.GetWorkspace(ctx, atespace, wsName)
		if err != nil {
			return err
		}
		phase := mapStr(existing, "status", "phase")
		if isWorkspaceFailed(phase) {
			lastErr := strings.TrimSpace(mapStr(existing, "status", "lastSetupError"))
			return errUp(fmt.Errorf("工作区 %s 初始化失败: %s", wsName, defaultStr(lastErr, phase)))
		}
		if !isWorkspacePreparing(existing, phase) {
			return nil
		}
		if time.Now().After(deadline) {
			return errUnavail("工作区 %s 初始化超时，请稍后重试", wsName)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (s *HubService) ensureSystemWorkspaceForRunner(ctx context.Context, atespace, wsName, gatewayName, image, runner, cpuLimit, memLimit string, extraFiles []domain.TemplateFile) (string, error) {
	if existing, err := s.ax.GetWorkspace(ctx, atespace, wsName); err == nil {
		phase := mapStr(existing, "status", "phase")
		if !isWorkspaceFailed(phase) {
			existingImg := strings.TrimSpace(mapStr(existing, "spec", "profile", "image"))
			wantImg := strings.TrimSpace(image)
			if existingImg == "" || wantImg == "" || existingImg == wantImg {
				if isWorkspacePreparing(existing, phase) {
					if werr := s.waitWorkspaceReady(ctx, atespace, wsName); werr != nil {
						if isNotFoundError(werr) {
							goto createFresh
						}
						return "", werr
					}
				}
				return wsName, nil
			}
			versioned := workspace.VersionedSystemName(wsName, wantImg)
			if err := s.ensureWorkspaceForRunner(ctx, atespace, versioned, gatewayName, wantImg, runner, cpuLimit, memLimit, extraFiles); err != nil {
				return "", err
			}
			return versioned, nil
		}
		_ = s.ax.DeleteWorkspace(ctx, atespace, wsName)
	}
createFresh:
	created, err := s.createWorkspaceInternal(ctx, workspaceCreateOpts{Atespace: atespace, Name: wsName, GatewayName: gatewayName, Image: image, Runner: runner, CPULimit: cpuLimit, MemoryLimit: memLimit, ExtraFiles: extraFiles})
	if err != nil {
		if !isAlreadyExists(err) {
			return "", err
		}
		if werr := s.waitWorkspaceReady(ctx, atespace, wsName); werr != nil {
			return "", werr
		}
		return wsName, nil
	}
	if isWorkspacePreparing(created, mapStr(created, "status", "phase")) {
		if werr := s.waitWorkspaceReady(ctx, atespace, wsName); werr != nil {
			return "", werr
		}
	}
	return wsName, nil
}

func (s *HubService) ensureWorkspaceForRunner(ctx context.Context, atespace, wsName, gatewayName, image, runner, cpuLimit, memLimit string, extraFiles []domain.TemplateFile) error {
	_, err := s.ensureSystemWorkspaceForRunner(ctx, atespace, wsName, gatewayName, image, runner, cpuLimit, memLimit, extraFiles)
	return err
}

func (s *HubService) createWorkspaceInternal(ctx context.Context, opts workspaceCreateOpts) (map[string]any, error) {
	agentsMD := defaultStr(opts.AgentsMD, "# AX Agent Hub Workspace\n\n1. You are running inside an isolated AX gVisor sandbox at /workspace.\n2. Save any final deliverable files (reports, scripts, charts, exports) into `/workspace/outputs/` — they are automatically persisted to MinIO for permanent download.\n3. Keep responses concise and well-structured.\n")
	cmds := []string{fmt.Sprintf("mkdir -p /workspace/outputs /workspace/.state /tmp/.ax-bridge && if [ ! -x /usr/local/bin/agent-bridge ]; then %s; fi", workspace.ShellDownloadCmd(s.cfg.BridgeBaseURL()+"/downloads/agent-bridge", "/tmp/.ax-bridge/agent-bridge"))}
	appendIf(&cmds, opts.Runner == "omp" && opts.Image == s.cfg.DefaultImage, fmt.Sprintf("if [ ! -x /usr/local/bin/omp ]; then %s; fi", workspace.ShellDownloadCmd(s.cfg.BridgeBaseURL()+"/downloads/omp", "/workspace/.ax/bin/omp")))
	setup := map[string]any{"gateway": map[string]any{"name": opts.GatewayName}, "files": workspace.FileMaps(opts.ExtraFiles, map[string]any{"path": "AGENTS.md", "content": agentsMD}), "commands": append(cmds, opts.SetupCommands...)}
	mapSetIf(setup, "git", len(opts.GitRepos) > 0, workspace.GitMaps(opts.GitRepos))
	return s.ax.CreateWorkspace(ctx, axResource("Workspace", opts.Atespace, opts.Name, map[string]any{"profile": axProfile(opts.Image, defaultStr(opts.CPULimit, s.defaultTaskCPU()), defaultStr(opts.MemoryLimit, s.defaultTaskMemory())), "setup": setup}))
}
