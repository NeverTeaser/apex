package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const ociManifestAccept = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

type parsedImageRef struct {
	displayName string // original name without :tag / @digest, e.g. "registry.example.com:5000/ax-allinone-runner"
	registry    string // registry host[:port], e.g. "registry.example.com:5000" or "registry-1.docker.io"
	repo        string // repository path, e.g. "ax-allinone-runner" or "library/alpine"
	tag         string // tag (defaults to "latest" when omitted)
	digest      string // "sha256:..." when already pinned
}

func parseImageRef(raw string) (parsedImageRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedImageRef{}, errors.New("image reference is empty")
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return parsedImageRef{}, fmt.Errorf("invalid image reference %q: contains whitespace", s)
	}
	if strings.Contains(s, "://") {
		return parsedImageRef{}, fmt.Errorf("invalid image reference %q: must not include URL scheme", s)
	}
	var out parsedImageRef
	namePart := s
	if at := strings.IndexByte(s, '@'); at >= 0 {
		out.digest = strings.TrimSpace(s[at+1:])
		namePart = s[:at]
		if !strings.HasPrefix(out.digest, "sha256:") || len(out.digest) <= len("sha256:") {
			return parsedImageRef{}, fmt.Errorf("invalid image digest %q", out.digest)
		}
	}
	if namePart == "" {
		return parsedImageRef{}, fmt.Errorf("invalid image reference %q: missing repository", s)
	}
	// Separate optional :tag after the last '/' so registry port (:5000) is not mistaken for a tag.
	lastSlash := strings.LastIndexByte(namePart, '/')
	if colon := strings.LastIndexByte(namePart, ':'); colon > lastSlash {
		out.tag = namePart[colon+1:]
		namePart = namePart[:colon]
		if out.tag == "" {
			return parsedImageRef{}, fmt.Errorf("invalid image reference %q: empty tag", s)
		}
	}
	if out.digest == "" && out.tag == "" {
		out.tag = "latest"
	}
	out.displayName = namePart
	firstSlash := strings.IndexByte(namePart, '/')
	if firstSlash > 0 {
		first := namePart[:firstSlash]
		if first == "localhost" || strings.ContainsAny(first, ".:") {
			out.registry = first
			out.repo = namePart[firstSlash+1:]
		}
	}
	if out.registry == "" {
		out.registry = "registry-1.docker.io"
		if firstSlash < 0 {
			out.repo = "library/" + namePart
		} else {
			out.repo = namePart
		}
	}
	if out.registry == "docker.io" || out.registry == "index.docker.io" {
		out.registry = "registry-1.docker.io"
		if !strings.Contains(out.repo, "/") {
			out.repo = "library/" + out.repo
		}
	}
	if strings.Trim(out.repo, "/") == "" {
		return parsedImageRef{}, fmt.Errorf("invalid image reference %q: missing repository path", s)
	}
	return out, nil
}

func registrySchemes(registry string) []string {
	host, port, err := net.SplitHostPort(registry)
	if err != nil {
		host, port = registry, ""
	}
	// Plain HTTP fallback is only attempted for loopback, explicit private/LAN IPs, or non-443 explicit ports.
	if host == "localhost" || net.ParseIP(host) != nil || (port != "" && port != "443") {
		return []string{"https", "http"}
	}
	return []string{"https"}
}

func (s *HubService) resolveImageRef(ctx context.Context, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := parseImageRef(trimmed)
	if err != nil {
		return "", errInvalid("%v", err)
	}
	if parsed.digest != "" {
		return trimmed, nil
	}
	resolved, err := resolveImageTagToDigest(ctx, s.imageHTTPClient(), parsed)
	if err != nil {
		return "", errInvalid("无法解析镜像 %q 的 digest（%v）；请确认镜像与标签存在且仓库可达，或直接使用 @sha256:... 固定版本", trimmed, err)
	}
	return resolved, nil
}

