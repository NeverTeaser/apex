package service

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// --- Runtime Tool & MCP Helpers ---

func resolveToolPreset(preset string, custom []string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "none":
		return "none", nil
	case "readonly":
		return "allowlist", []string{"read", "grep", "glob"}
	case "files":
		return "allowlist", []string{"read", "grep", "glob", "write", "edit"}
	case "custom":
		if cleaned := dedupeTrimStrings(custom); len(cleaned) > 0 {
			return "allowlist", cleaned
		}
		return "none", nil
	default:
		return "default", nil
	}
}

// intersectAllowlists computes the meet in the tool-permission lattice (nil = ⊤ allow-all; [__none__] = ⊥ deny-all) (INV-18a).
func intersectAllowlists(adminDefault, bindingAllowed []string) []string {
	a, b := dedupeTrimStrings(adminDefault), dedupeTrimStrings(bindingAllowed)
	if len(a) == 0 {
		return b
	} else if len(b) == 0 {
		return a
	}
	out := slices.DeleteFunc(slices.Clone(b), func(x string) bool { return !slices.Contains(a, x) })
	return pick(len(out) == 0, []string{denyAllToolSentinel}, out)
}

func (s *HubService) ResolveMCPServerForProxy(ctx context.Context, id string) (string, map[string]string, error) {
	if err := s.requireMeta(""); err != nil {
		return "", nil, err
	}
	m, err := mustGet(ctx, id, s.meta.GetMCPServer, "MCP 服务不存在或已禁用")
	if err = firstErr(err, rejectf(m != nil && !m.Enabled, errNF, "MCP 服务不存在或已禁用"), invalidIf(m != nil && m.Transport != "http" && m.Transport != "sse", "仅 HTTP/SSE MCP 支持控制面代理")); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(m.Endpoint), s.buildMCPHeaders(ctx, *m, nil, false), nil
}

func (s *HubService) buildSandboxMCPServer(ctx context.Context, m domain.MCPServer, effectiveAllowed []string) protocol.BridgeRuntimeMCPServer {
	sandboxEndpoint, isHTTP, platformHost := m.Endpoint, m.Transport == "http" || m.Transport == "sse", strings.TrimSpace(s.cfg.PlatformHost)
	var headers map[string]string
	if isHTTP && platformHost != "" {
		sandboxEndpoint = fmt.Sprintf("http://%s:%d/internal/bridge/mcp/%s", platformHost, pick(s.cfg.PlatformPort > 0, s.cfg.PlatformPort, 8080), url.PathEscape(m.ID))
		if tok := s.ScopedMCPBridgeToken(s.cfg.DefaultAtespace, m.ID); tok != "" {
			headers = map[string]string{"X-Bridge-Token": tok}
		}
	} else if isHTTP {
		sandboxEndpoint = rewriteEndpointForSandbox(m.Endpoint, s.EgressAliasDomain())
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Endpoint)), "http://") {
			if h := s.buildMCPHeaders(ctx, m, nil, false); len(h) > 0 {
				headers = h
			}
		} else if len(m.Headers) > 0 {
			headers = maps.Clone(m.Headers)
		}
	} else if len(m.Headers) > 0 {
		headers = maps.Clone(m.Headers)
	}
	return protocol.BridgeRuntimeMCPServer{Slug: m.Slug, Transport: m.Transport, Endpoint: sandboxEndpoint, Command: m.Command, Args: m.Args, Env: m.Env, Headers: headers, AllowedTools: effectiveAllowed}
}
