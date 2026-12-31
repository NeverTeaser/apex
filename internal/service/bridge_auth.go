package service

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/subtle"
	"encoding/base64"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	BridgeTokenKindSandbox = "sb"
	BridgeTokenKindAgent   = "ag"
	BridgeTokenKindMCP     = "mcp"
	bridgeTokenVersion     = "sbv1"
)

// BridgeAuthClaims represents the verified identity carried by an X-Bridge-Token header.
type BridgeAuthClaims struct {
	Global   bool
	Kind     string
	Atespace string
	TaskName string
}

func (s *HubService) scopedBridgeToken(kind, atespace, taskName string) string {
	if strings.TrimSpace(s.cfg.BridgeToken) == "" {
		return ""
	}
	ns := s.normalizeAtespace(atespace)
	task := strings.TrimSpace(taskName)
	if task == "" {
		return ""
	}
	sig := hmacHex32(s.controlPlaneSigningKey("bridge-scoped-token"), strings.Join([]string{bridgeTokenVersion, kind, ns, task}, "|"))
	return strings.Join([]string{
		bridgeTokenVersion,
		kind,
		base64.RawURLEncoding.EncodeToString([]byte(ns)),
		base64.RawURLEncoding.EncodeToString([]byte(task)),
		sig,
	}, ".")
}

// ScopedSandboxBridgeToken mints a bridge token restricted to a single tool-exec sandbox.
func (s *HubService) ScopedSandboxBridgeToken(atespace, sbTask string) string {
	return s.scopedBridgeToken(BridgeTokenKindSandbox, atespace, sbTask)
}

// ScopedAgentBridgeToken mints a bridge token restricted to a single persistent AX agent task.
func (s *HubService) ScopedAgentBridgeToken(atespace, taskName string) string {
	return s.scopedBridgeToken(BridgeTokenKindAgent, atespace, taskName)
}

// ScopedMCPBridgeToken mints a bridge token restricted to a single control-plane MCP proxy server.
func (s *HubService) ScopedMCPBridgeToken(atespace, mcpID string) string {
	return s.scopedBridgeToken(BridgeTokenKindMCP, atespace, mcpID)
}

// NormalizeAtespace exposes canonical tenant namespace normalization for transport handlers.
func (s *HubService) NormalizeAtespace(atespace string) string {
	return s.normalizeAtespace(atespace)
}

// ParseBridgeToken verifies either a scoped sbv1 token or the legacy global BridgeToken.
func (s *HubService) ParseBridgeToken(raw string) (BridgeAuthClaims, bool) {
	global := s.cfg.BridgeToken
	if global == "" {
		return BridgeAuthClaims{Global: true}, true
	}
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return BridgeAuthClaims{}, false
	}
	if strings.HasPrefix(tok, bridgeTokenVersion+".") {
		parts := strings.Split(tok, ".")
		if len(parts) != 5 {
			return BridgeAuthClaims{}, false
		}
		kind := parts[1]
		if kind != BridgeTokenKindSandbox && kind != BridgeTokenKindAgent && kind != BridgeTokenKindMCP {
			return BridgeAuthClaims{}, false
		}
		nsRaw, err1 := base64.RawURLEncoding.DecodeString(parts[2])
		taskRaw, err2 := base64.RawURLEncoding.DecodeString(parts[3])
		if err1 != nil || err2 != nil {
			return BridgeAuthClaims{}, false
		}
		ns, task := strings.TrimSpace(string(nsRaw)), strings.TrimSpace(string(taskRaw))
		if ns == "" || task == "" || parts[4] == "" {
			return BridgeAuthClaims{}, false
		}
		want := hmacHex32(s.controlPlaneSigningKey("bridge-scoped-token"), strings.Join([]string{bridgeTokenVersion, kind, ns, task}, "|"))
		if !hmac.Equal([]byte(want), []byte(parts[4])) {
			return BridgeAuthClaims{}, false
		}
		return BridgeAuthClaims{Kind: kind, Atespace: ns, TaskName: task}, true
	}
	if subtle.ConstantTimeCompare([]byte(tok), []byte(global)) == 1 {
		return BridgeAuthClaims{Global: true}, true
	}
	return BridgeAuthClaims{}, false
}

func (s *HubService) sandboxArtifactUploadSig(ns, task, reqID, prefix, exp string) string {
	return hmacHex32(s.controlPlaneSigningKey("sandbox-artifact-upload"), strings.Join([]string{"art-up", ns, task, reqID, prefix, exp}, "|"))
}

// SignSandboxArtifactUpload signs an artifact upload prefix for a single standalone sandbox execution.
func (s *HubService) SignSandboxArtifactUpload(ns, task, reqID, prefix string, ttl time.Duration) (exp, sig string) {
	ns = s.normalizeAtespace(ns)
	cleanPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	exp = strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 15*time.Minute)).Unix(), 10)
	sig = s.sandboxArtifactUploadSig(ns, strings.TrimSpace(task), strings.TrimSpace(reqID), cleanPrefix, exp)
	return exp, sig
}

