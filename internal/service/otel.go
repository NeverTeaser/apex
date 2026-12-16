package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type (
	otlpAnyValue struct {
		StringValue *string  `json:"stringValue,omitempty"`
		IntValue    *string  `json:"intValue,omitempty"`
		DoubleValue *float64 `json:"doubleValue,omitempty"`
	}
	otlpKeyValue struct {
		Key   string       `json:"key"`
		Value otlpAnyValue `json:"value"`
	}
	otlpStatus struct {
		Code    int    `json:"code"` // 0=UNSET, 1=OK, 2=ERROR
		Message string `json:"message,omitempty"`
	}
	otlpSpan struct {
		TraceID           string         `json:"traceId"`
		SpanID            string         `json:"spanId"`
		ParentSpanID      string         `json:"parentSpanId,omitempty"`
		Name              string         `json:"name"`
		Kind              int            `json:"kind"` // 1=INTERNAL, 2=SERVER, 3=CLIENT
		StartTimeUnixNano string         `json:"startTimeUnixNano"`
		EndTimeUnixNano   string         `json:"endTimeUnixNano"`
		Attributes        []otlpKeyValue `json:"attributes,omitempty"`
		Status            otlpStatus     `json:"status"`
	}
)

func otlpStrAttr(k, v string) otlpKeyValue {
	return otlpKeyValue{Key: k, Value: otlpAnyValue{StringValue: &v}}
}
func otlpIntAttr(k string, v int64) otlpKeyValue {
	s := strconv.FormatInt(v, 10)
	return otlpKeyValue{Key: k, Value: otlpAnyValue{IntValue: &s}}
}
func otlpFloatAttr(k string, v float64) otlpKeyValue {
	return otlpKeyValue{Key: k, Value: otlpAnyValue{DoubleValue: &v}}
}

func otlpIDHex(seed string, nBytes int) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:nBytes])
}

