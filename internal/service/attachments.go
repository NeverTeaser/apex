package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	MaxAttachmentsPerTurn   = 8
	MaxImageAttachmentBytes = 10 << 20
	MaxPDFAttachmentBytes   = 20 << 20
	MaxInputFileUploadBytes = MaxPDFAttachmentBytes
	sharedUploadTaskBucket  = "_uploads"
)

var allowedAttachmentMIMEs = map[string]string{
	"image/png":       "image",
	"image/jpeg":      "image",
	"image/webp":      "image",
	"image/gif":       "image",
	"application/pdf": "pdf",
}

func detectAttachmentMIME(filename, declared string, data []byte) (mimeType, kind string, ok bool) {
	if len(data) >= 5 && bytes.HasPrefix(data, []byte("%PDF-")) {
		return "application/pdf", "pdf", true
	}
	if len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp", "image", true
	}
	if len(data) > 0 {
		sniffed := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
		if k, found := allowedAttachmentMIMEs[sniffed]; found {
			return sniffed, k, true
		}
	}
	decl := strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	if decl == "image/jpg" {
		decl = "image/jpeg"
	}
	if k, found := allowedAttachmentMIMEs[decl]; found {
		return decl, k, true
	}
	switch strings.ToLower(path.Ext(strings.TrimSpace(filename))) {
	case ".png":
		return "image/png", "image", true
	case ".jpg", ".jpeg":
		return "image/jpeg", "image", true
	case ".webp":
		return "image/webp", "image", true
	case ".gif":
		return "image/gif", "image", true
	case ".pdf":
		return "application/pdf", "pdf", true
	default:
		return "", "", false
	}
}

func attachmentSizeLimit(kind string) int {
	if kind == "pdf" {
		return MaxPDFAttachmentBytes
	}
	return MaxImageAttachmentBytes
}

func defaultAttachmentFilename(mimeType, fallback string) string {
	if clean := sanitizeAttachmentName(fallback); clean != "" {
		return clean
	}
	switch mimeType {
	case "image/png":
		return "image.png"
	case "image/jpeg":
		return "image.jpg"
	case "image/webp":
		return "image.webp"
	case "image/gif":
		return "image.gif"
	case "application/pdf":
		return "document.pdf"
	default:
		return "attachment"
	}
}

func sanitizeAttachmentName(name string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return ""
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case r >= 0x4e00 && r <= 0x9fff:
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if len(out) > 80 {
		ext := path.Ext(out)
		out = out[:max(1, 80-len(ext))] + ext
	}
	return out
}

func parseDataURIOrBase64(rawData, rawURL, declaredMIME string) (mimeType string, data []byte, isInline bool, err error) {
	b64 := strings.TrimSpace(rawData)
	mimeType = strings.TrimSpace(declaredMIME)
	if b64 == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURL)), "data:") {
		rest := strings.TrimSpace(rawURL)[5:]
		meta, payload, ok := strings.Cut(rest, ",")
		if !ok || !strings.Contains(strings.ToLower(meta), ";base64") {
			return "", nil, true, errInvalid("data URL 仅支持 base64 编码")
		}
		if m := strings.TrimSpace(strings.Split(meta, ";")[0]); m != "" {
			mimeType = m
		}
		b64 = strings.TrimSpace(payload)
	}
	if b64 == "" {
		return mimeType, nil, false, nil
	}
	if strings.HasPrefix(strings.ToLower(b64), "data:") {
		if meta, payload, ok := strings.Cut(b64[5:], ","); ok {
			if m := strings.TrimSpace(strings.Split(meta, ";")[0]); m != "" && mimeType == "" {
				mimeType = m
			}
			b64 = strings.TrimSpace(payload)
		}
	}
	// Reject oversized base64 payloads before decoding.
	if len(b64) > (MaxPDFAttachmentBytes*4)/3+64 {
		return "", nil, true, errInvalid("附件体积超过 20 MiB 上限")
	}
	decoded, decErr := base64.StdEncoding.DecodeString(b64)
	if decErr != nil {
		decoded, decErr = base64.RawStdEncoding.DecodeString(b64)
		if decErr != nil {
			return "", nil, true, errInvalid("无效的 base64 附件数据")
		}
	}
	return mimeType, decoded, true, nil
}

func ValidateResponseFormat(rf *protocol.ResponseFormat) error {
	if rf == nil {
		return nil
	}
	t := strings.ToLower(strings.TrimSpace(rf.Type))
	switch t {
	case "", "text", "json_object":
		return nil
	case "json_schema":
		if rf.JSONSchema == nil || len(rf.JSONSchema.Schema) == 0 {
			return errInvalid("response_format.json_schema.schema is required when type is json_schema")
		}
		return nil
	default:
		return errInvalid("不支持的 response_format.type %q，可选值为 text、json_object、json_schema", rf.Type)
	}
}

