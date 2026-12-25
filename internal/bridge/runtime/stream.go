package runtime

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	StreamCoalescer struct {
		reqID, sid, runner   string
		emit                 EmitFunc
		delta, think         []byte
		lastDelta, lastThink time.Time
	}
	TurnUsageAccumulator struct {
		Model                                                        string
		InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
		LLMCalls                                                     int
	}
	WireUsage struct {
		Input, Output, CacheRead, CacheWrite int64
		InputTokens                          int64 `json:"input_tokens"`
		PromptTokens                         int64 `json:"prompt_tokens"`
		OutputTokens                         int64 `json:"output_tokens"`
		CompletionTokens                     int64 `json:"completion_tokens"`
		CacheReadSnake                       int64 `json:"cache_read"`
		CacheReadTokens                      int64 `json:"cache_read_tokens"`
		CacheReadInputTokens                 int64 `json:"cache_read_input_tokens"`
		CacheWriteSnake                      int64 `json:"cache_write"`
		CacheWriteTokens                     int64 `json:"cache_write_tokens"`
		CacheCreationInputTokens             int64 `json:"cache_creation_input_tokens"`
		PromptTokensDetails                  *struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		InputTokensDetails *struct {
			CachedTokens     int64 `json:"cached_tokens"`
			CacheWriteTokens int64 `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
	}
)

var sseBufPool = sync.Pool{New: func() any { b := make([]byte, 64*1024); return &b }}

func NewStreamCoalescer(reqID, sid, runner string, emit EmitFunc) *StreamCoalescer {
	now := time.Now()
	return &StreamCoalescer{reqID: reqID, sid: sid, runner: runner, emit: emit, lastDelta: now, lastThink: now}
}

func (c *StreamCoalescer) Flush(isDelta, force bool) {
	buf, last := If(isDelta, &c.delta, &c.think), If(isDelta, &c.lastDelta, &c.lastThink)
	if len(*buf) > 0 && (force || len(*buf) >= If(isDelta, 64, 512) || time.Since(*last) >= If(isDelta, 80*time.Millisecond, 100*time.Millisecond)) {
		c.emit(protocol.BridgeEvent{ReqID: c.reqID, Type: If(isDelta, protocol.EventDelta, protocol.EventThinking), Content: string(*buf), SessionID: c.sid, Runner: c.runner})
		*buf, *last = (*buf)[:0], time.Now()
	}
}

func (c *StreamCoalescer) Push(isDelta bool, p []byte) {
	c.Flush(!isDelta, true)
	if isDelta {
		c.delta = append(c.delta, p...)
	} else {
		c.think = append(c.think, p...)
	}
	c.Flush(isDelta, false)
}

func (c *StreamCoalescer) PushString(isDelta bool, s string) {
	c.Flush(!isDelta, true)
	if isDelta {
		c.delta = append(c.delta, s...)
	} else {
		c.think = append(c.think, s...)
	}
	c.Flush(isDelta, false)
}

func (c *StreamCoalescer) FlushAll() { c.Flush(false, true); c.Flush(true, true) }

func (u *TurnUsageAccumulator) AddUsage(model string, inTok, outTok, cr, cw int64) {
	u.Model = cmp.Or(strings.TrimSpace(model), u.Model)
	if inTok > 0 || outTok > 0 || cr > 0 || cw > 0 {
		u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.LLMCalls = u.InputTokens+inTok, u.OutputTokens+outTok, u.CacheReadTokens+cr, u.CacheWriteTokens+cw, u.LLMCalls+1
	}
}

func (w *WireUsage) Record(u *TurnUsageAccumulator, model string) {
	if w == nil || u == nil {
		return
	}
	var cached, cacheWrite int64
	if w.PromptTokensDetails != nil {
		cached = w.PromptTokensDetails.CachedTokens
	}
	if w.InputTokensDetails != nil {
		cached = cmp.Or(cached, w.InputTokensDetails.CachedTokens)
		cacheWrite = w.InputTokensDetails.CacheWriteTokens
	}
	u.AddUsage(model, max(0, cmp.Or(w.Input, w.InputTokens, w.PromptTokens)), max(0, cmp.Or(w.Output, w.OutputTokens, w.CompletionTokens)), max(0, cmp.Or(w.CacheRead, w.CacheReadSnake, w.CacheReadTokens, w.CacheReadInputTokens, cached)), max(0, cmp.Or(w.CacheWrite, w.CacheWriteSnake, w.CacheWriteTokens, w.CacheCreationInputTokens, cacheWrite)))
}

func (u *TurnUsageAccumulator) AddFromOMPMessage(obj map[string]any) {
	msg, _ := obj["message"].(map[string]any)
	if role, _ := msg["role"].(string); obj["type"] != "message_end" || msg == nil || (role != "" && role != "assistant") {
		return
	}
	model, _ := msg["model"].(string)
	var w WireUsage
	if b, _ := json.Marshal(msg["usage"]); json.Unmarshal(b, &w) == nil {
		w.Record(u, model)
	}
	u.Model = cmp.Or(strings.TrimSpace(model), u.Model)
}

func (u *TurnUsageAccumulator) ToDoneMeta(fallbackModel string) map[string]any {
	meta := map[string]any{}
	if m := cmp.Or(strings.TrimSpace(u.Model), strings.TrimSpace(fallbackModel)); m != "" {
		meta["model"] = m
	}
	if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens > 0 {
		meta["input_tokens"], meta["output_tokens"] = u.InputTokens, u.OutputTokens
		for k, v := range map[string]any{"cache_read_tokens": u.CacheReadTokens, "cache_write_tokens": u.CacheWriteTokens, "llm_calls": u.LLMCalls} {
			if fmt.Sprint(v) != "0" {
				meta[k] = v
			}
		}
	}
	return If[map[string]any](len(meta) > 0, meta, nil)
}

func ReadLinesUnlimited(r io.Reader, maxKeep int, onLine func(line []byte, oversized bool)) error {
	lim := maxKeep
	if lim <= 0 {
		lim = 16 << 20
	}
	br, buf, over := bufio.NewReaderSize(r, 64*1024), []byte(nil), false
	for {
		part, isPfx, err := br.ReadLine()
		if !over && len(buf)+len(part) <= lim {
			buf = append(buf, part...)
		} else if !over {
			over, buf = true, buf[:0]
		}
		if !isPfx {
			if err == nil || len(buf) > 0 || over {
				onLine(buf, over)
			}
			if buf, over = buf[:0], false; err != nil {
				return If[error](err == io.EOF, nil, err)
			}
		}
	}
}

func ScanSSE(body io.Reader, onData func(ev, data []byte) bool) error {
	bp := sseBufPool.Get().(*[]byte)
	defer sseBufPool.Put(bp)
	sc := bufio.NewScanner(body)
	sc.Buffer(*bp, 4<<20)
	var ev []byte
	for sc.Scan() {
		if l := bytes.TrimRight(sc.Bytes(), "\r"); len(l) == 0 {
			ev = ev[:0]
		} else if v, ok := bytes.CutPrefix(l, []byte("event:")); ok {
			ev = append(ev[:0], bytes.TrimSpace(v)...)
		} else if v, ok := bytes.CutPrefix(l, []byte("data:")); ok && len(bytes.TrimSpace(v)) > 0 && !onData(ev, bytes.TrimSpace(v)) {
			break
		}
	}
	return sc.Err()
}

func DoHTTP(ctx context.Context, cli *http.Client, method, u string, hdr map[string]string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, If[io.Reader](body != nil, bytes.NewReader(body), nil))
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	return cli.Do(req)
}

func ReadHTTP(ctx context.Context, cli *http.Client, method, u string, hdr map[string]string, body []byte, maxBytes int64) ([]byte, int, error) {
	resp, err := DoHTTP(ctx, cli, method, u, hdr, body)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	return b, resp.StatusCode, err
}

func PostWithRetry(ctx context.Context, cli *http.Client, u string, hdr map[string]string, body []byte, maxAttempts int, timeout, initDelay, maxDelay time.Duration) (*http.Response, error) {
	dl, lastErr := If(timeout > 0, time.Now().Add(timeout), time.Time{}), error(nil)
	for i, delay := 0, initDelay; maxAttempts <= 0 || i < maxAttempts; i++ {
		resp, err := DoHTTP(ctx, cli, http.MethodPost, u, hdr, body)
		if err == nil && resp.StatusCode < 500 {
			return resp, nil
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if lastErr = err; (!dl.IsZero() && time.Now().After(dl)) || ctx.Err() != nil || (maxAttempts > 0 && i+1 >= maxAttempts) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
			delay = min(delay*2, maxDelay)
		}
	}
	return nil, lastErr
}

func NewIPv4PreferredTransport() *http.Transport {
	d, tr := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}, http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, netw, addr string) (net.Conn, error) {
		if netw == "tcp" {
			if c, err := d.DialContext(ctx, "tcp4", addr); err == nil {
				return c, nil
			}
		}
		return d.DialContext(ctx, netw, addr)
	}
	return tr
}

// NewBridgeHTTPTransport returns an IPv4-preferred HTTP/1.1 transport with short idle eviction
// so sandbox-to-control-plane uplinks do not stall on AAAA DNS lookups or Envoy idle closes.
func NewBridgeHTTPTransport() *http.Transport {
	tr := NewIPv4PreferredTransport()
	tr.MaxIdleConnsPerHost = 16
	tr.IdleConnTimeout = 20 * time.Second
	tr.ForceAttemptHTTP2 = false
	return tr
}