// VerifySandboxArtifactUpload validates that filename falls under the signed prefix for this execution.
func (s *HubService) VerifySandboxArtifactUpload(ns, task, reqID, filename, expRaw, sig string) bool {
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return false
	}
	cleanFn := strings.TrimLeft(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/")), "/")
	parts := strings.SplitN(cleanFn, "/", 3)
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return false
	}
	cleanReqID := strings.TrimSpace(reqID)
	if cleanReqID == "" || parts[1] != cleanReqID {
		return false
	}
	prefix := parts[0] + "/" + parts[1]
	want := s.sandboxArtifactUploadSig(s.normalizeAtespace(ns), strings.TrimSpace(task), cleanReqID, prefix, strings.TrimSpace(expRaw))
	return hmac.Equal([]byte(want), []byte(strings.TrimSpace(sig)))
}

// SandboxInputBelongsToTenant checks whether a _sandbox_inputs object key is scoped to atespace.
func (s *HubService) SandboxInputBelongsToTenant(objKey, atespace string) bool {
	clean := strings.TrimLeft(strings.TrimSpace(objKey), "/")
	wantPrefix := sandboxInputPrefix + sandboxTenantStorageSlug(s.normalizeAtespace(atespace)) + "/"
	return strings.HasPrefix(clean, wantPrefix)
}

func (s *HubService) isSandboxBoundToAgent(ctx context.Context, ns, sbTask, agentName string) bool {
	ns = s.normalizeAtespace(ns)
	if sbTask == "" || agentName == "" {
		return false
	}
	ls, hasLS := s.lazySandboxStore()
	if !hasLS {
		return false
	}
	if ha, err := ls.GetHarnessAgent(ctx, ns, agentName); err == nil && ha != nil && ha.SandboxTaskName == sbTask {
		return true
	}
	if leases, err := ls.ListSessionSandboxesForTask(ctx, ns, agentName); err == nil {
		for _, l := range leases {
			if l.SandboxTaskName == sbTask {
				return true
			}
		}
	}
	return false
}

func (s *HubService) isSandboxBoundToAnyAgent(ctx context.Context, ns, sbTask string) bool {
	ns = s.normalizeAtespace(ns)
	if sbTask == "" {
		return false
	}
	hs, hasHS := s.harnessStore()
	ls, hasLS := s.lazySandboxStore()
	if !hasHS || !hasLS {
		return false
	}
	agents, err := hs.ListHarnessAgents(ctx, ns)
	if err != nil {
		return false
	}
	for _, ag := range agents {
		if ag.SandboxTaskName == sbTask {
			return true
		}
		if leases, lerr := ls.ListSessionSandboxesForTask(ctx, ns, ag.Name); lerr == nil {
			for _, l := range leases {
				if l.SandboxTaskName == sbTask {
					return true
				}
			}
		}
	}
	return false
}

// AuthorizeBridgeArtifactDownload enforces tenant and sandbox scope on GET /internal/bridge/artifact.
func (s *HubService) AuthorizeBridgeArtifactDownload(ctx context.Context, claims BridgeAuthClaims, key string) error {
	if claims.Global {
		return nil
	}
	if claims.Kind == BridgeTokenKindMCP {
		return errForbid("MCP 代理令牌无权下载产物")
	}
	clean := strings.TrimLeft(strings.TrimSpace(key), "/")
	if clean == "" || strings.Contains(clean, "..") {
		return errInvalid("invalid artifact key")
	}
	parts := strings.SplitN(clean, "/", 3)
	if len(parts) != 3 || !strings.EqualFold(parts[0], claims.Atespace) {
		return errForbid("沙箱令牌无权跨租户访问产物")
	}
	if parts[1] == sandboxArtifactTaskBucket {
		return errForbid("沙箱令牌无权通过该接口下载独立沙箱产物")
	}
	if parts[1] == sharedUploadTaskBucket {
		if claims.Kind == BridgeTokenKindAgent || s.isSandboxBoundToAnyAgent(ctx, claims.Atespace, claims.TaskName) {
			return nil
		}
		return errForbid("独立沙箱无权访问租户共享上传目录")
	}
	if parts[1] == claims.TaskName {
		return nil
	}
	if claims.Kind == BridgeTokenKindSandbox && s.isSandboxBoundToAgent(ctx, claims.Atespace, claims.TaskName, parts[1]) {
		return nil
	}
	return errForbid("沙箱令牌无权访问其他实例的产物")
}

// AuthorizeBridgeArtifactUpload enforces tenant, binding, and signature scope on POST /internal/bridge/artifacts.
func (s *HubService) AuthorizeBridgeArtifactUpload(ctx context.Context, claims BridgeAuthClaims, ns, task, reqID, filename, expRaw, sig string) error {
	if claims.Global {
		return nil
	}
	if claims.Kind == BridgeTokenKindMCP {
		return errForbid("MCP 代理令牌无权上传产物")
	}
	normNS := s.normalizeAtespace(ns)
	if !strings.EqualFold(normNS, claims.Atespace) {
		return errForbid("沙箱令牌无权跨租户上传产物")
	}
	cleanTask := strings.TrimSpace(task)
	if cleanTask == sandboxArtifactTaskBucket {
		if claims.Kind == BridgeTokenKindSandbox && s.VerifySandboxArtifactUpload(normNS, cleanTask, reqID, filename, expRaw, sig) {
			return nil
		}
		return errForbid("独立沙箱产物上传签名无效或已过期")
	}
	if cleanTask == claims.TaskName {
		return nil
	}
	if claims.Kind == BridgeTokenKindSandbox && s.isSandboxBoundToAgent(ctx, claims.Atespace, claims.TaskName, cleanTask) {
		return nil
	}
	return errForbid("沙箱令牌无权向其他实例上传产物")
}
