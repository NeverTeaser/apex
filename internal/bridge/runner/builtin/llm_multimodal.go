package builtin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func isPDFAttachment(a contentAttachment) bool {
	return strings.EqualFold(strings.TrimSpace(a.Kind), "pdf") ||
		strings.EqualFold(strings.TrimSpace(a.MimeType), "application/pdf") ||
		strings.HasSuffix(strings.ToLower(strings.TrimSpace(a.Filename)), ".pdf")
}

func attachmentDataURI(a contentAttachment, fallbackMime string) string {
	if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
		return "data:" + cmp.Or(strings.TrimSpace(a.MimeType), fallbackMime) + ";base64," + b64
	}
	return strings.TrimSpace(a.URL)
}

func buildOpenAIUserContent(m chatMessage) any {
	if len(m.Attachments) == 0 {
		return m.Content
	}
	parts := make([]map[string]any, 0, len(m.Attachments)+1)
	if strings.TrimSpace(m.Content) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": m.Content})
	}
	for _, a := range m.Attachments {
		if isPDFAttachment(a) {
			fileObj := map[string]any{"filename": cmp.Or(strings.TrimSpace(a.Filename), "document.pdf")}
			if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
				fileObj["file_data"] = "data:application/pdf;base64," + b64
			} else if u := strings.TrimSpace(a.URL); u != "" {
				fileObj["file_url"] = u
			} else {
				continue
			}
			parts = append(parts, map[string]any{"type": "file", "file": fileObj})
			continue
		}
		if imgURL := attachmentDataURI(a, "image/png"); imgURL != "" {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": imgURL}})
		}
	}
	if len(parts) == 0 {
		return m.Content
	}
	return parts
}

func buildAnthropicUserContent(m chatMessage) any {
	if len(m.Attachments) == 0 {
		return m.Content
	}
	blocks := make([]map[string]any, 0, len(m.Attachments)+1)
	for _, a := range m.Attachments {
		if isPDFAttachment(a) {
			if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
				blocks = append(blocks, map[string]any{
					"type":   "document",
					"source": map[string]any{"type": "base64", "media_type": "application/pdf", "data": b64},
				})
			} else if u := strings.TrimSpace(a.URL); u != "" {
				blocks = append(blocks, map[string]any{
					"type":   "document",
					"source": map[string]any{"type": "url", "url": u},
				})
			}
			continue
		}
		if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
			blocks = append(blocks, map[string]any{
				"type":   "image",
				"source": map[string]any{"type": "base64", "media_type": cmp.Or(strings.TrimSpace(a.MimeType), "image/png"), "data": b64},
			})
		} else if u := strings.TrimSpace(a.URL); u != "" {
			blocks = append(blocks, map[string]any{
				"type":   "image",
				"source": map[string]any{"type": "url", "url": u},
			})
		}
	}
	if strings.TrimSpace(m.Content) != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
	}
	if len(blocks) == 0 {
		return m.Content
	}
	return blocks
}

func buildResponsesUserContent(m chatMessage) any {
	if len(m.Attachments) == 0 {
		return m.Content
	}
	parts := make([]map[string]any, 0, len(m.Attachments)+1)
	if strings.TrimSpace(m.Content) != "" {
		parts = append(parts, map[string]any{"type": "input_text", "text": m.Content})
	}
	for _, a := range m.Attachments {
		if isPDFAttachment(a) {
			item := map[string]any{"type": "input_file", "filename": cmp.Or(strings.TrimSpace(a.Filename), "document.pdf")}
			if b64 := strings.TrimSpace(a.DataBase64); b64 != "" {
				item["file_data"] = "data:application/pdf;base64," + b64
			} else if u := strings.TrimSpace(a.URL); u != "" {
				item["file_url"] = u
			} else {
				continue
			}
			parts = append(parts, item)
			continue
		}
		if imgURL := attachmentDataURI(a, "image/png"); imgURL != "" {
			parts = append(parts, map[string]any{"type": "input_image", "image_url": imgURL})
		}
	}
	if len(parts) == 0 {
		return m.Content
	}
	return parts
}

func buildOpenAIResponseFormat(rf *protocol.ResponseFormat) map[string]any {
	if rf == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(rf.Type)) {
	case "json_object":
		return map[string]any{"type": "json_object"}
	case "json_schema":
		if rf.JSONSchema == nil || len(rf.JSONSchema.Schema) == 0 {
			return map[string]any{"type": "json_object"}
		}
		js := map[string]any{
			"name":   cmp.Or(strings.TrimSpace(rf.JSONSchema.Name), "response"),
			"schema": rf.JSONSchema.Schema,
		}
		if desc := strings.TrimSpace(rf.JSONSchema.Description); desc != "" {
			js["description"] = desc
		}
		if rf.JSONSchema.Strict != nil {
			js["strict"] = *rf.JSONSchema.Strict
		}
		return map[string]any{"type": "json_schema", "json_schema": js}
	case "text":
		return map[string]any{"type": "text"}
	default:
		return nil
	}
}

func buildResponsesTextFormat(rf *protocol.ResponseFormat) map[string]any {
	if rf == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(rf.Type)) {
	case "json_object":
		return map[string]any{"format": map[string]any{"type": "json_object"}}
	case "json_schema":
		if rf.JSONSchema == nil || len(rf.JSONSchema.Schema) == 0 {
			return map[string]any{"format": map[string]any{"type": "json_object"}}
		}
		f := map[string]any{
			"type":   "json_schema",
			"name":   cmp.Or(strings.TrimSpace(rf.JSONSchema.Name), "response"),
			"schema": rf.JSONSchema.Schema,
		}
		if desc := strings.TrimSpace(rf.JSONSchema.Description); desc != "" {
			f["description"] = desc
		}
		if rf.JSONSchema.Strict != nil {
			f["strict"] = *rf.JSONSchema.Strict
		}
		return map[string]any{"format": f}
	default:
		return nil
	}
}

func formatResponseFormatPrompt(rf *protocol.ResponseFormat) string {
	if rf == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(rf.Type)) {
	case "json_object":
		return "Output strictly valid raw JSON object only. Do not wrap in markdown code fences or add commentary."
	case "json_schema":
		if rf.JSONSchema == nil || len(rf.JSONSchema.Schema) == 0 {
			return "Output strictly valid raw JSON object only. Do not wrap in markdown code fences or add commentary."
		}
		raw, err := json.Marshal(rf.JSONSchema.Schema)
		if err != nil {
			return "Output strictly valid raw JSON object only."
		}
		return fmt.Sprintf("Output strictly valid raw JSON matching this JSON Schema (%s). Do not wrap in markdown code fences or add extra text:\n%s", cmp.Or(strings.TrimSpace(rf.JSONSchema.Name), "response"), string(raw))
	default:
		return ""
	}
}

func isResponseFormatParamErr(err error) bool {
	if err == nil || !strings.Contains(err.Error(), "HTTP 400:") {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "response_format") || strings.Contains(low, "json_schema") || strings.Contains(low, "text.format")
}