// ResolveConfiguredImages resolves tag-based workspace images configured via env vars
// (DEFAULT_WORKSPACE_IMAGE / OMP_WORKSPACE_IMAGE / PI_WORKSPACE_IMAGE) to immutable @sha256: digests at startup.
func (s *HubService) ResolveConfiguredImages(ctx context.Context) {
	resolveOne := func(fieldName string, target *string) {
		raw := strings.TrimSpace(*target)
		if raw == "" || strings.Contains(raw, "@sha256:") {
			return
		}
		if resolved, err := s.resolveImageRef(ctx, raw); err == nil && resolved != "" {
			*target = resolved
			s.log.Info("resolved configured image tag to digest", "field", fieldName, "tag", raw, "resolved", resolved)
		} else if err != nil {
			s.log.Warn("failed to resolve configured image tag; keeping original value", "field", fieldName, "image", raw, "error", err)
		}
	}
	resolveOne("default_workspace_image", &s.cfg.DefaultImage)
	resolveOne("omp_workspace_image", &s.cfg.OMPImage)
	resolveOne("pi_workspace_image", &s.cfg.PiImage)
}

func (s *HubService) imageHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   4 * time.Second,
			ResponseHeaderTimeout: 6 * time.Second,
		},
	}
}

func resolveImageTagToDigest(ctx context.Context, cli *http.Client, ref parsedImageRef) (string, error) {
	if cli == nil {
		cli = &http.Client{Timeout: 8 * time.Second}
	}
	var lastErr error
	for _, scheme := range registrySchemes(ref.registry) {
		digest, err := fetchManifestDigest(ctx, cli, scheme, ref.registry, ref.repo, ref.tag)
		if err == nil && strings.HasPrefix(digest, "sha256:") {
			return ref.displayName + "@" + digest, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("registry did not return Docker-Content-Digest")
	}
	return "", lastErr
}

func fetchManifestDigest(ctx context.Context, cli *http.Client, scheme, registry, repo, tag string) (string, error) {
	manifestURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, registry, repo, url.PathEscape(tag))
	doReq := func(method, bearer string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, manifestURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", ociManifestAccept)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		return cli.Do(req)
	}
	resp, err := doReq(http.MethodHead, "")
	if err != nil {
		return "", err
	}
	bearer := ""
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("Www-Authenticate")
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		tok, terr := fetchRegistryBearerToken(ctx, cli, challenge)
		if terr != nil {
			return "", fmt.Errorf("HTTP 401 (%w)", terr)
		}
		bearer = tok
		resp, err = doReq(http.MethodHead, bearer)
		if err != nil {
			return "", err
		}
	}
	digest := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest"))
	status := resp.StatusCode
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if status == http.StatusOK && strings.HasPrefix(digest, "sha256:") {
		return digest, nil
	}
	if status == http.StatusMethodNotAllowed || (status == http.StatusOK && digest == "") {
		// Fallback to GET for registries that omit Docker-Content-Digest on HEAD.
		getResp, gerr := doReq(http.MethodGet, bearer)
		if gerr != nil {
			return "", gerr
		}
		defer func() { _ = getResp.Body.Close() }()
		body, rerr := io.ReadAll(io.LimitReader(getResp.Body, 1<<20))
		if rerr != nil {
			return "", rerr
		}
		if getResp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("HTTP %d", getResp.StatusCode)
		}
		if d := strings.TrimSpace(getResp.Header.Get("Docker-Content-Digest")); strings.HasPrefix(d, "sha256:") {
			return d, nil
		}
		sum := sha256.Sum256(body)
		return "sha256:" + hex.EncodeToString(sum[:]), nil
	}
	return "", fmt.Errorf("HTTP %d", status)
}

func fetchRegistryBearerToken(ctx context.Context, cli *http.Client, challenge string) (string, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(challenge), "Bearer ")
	if !ok {
		return "", errors.New("unsupported auth challenge")
	}
	params := map[string]string{}
	for _, part := range strings.Split(rest, ",") {
		k, v, found := strings.Cut(strings.TrimSpace(part), "=")
		if found {
			params[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	realm := params["realm"]
	if realm == "" {
		return "", errors.New("missing bearer realm")
	}
	u, err := url.Parse(realm)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("invalid bearer realm")
	}
	q := u.Query()
	if svc := params["service"]; svc != "" {
		q.Set("service", svc)
	}
	if scope := params["scope"]; scope != "" {
		q.Set("scope", scope)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint HTTP %d", resp.StatusCode)
	}
	var tokObj struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&tokObj); err != nil {
		return "", err
	}
	if tokObj.Token != "" {
		return tokObj.Token, nil
	}
	if tokObj.AccessToken != "" {
		return tokObj.AccessToken, nil
	}
	return "", errors.New("empty bearer token")
}