func formatSandboxInputPaths(keys []string) []string {
	used := map[string]bool{}
	out := make([]string, 0, len(keys))
	for _, raw := range keys {
		base := path.Base(strings.TrimSpace(raw))
		if base == "" || base == "." || base == "/" {
			continue
		}
		ext := path.Ext(base)
		stem, cand := strings.TrimSuffix(base, ext), base
		for n := 2; used[cand]; n++ {
			cand = fmt.Sprintf("%s_%d%s", stem, n, ext)
		}
		used[cand] = true
		out = append(out, "/workspace/inputs/"+cand)
	}
	return out
}

func FormatAttachmentSummary(arts []protocol.ArtifactInfo, atts []protocol.Attachment) string {
	names := make([]string, 0, max(len(arts), len(atts)))
	for _, a := range arts {
		if n := strings.TrimSpace(a.Filename); n != "" {
			names = append(names, path.Base(n))
		}
	}
	if len(names) == 0 {
		for _, a := range atts {
			if n := cmp.Or(strings.TrimSpace(a.Filename), path.Base(strings.TrimSpace(a.ArtifactKey))); n != "" && n != "." {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return "[附件]"
	}
	return "[附件: " + strings.Join(names, ", ") + "]"
}

func (s *HubService) UploadInputFile(ctx context.Context, atespace, task, filename, contentType string, data []byte) (protocol.ArtifactInfo, error) {
	if s.store == nil {
		return protocol.ArtifactInfo{}, errUnavail("对象存储 MinIO 未配置，无法上传文件")
	}
	if len(data) == 0 {
		return protocol.ArtifactInfo{}, errInvalid("上传文件不能为空")
	}
	mimeType, kind, ok := detectAttachmentMIME(filename, contentType, data)
	if !ok {
		return protocol.ArtifactInfo{}, errInvalid("仅支持 PNG、JPEG、WebP、GIF 图片与 PDF 文档")
	}
	limit := attachmentSizeLimit(kind)
	if len(data) > limit {
		return protocol.ArtifactInfo{}, errInvalid("附件体积超过 %d MiB 上限", limit>>20)
	}
	ns := s.activeTenantOf(ctx, atespace)
	targetTask := strings.TrimSpace(task)
	if targetTask != "" {
		if err := s.requireTaskAccess(ctx, ns, targetTask); err != nil {
			return protocol.ArtifactInfo{}, err
		}
	} else {
		if err := s.RequireTenantAccess(ctx, ns, "caller"); err != nil {
			return protocol.ArtifactInfo{}, err
		}
		targetTask = sharedUploadTaskBucket
	}
	safeName := defaultAttachmentFilename(mimeType, filename)
	idHex, _ := randomHexBytes(4)
	relPath := fmt.Sprintf("inputs/att-%s-%s", idHex, safeName)
	return s.StoreArtifact(ctx, ns, targetTask, "", relPath, mimeType, data)
}

func (s *HubService) PrepareTurnAttachments(ctx context.Context, ns, taskName string, raw []protocol.Attachment) ([]protocol.Attachment, []protocol.ArtifactInfo, []string, error) {
	if len(raw) == 0 {
		return nil, nil, nil, nil
	}
	if len(raw) > MaxAttachmentsPerTurn {
		return nil, nil, nil, errInvalid("单轮最多支持 %d 个附件", MaxAttachmentsPerTurn)
	}
	norm := make([]protocol.Attachment, 0, len(raw))
	userArts := make([]protocol.ArtifactInfo, 0, len(raw))
	inputKeys := make([]string, 0, len(raw))
	seenKeys := map[string]struct{}{}
	addInputKey := func(k string) {
		if k == "" {
			return
		}
		if _, dup := seenKeys[k]; !dup {
			seenKeys[k] = struct{}{}
			inputKeys = append(inputKeys, k)
		}
	}

	for _, item := range raw {
		key := strings.TrimSpace(item.ArtifactKey)
		if key != "" {
			data, ct, err := s.DownloadArtifact(ctx, key)
			if err != nil {
				return nil, nil, nil, err
			}
			fname := cmp.Or(strings.TrimSpace(item.Filename), path.Base(key))
			mimeType, kind, ok := detectAttachmentMIME(fname, cmp.Or(strings.TrimSpace(item.MimeType), ct), data)
			if !ok {
				return nil, nil, nil, errInvalid("附件 %q 类型不支持，仅支持图片与 PDF", fname)
			}
			if limit := attachmentSizeLimit(kind); len(data) > limit {
				return nil, nil, nil, errInvalid("附件 %q 体积超过 %d MiB 上限", fname, limit>>20)
			}
			cleanKey := strings.TrimLeft(key, "/")
			norm = append(norm, protocol.Attachment{ArtifactKey: cleanKey, MimeType: mimeType, Filename: path.Base(fname)})
			userArts = append(userArts, protocol.ArtifactInfo{
				Key: cleanKey, Task: taskName, Atespace: ns, Filename: path.Base(fname),
				Size: int64(len(data)), ContentType: mimeType,
				DownloadPath: "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(cleanKey),
			})
			addInputKey(cleanKey)
			continue
		}

		declaredMIME, decoded, isInline, err := parseDataURIOrBase64(item.DataBase64, item.URL, item.MimeType)
		if err != nil {
			return nil, nil, nil, err
		}
		if isInline {
			mimeType, kind, ok := detectAttachmentMIME(item.Filename, declaredMIME, decoded)
			if !ok {
				return nil, nil, nil, errInvalid("仅支持 PNG、JPEG、WebP、GIF 图片与 PDF 文档")
			}
			if limit := attachmentSizeLimit(kind); len(decoded) > limit {
				return nil, nil, nil, errInvalid("附件体积超过 %d MiB 上限", limit>>20)
			}
			fname := defaultAttachmentFilename(mimeType, item.Filename)
			if s.store != nil {
				art, uerr := s.UploadInputFile(ctx, ns, taskName, fname, mimeType, decoded)
				if uerr != nil {
					return nil, nil, nil, uerr
				}
				norm = append(norm, protocol.Attachment{ArtifactKey: art.Key, MimeType: mimeType, Filename: path.Base(art.Filename)})
				userArts = append(userArts, art)
				addInputKey(art.Key)
			} else {
				norm = append(norm, protocol.Attachment{DataBase64: base64.StdEncoding.EncodeToString(decoded), MimeType: mimeType, Filename: fname})
				userArts = append(userArts, protocol.ArtifactInfo{Task: taskName, Atespace: ns, Filename: fname, Size: int64(len(decoded)), ContentType: mimeType})
			}
			continue
		}

		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" {
			return nil, nil, nil, errInvalid("附件必须提供 artifact_key、data_base64 或 url")
		}
		safeURL, uerr := validateAttachmentURL(rawURL)
		if uerr != nil {
			return nil, nil, nil, errInvalid("非法附件 URL: %v", uerr)
		}
		fname := cmp.Or(strings.TrimSpace(item.Filename), path.Base(safeURL))
		mimeType, _, ok := detectAttachmentMIME(fname, item.MimeType, nil)
		if !ok {
			mimeType = "image/png"
		}
		norm = append(norm, protocol.Attachment{URL: safeURL, MimeType: mimeType, Filename: fname})
	}
	return norm, userArts, inputKeys, nil
}

func validateAttachmentURL(raw string) (string, error) {
	safeURL, err := ValidateCallbackURL(raw)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(safeURL)
	if err != nil {
		return "", err
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", errInvalid("禁止使用本机回环地址 %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return "", errInvalid("禁止使用本机回环地址 %q", host)
	}
	return safeURL, nil
}

func (s *HubService) ResolveAttachmentsForLLM(ctx context.Context, ns string, atts []protocol.Attachment) ([]builtin.LLMAttachment, error) {
	if len(atts) == 0 {
		return nil, nil
	}
	out := make([]builtin.LLMAttachment, 0, len(atts))
	for _, a := range atts {
		if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
			mimeType, kind, ok := detectAttachmentMIME(a.Filename, a.MimeType, nil)
			if !ok {
				mimeType, kind = "image/png", "image"
			}
			out = append(out, builtin.LLMAttachment{
				Kind: kind, MimeType: mimeType, Filename: defaultAttachmentFilename(mimeType, a.Filename), DataBase64: b64,
			})
			continue
		}
		if key := strings.TrimSpace(a.ArtifactKey); key != "" {
			if s.store == nil {
				return nil, errUnavail("对象存储未配置，无法读取附件 %q", key)
			}
			clean := strings.TrimLeft(key, "/")
			if strings.Contains(clean, "..") || isInternalObjectKey(clean) {
				return nil, errInvalid("非法附件路径 %q", key)
			}
			if parts := strings.SplitN(clean, "/", 3); len(parts) < 3 || !strings.EqualFold(parts[0], ns) {
				return nil, errForbid("无权跨空间读取附件 %q", key)
			}
			data, ct, err := s.store.GetObject(ctx, clean)
			if err != nil {
				return nil, errNotFound("读取附件 %q 失败: %v", key, err)
			}
			fname := cmp.Or(strings.TrimSpace(a.Filename), path.Base(clean))
			mimeType, kind, ok := detectAttachmentMIME(fname, cmp.Or(strings.TrimSpace(a.MimeType), ct), data)
			if !ok {
				return nil, errInvalid("附件 %q 类型不支持", fname)
			}
			if limit := attachmentSizeLimit(kind); len(data) > limit {
				return nil, errInvalid("附件 %q 体积超过上限", fname)
			}
			out = append(out, builtin.LLMAttachment{
				Kind: kind, MimeType: mimeType, Filename: path.Base(fname), DataBase64: base64.StdEncoding.EncodeToString(data),
			})
			continue
		}
		if u := strings.TrimSpace(a.URL); u != "" {
			mimeType, kind, ok := detectAttachmentMIME(a.Filename, a.MimeType, nil)
			if !ok {
				mimeType, kind = "image/png", "image"
			}
			out = append(out, builtin.LLMAttachment{Kind: kind, MimeType: mimeType, Filename: a.Filename, URL: u})
		}
	}
	return out, nil
}
