package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
)

// clipHeadTail preserves both the opening context and the final conclusion when trimming long text.
func clipHeadTail(s string, maxChars int) string {
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	runes := []rune(s)
	const sep = "\n...[中间部分已省略]...\n"
	sepLen := utf8.RuneCountInString(sep)
	if maxChars <= sepLen+20 {
		return string(runes[len(runes)-maxChars:])
	}
	avail := maxChars - sepLen
	headLen := avail * 4 / 10
	tailLen := avail - headLen
	return string(runes[:headLen]) + sep + string(runes[len(runes)-tailLen:])
}

// buildDreamChunks splits chronological transcript entries into bounded chunks, retaining the most recent chunks if capped.
func buildDreamChunks(entries []string, budget, maxChunks int) []string {
	var chunks []string
	var cur strings.Builder
	for _, entry := range entries {
		if len(entry) > budget {
			entry = clipHeadTail(entry, budget)
		}
		if cur.Len() > 0 && cur.Len()+len(entry) > budget {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		cur.WriteString(entry)
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	if len(chunks) == 0 {
		return []string{""}
	}
	if maxChunks > 0 && len(chunks) > maxChunks {
		// Always keep the most recent chunks so latest decisions and conclusions are preserved.
		chunks = chunks[len(chunks)-maxChunks:]
	}
	return chunks
}

func mergeSourceSessions(existing, added []domain.MemorySourceSession) []domain.MemorySourceSession {
	seen := map[string]bool{}
	out := make([]domain.MemorySourceSession, 0, len(existing)+len(added))
	for _, s := range append(append([]domain.MemorySourceSession(nil), existing...), added...) {
		k := s.Atespace + "|" + s.TaskName + "|" + defaultStr(s.StorageSessionID, s.SessionID)
		if !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

const dreamMapSystemPrompt = `你是一个精确的记忆提炼助手。请从下面的单段会话记录中提取具有长期复用价值的事实、偏好、约束、业务口径、决策与踩坑经验。
过滤掉寒暄、无效试错和一次性临时噪音。用简洁的中文 Markdown 要点列表输出。`

func buildDreamSystemPrompt(template, customInstruction string) string {
	focus := map[string]string{
		"preferences": "重点提炼：用户的交互偏好、输出格式要求、语言风格、工具使用偏好、忌讳事项与长期约束。",
		"project":     "重点提炼：项目架构、代码规范、关键文件路径、依赖约束、环境约定、历史设计决策与踩坑教训。",
		"sop":         "重点提炼：可复用的操作流程（SOP）、排查步骤、校验命令、发布注意事项与常见故障处理方案。",
	}[template]
	if focus == "" {
		focus = "重点提炼：具有跨会话复用价值的关键事实、用户偏好、业务口径、设计决策与经验教训。"
	}
	var sb strings.Builder
	sb.WriteString("你是 Apex Agent Hub 的记忆整合（Dreaming）引擎。请把提供的会话记录整理成一份精炼、结构化、可直接挂载给 AI Agent 使用的 Markdown 记忆文档。\n")
	sb.WriteString(focus + "\n")
	sb.WriteString("整理原则：\n")
	sb.WriteString("1. 去噪与去重：剔除寒暄、重复试探和已经废弃的中间过程，合并同类要点。\n")
	sb.WriteString("2. 冲突消歧：如新对话推翻了旧记忆，以最新事实为准；把“昨天/明天”等相对时间尽量转为明确语境或具体日期。\n")
	sb.WriteString("3. 结构清晰：使用 Markdown 二级标题分组、要点列表和必要的短代码片段，保持简洁高信噪比。\n")
	if strings.TrimSpace(customInstruction) != "" {
		sb.WriteString("4. 用户额外要求：" + strings.TrimSpace(customInstruction) + "\n")
	}
	sb.WriteString("\n请严格输出一个 JSON 对象（不要加额外说明），格式如下：\n")
	sb.WriteString(`{"name":"简短记忆标题","description":"一句话描述该记忆的用途与适用场景","summary":"2-3句核心摘要（供索引检索）","content":"# 标题\n\n完整的结构化 Markdown 记忆正文"}`)
	return sb.String()
}

type parsedDreamResult struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Summary     string `json:"summary"`
	Content     string `json:"content"`
}

func parseDreamOutput(raw, fallbackName string) parsedDreamResult {
	trimmed := strings.TrimSpace(raw)
	candidate := trimmed
	if strings.HasPrefix(candidate, "```") {
		if idx := strings.Index(candidate, "\n"); idx >= 0 {
			candidate = candidate[idx+1:]
		}
		if end := strings.LastIndex(candidate, "```"); end >= 0 {
			candidate = strings.TrimSpace(candidate[:end])
		}
	}
	if start, end := strings.Index(candidate, "{"), strings.LastIndex(candidate, "}"); start >= 0 && end > start {
		var p parsedDreamResult
		if json.Unmarshal([]byte(candidate[start:end+1]), &p) == nil && strings.TrimSpace(p.Content) != "" {
			p.Name = defaultStr(strings.TrimSpace(p.Name), defaultStr(fallbackName, "Dreamed Memory"))
			if strings.TrimSpace(p.Summary) == "" {
				_, p.Summary = extractMarkdownMeta(p.Name, p.Content)
			}
			p.Description = defaultStr(strings.TrimSpace(p.Description), p.Summary)
			return p
		}
	}
	// Graceful fallback: model returned plain Markdown directly.
	title, summary := extractMarkdownMeta(fallbackName, trimmed)
	return parsedDreamResult{
		Name:        defaultStr(fallbackName, defaultStr(title, "Dreamed Memory")),
		Description: summary,
		Summary:     summary,
		Content:     trimmed,
	}
}

func (s *HubService) resolveDreamModelConfig(ctx context.Context, tenantID, modelConfigID string) (domain.ModelConfig, error) {
	if modelConfigID != "" && s.meta != nil {
		if mc, err := s.meta.GetModelConfig(ctx, modelConfigID); err == nil && mc != nil && s.canBindTenantResource(tenantID, mc.TenantID, mc.IsShared) {
			return *mc, nil
		}
	}
	if s.meta != nil {
		if list, err := s.meta.ListModelConfigs(ctx); err == nil && len(list) > 0 {
			var firstAllowed *domain.ModelConfig
			for i := range list {
				m := list[i]
				if !s.canBindTenantResource(tenantID, m.TenantID, m.IsShared) {
					continue
				}
				if m.IsDefault {
					return m, nil
				}
				if firstAllowed == nil {
					firstAllowed = &list[i]
				}
			}
			if firstAllowed != nil {
				return *firstAllowed, nil
			}
		}
	}
	return s.defaultModelConfigFallback(), nil
}

func (s *HubService) invokeDreamLLM(ctx context.Context, mc domain.ModelConfig, systemPrompt, userPrompt string) (dreamLLMResult, error) {
	if s.dreamLLM != nil {
		return s.dreamLLM(ctx, mc, systemPrompt, userPrompt)
	}
	apiKey := ""
	if mc.SecretName != "" && s.secrets != nil {
		if v, err := s.secrets.GetCredentialSecret(ctx, "default", mc.SecretName, "api-key"); err == nil && strings.TrimSpace(v) != "" {
			apiKey = strings.TrimSpace(v)
		}
	}
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	}
	baseURL := strings.TrimRight(defaultStr(mc.BaseURL, s.cfg.DefaultAIBaseURL), "/")
	if baseURL == "" {
		return dreamLLMResult{}, fmt.Errorf("模型 %q 未配置 BaseURL", mc.Name)
	}
	modelID := defaultStr(mc.ModelID, s.cfg.DefaultModel)
	headerName := defaultStr(mc.HeaderName, "Authorization")
	headerPrefix := mc.HeaderPrefix
	if headerName == "Authorization" && headerPrefix == "" {
		headerPrefix = "Bearer "
	}
	maxTok := min(max(mc.MaxTokens, 2048), 8192)

	var endpoint string
	var payload any
	if strings.EqualFold(mc.APIProtocol, ProtocolAnthropicMessages) {
		endpoint = baseURL + "/v1/messages"
		if strings.HasSuffix(baseURL, "/v1") {
			endpoint = baseURL + "/messages"
		}
		payload = map[string]any{
			"model":      modelID,
			"max_tokens": maxTok,
			"system":     systemPrompt,
			"messages":   []map[string]string{{"role": "user", "content": userPrompt}},
		}
	} else {
		endpoint = baseURL + "/chat/completions"
		payload = map[string]any{
			"model":       modelID,
			"max_tokens":  maxTok,
			"temperature": 0.2,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": userPrompt},
			},
		}
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return dreamLLMResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return dreamLLMResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "apex-agent/1.0")
	req.Header.Set("x-opencode-session", "apex-dream-"+defaultStr(mc.ID, defaultStr(mc.Name, "default")))
	if apiKey != "" {
		req.Header.Set(headerName, headerPrefix+apiKey)
	}
	if strings.EqualFold(mc.APIProtocol, ProtocolAnthropicMessages) {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	cli := &http.Client{Timeout: 3 * time.Minute}
	resp, err := cli.Do(req)
	if err != nil {
		return dreamLLMResult{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return dreamLLMResult{}, err
	}
	if resp.StatusCode/100 != 2 {
		return dreamLLMResult{}, fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, clipStr(strings.TrimSpace(string(data)), 300))
	}
	if strings.EqualFold(mc.APIProtocol, ProtocolAnthropicMessages) {
		var parsed struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Usage struct {
				InputTokens  int64 `json:"input_tokens"`
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			return dreamLLMResult{}, fmt.Errorf("decode anthropic response: %w", err)
		}
		var out strings.Builder
		for _, c := range parsed.Content {
			if c.Type == "text" {
				out.WriteString(c.Text)
			}
		}
		return dreamLLMResult{Content: out.String(), InputTokens: parsed.Usage.InputTokens, OutputTokens: parsed.Usage.OutputTokens}, nil
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return dreamLLMResult{}, fmt.Errorf("decode openai response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return dreamLLMResult{}, fmt.Errorf("LLM returned empty choices")
	}
	return dreamLLMResult{
		Content:      parsed.Choices[0].Message.Content,
		InputTokens:  parsed.Usage.PromptTokens,
		OutputTokens: parsed.Usage.CompletionTokens,
	}, nil
}
