package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func emit(ev map[string]any) {
	b, _ := json.Marshal(ev)
	fmt.Println(string(b))
}

func main() {
	prompt := os.Getenv("AGENT_PROMPT")
	baseURL := strings.TrimRight(os.Getenv("AI_BASE_URL"), "/")
	model := os.Getenv("AI_MODEL")
	apiKey := os.Getenv("OPENAI_API_KEY") // "placeholder" — replaced outside sandbox by AX Gateway

	emit(map[string]any{"type": "thinking", "content": "正在调用企业 AI 网关处理请求..."})

	body, _ := json.Marshal(map[string]any{
		"model":    model,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "call AI gateway failed: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || len(result.Choices) == 0 {
		fmt.Fprintf(os.Stderr, "invalid AI gateway response (HTTP %d)\n", resp.StatusCode)
		os.Exit(1)
	}
	answer := result.Choices[0].Message.Content

	// Persist deliverable to /workspace/outputs/ — automatically synced to MinIO!
	_ = os.MkdirAll("/workspace/outputs", 0o750)
	outPath := filepath.Join("/workspace/outputs", "result.md")
	_ = os.WriteFile(outPath, []byte("# Go Custom Agent Result\n\n"+answer+"\n"), 0o600)

	emit(map[string]any{"type": "delta", "content": answer})
}