func parseOTLPHeaders(raw string) map[string]string {
	out := map[string]string{}
	for pair := range strings.SplitSeq(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if u, err := url.QueryUnescape(v); err == nil {
			v = u
		}
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func otlpTracesURL(endpoint string) string {
	ep := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if ep == "" {
		return ""
	}
	if strings.HasSuffix(ep, "/v1/traces") {
		return ep
	}
	return ep + "/v1/traces"
}

func buildOTLPTracePayload(serviceName string, run domain.AgentRun, events []domain.RunEventRecord) map[string]any {
	traceSeed := defaultStr(run.TraceID, run.ID)
	traceID := otlpIDHex("trace:"+traceSeed, 16)
	rootSpanID := otlpIDHex("run:"+run.ID, 8)
	parentSpanID := ""
	if pid := strings.TrimSpace(run.ParentRunID); pid != "" && pid != run.ID {
		parentSpanID = otlpIDHex("run:"+pid, 8)
	}

	startAt := nonZeroTime(run.CreatedAt, time.Now().UTC())
	endAt := ptrOr(run.FinishedAt, startAt.Add(time.Duration(max(int64(1), run.DurationMs))*time.Millisecond))
	if endAt.Before(startAt) {
		endAt = startAt
	}

	rootAttrs := []otlpKeyValue{
		otlpStrAttr("apex.run_id", run.ID),
		otlpStrAttr("apex.tenant", run.Atespace),
		otlpStrAttr("apex.task", run.TaskName),
		otlpStrAttr("apex.runner", run.Runner),
		otlpStrAttr("apex.source", run.Source),
		otlpStrAttr("apex.status", run.Status),
		otlpIntAttr("gen_ai.usage.input_tokens", run.InputTokens),
		otlpIntAttr("gen_ai.usage.output_tokens", run.OutputTokens),
		otlpIntAttr("apex.first_token_ms", run.FirstTokenMs),
		otlpIntAttr("apex.tool_call_count", int64(run.ToolCallCount)),
	}
	if run.Model != "" {
		rootAttrs = append(rootAttrs, otlpStrAttr("gen_ai.request.model", run.Model))
	}
	if run.SmartAgentID != "" {
		rootAttrs = append(rootAttrs, otlpStrAttr("apex.smart_agent_id", run.SmartAgentID))
	}
	if run.EstimatedCost > 0 {
		rootAttrs = append(rootAttrs, otlpFloatAttr("apex.estimated_cost", run.EstimatedCost))
	}

	rootStatus := otlpStatus{Code: 1}
	if run.Status == "failed" || run.Status == "canceled" {
		rootStatus = otlpStatus{Code: 2, Message: run.ErrorMessage}
	}

	childTraceSpans := buildTraceSpans(run, events, nil)
	spans := make([]otlpSpan, 0, 1+len(childTraceSpans))
	spans = append(spans, otlpSpan{
		TraceID:           traceID,
		SpanID:            rootSpanID,
		ParentSpanID:      parentSpanID,
		Name:              "agent.run " + run.TaskName,
		Kind:              2, // SPAN_KIND_SERVER
		StartTimeUnixNano: strconv.FormatInt(startAt.UnixNano(), 10),
		EndTimeUnixNano:   strconv.FormatInt(endAt.UnixNano(), 10),
		Attributes:        rootAttrs,
		Status:            rootStatus,
	})

	for _, sp := range childTraceSpans {
		sAt := nonZeroTime(sp.StartAt, startAt)
		eAt := nonZeroTime(sp.EndAt, sAt.Add(time.Duration(max(int64(0), sp.DurationMs))*time.Millisecond))
		if eAt.Before(sAt) {
			eAt = sAt
		}
		st := otlpStatus{Code: 1}
		if sp.Status == "error" || sp.Status == "failed" {
			st = otlpStatus{Code: 2}
		}
		spans = append(spans, otlpSpan{
			TraceID:           traceID,
			SpanID:            otlpIDHex("span:"+run.ID+":"+sp.ID, 8),
			ParentSpanID:      rootSpanID,
			Name:              sp.Kind + ": " + sp.Name,
			Kind:              1, // SPAN_KIND_INTERNAL
			StartTimeUnixNano: strconv.FormatInt(sAt.UnixNano(), 10),
			EndTimeUnixNano:   strconv.FormatInt(eAt.UnixNano(), 10),
			Attributes: []otlpKeyValue{
				otlpStrAttr("apex.span.kind", sp.Kind),
				otlpStrAttr("apex.span.name", sp.Name),
				otlpIntAttr("apex.span.duration_ms", sp.DurationMs),
			},
			Status: st,
		})
	}

	return map[string]any{
		"resourceSpans": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []otlpKeyValue{
						otlpStrAttr("service.name", defaultStr(serviceName, "apex-hub")),
					},
				},
				"scopeSpans": []any{
					map[string]any{
						"scope": map[string]any{"name": "apex-agent-hub", "version": "1.0.0"},
						"spans": spans,
					},
				},
			},
		},
	}
}

func (s *HubService) ExportRunOTLPAsync(run *domain.AgentRun, events []domain.RunEventRecord) {
	if run == nil {
		return
	}
	targetURL := otlpTracesURL(s.cfg.OTLPEndpoint)
	if targetURL == "" {
		return
	}
	runCopy := *run
	evCopy := append([]domain.RunEventRecord(nil), events...)
	headers := parseOTLPHeaders(s.cfg.OTLPHeaders)
	svcName := s.cfg.OTLPServiceName

	s.goBackground(func() {
		withTimeout(context.Background(), 5*time.Second, func(ctx context.Context) {
			payload := buildOTLPTracePayload(svcName, runCopy, evCopy)
			body, err := json.Marshal(payload)
			if err != nil {
				s.metrics.ObserveOTLPExport(false)
				return
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
			if err != nil {
				s.metrics.ObserveOTLPExport(false)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			client := s.httpClient
			if client == nil {
				client = http.DefaultClient
			}
			resp, err := client.Do(req)
			if err != nil {
				s.metrics.ObserveOTLPExport(false)
				s.log.Warn("OTLP trace export failed", "run_id", runCopy.ID, "endpoint", targetURL, "error", err)
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			ok := resp.StatusCode/100 == 2
			s.metrics.ObserveOTLPExport(ok)
			if !ok {
				s.log.Warn("OTLP trace export non-2xx", "run_id", runCopy.ID, "endpoint", targetURL, "status", resp.StatusCode)
			}
		})
	})
}
