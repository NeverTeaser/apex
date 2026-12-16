package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *HubService) DispatchRunCallbacks(run *domain.AgentRun) {
	if run == nil {
		return
	}
	event := webhookEventAliases[strings.ToLower(strings.TrimSpace(run.Status))]
	if event == "" {
		return
	}
	durMs := run.DurationMs
	if durMs == 0 && !run.CreatedAt.IsZero() {
		durMs = max(int64(0), ptrOr(run.FinishedAt, time.Now()).Sub(run.CreatedAt).Milliseconds())
	}
	basePayload := domain.WebhookPayload{Event: event, Timestamp: time.Now().UTC().Format(time.RFC3339), Tenant: run.Atespace, Task: run.TaskName, TeamID: run.TeamID, RunID: run.ID, SessionID: run.SessionID, Runner: run.Runner, Status: run.Status, Prompt: run.Prompt, Content: run.Content, Artifacts: nonNil(run.Artifacts), DurationMs: durMs, Error: run.ErrorMessage}
	s.dispatchWebhookTargets(run.Atespace, run.TaskName, run.ID, event, run.CallbackURL, run.CallbackSecret, run.CallbackHeaders, basePayload)
}

func (s *HubService) DispatchApprovalCallback(ap domain.ToolApproval, run *domain.AgentRun) {
	if strings.TrimSpace(ap.ID) == "" {
		return
	}
	event := domain.WebhookEventApprovalRequested
	basePayload := domain.WebhookPayload{
		Event:      event,
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		Tenant:     ap.Atespace,
		Task:       ap.TaskName,
		RunID:      ap.RunID,
		Status:     "waiting_approval",
		ApprovalID: ap.ID,
		ToolName:   ap.ToolName,
		ToolInput:  ap.ToolInput,
		ExpiresAt:  ap.ExpiresAt.UTC().Format(time.RFC3339),
	}
	var cbURL, cbSecret string
	var cbHeaders map[string]string
	if run != nil {
		basePayload.TeamID = run.TeamID
		basePayload.SessionID = run.SessionID
		basePayload.Runner = run.Runner
		basePayload.Prompt = run.Prompt
		cbURL, cbSecret, cbHeaders = run.CallbackURL, run.CallbackSecret, run.CallbackHeaders
	}
	s.dispatchWebhookTargets(ap.Atespace, ap.TaskName, ap.RunID, event, cbURL, cbSecret, cbHeaders, basePayload)
}

func (s *HubService) dispatchWebhookTargets(atespace, taskName, runID, event, callbackURL, callbackSecret string, callbackHeaders map[string]string, basePayload domain.WebhookPayload) {
	var targets []webhookTarget
	if u := strings.TrimSpace(callbackURL); u != "" {
		targets = append(targets, webhookTarget{TenantID: atespace, RunID: runID, TaskName: taskName, URL: u, Secret: callbackSecret, Headers: callbackHeaders})
	}
	if s.meta != nil {
		withTimeout(context.Background(), 5*time.Second, func(qCtx context.Context) {
			if hooks, err := s.meta.ListWebhooks(qCtx, atespace); err == nil {
				for _, w := range hooks {
					appendIf(&targets, w.Enabled && strings.TrimSpace(w.URL) != "" && (w.TaskName == "" || w.TaskName == "*" || w.TaskName == taskName) && slices.ContainsFunc(w.Events, func(e string) bool { return e == "*" || strings.EqualFold(e, event) }), webhookTarget{TenantID: w.TenantID, WebhookID: w.ID, RunID: runID, TaskName: taskName, URL: w.URL, Secret: w.Secret, Headers: w.Headers})
				}
			}
		})
	}
	if len(targets) == 0 {
		return
	}
	if s.outboxWorkerRunning.Load() {
		if osStore, ok := s.meta.(webhookOutboxStore); ok {
			enqueued := 0
			for _, target := range targets {
				rawPayload, _ := json.Marshal(basePayload)
				item := domain.WebhookOutboxItem{
					ID:            "obx-" + strings.TrimPrefix(NewReqID(), "req-"),
					TenantID:      target.TenantID,
					WebhookID:     target.WebhookID,
					RunID:         target.RunID,
					TaskName:      target.TaskName,
					Event:         basePayload.Event,
					URL:           target.URL,
					Secret:        target.Secret,
					Headers:       target.Headers,
					Payload:       rawPayload,
					MaxAttempts:   5,
					Status:        "pending",
					NextAttemptAt: time.Now().UTC(),
				}
				withTimeout(context.Background(), 3*time.Second, func(ectx context.Context) {
					if err := osStore.EnqueueWebhookOutbox(ectx, item); err != nil {
						s.warnErr("enqueue webhook outbox failed; falling back to inline delivery", err, "url", target.URL)
						tgt := target
						s.goBackground(func() {
							withTimeout(context.Background(), 60*time.Second, func(bgCtx context.Context) { s.deliverWebhook(bgCtx, tgt, basePayload, 3) })
						})
					} else {
						enqueued++
					}
				})
			}
			if enqueued > 0 {
				s.wakeWebhookOutbox()
			}
			return
		}
	}
	for _, target := range targets {
		tgt := target
		s.goBackground(func() {
			withTimeout(context.Background(), 60*time.Second, func(bgCtx context.Context) { s.deliverWebhook(bgCtx, tgt, basePayload, 3) })
		})
	}
}

func (s *HubService) wakeWebhookOutbox() {
	if s.outboxWake == nil {
		return
	}
	select {
	case s.outboxWake <- struct{}{}:
	default:
	}
}

// StartWebhookWorker polls and delivers durable webhook_outbox jobs across pod restarts and multiple replicas.
func (s *HubService) StartWebhookWorker(ctx context.Context) {
	osStore, ok := s.meta.(webhookOutboxStore)
	if !ok {
		return
	}
	s.outboxWorkerRunning.Store(true)
	defer s.outboxWorkerRunning.Store(false)

	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	recoverTick := time.NewTicker(time.Minute)
	defer recoverTick.Stop()

	// Process any pending items surviving a previous crash immediately on boot.
	s.ProcessWebhookOutboxBatch(ctx, osStore)

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.outboxWake:
			s.ProcessWebhookOutboxBatch(ctx, osStore)
		case <-poll.C:
			s.ProcessWebhookOutboxBatch(ctx, osStore)
		case <-recoverTick.C:
			withTimeout(ctx, 5*time.Second, func(rctx context.Context) {
				if n, err := osStore.RecoverStaleWebhookOutbox(rctx, time.Now().UTC().Add(-2*time.Minute)); err == nil && n > 0 {
					s.log.Warn("recovered stale webhook outbox jobs", "count", n)
					s.wakeWebhookOutbox()
				}
			})
		}
	}
}

func (s *HubService) outboxRetryDelay(attempt int) time.Duration {
	if len(s.webhookBackoffs) > 0 {
		idx := min(max(0, attempt), len(s.webhookBackoffs)-1)
		if d := s.webhookBackoffs[idx]; d > 0 {
			return d
		}
		return time.Millisecond
	}
	schedule := []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	return schedule[min(max(0, attempt-1), len(schedule)-1)]
}

func (s *HubService) ProcessWebhookOutboxBatch(ctx context.Context, osStore webhookOutboxStore) int {
	if osStore == nil || ctx.Err() != nil {
		return 0
	}
	var items []domain.WebhookOutboxItem
	withTimeout(ctx, 5*time.Second, func(cctx context.Context) {
		var err error
		if items, err = osStore.ClaimDueWebhookOutbox(cctx, 20); err != nil && ctx.Err() == nil {
			s.warnErr("claim webhook outbox failed", err)
		}
	})
	for _, item := range items {
		var payload domain.WebhookPayload
		if err := json.Unmarshal(item.Payload, &payload); err != nil {
			payload = domain.WebhookPayload{Event: item.Event, Tenant: item.TenantID, Task: item.TaskName, RunID: item.RunID, Timestamp: time.Now().UTC().Format(time.RFC3339)}
		}
		tgt := webhookTarget{TenantID: item.TenantID, WebhookID: item.WebhookID, RunID: item.RunID, TaskName: item.TaskName, URL: item.URL, Secret: item.Secret, Headers: item.Headers}
		var dlv domain.WebhookDelivery
		withTimeout(ctx, 20*time.Second, func(dctx context.Context) {
			dlv = s.deliverWebhookAttempt(dctx, tgt, payload, item.Attempts, false)
		})
		if dlv.Status == "succeeded" {
			s.persistDeliveryRecord(dlv)
			withTimeout(context.Background(), 3*time.Second, func(uctx context.Context) {
				s.warnErr("complete webhook outbox failed", osStore.CompleteWebhookOutbox(uctx, item.ID, "succeeded", ""), "outbox_id", item.ID)
			})
			continue
		}
		nonRetryable := dlv.HTTPStatus >= 400 && dlv.HTTPStatus < 500 && dlv.HTTPStatus != 408 && dlv.HTTPStatus != 429
		if nonRetryable || item.Attempts >= max(1, item.MaxAttempts) {
			s.persistDeliveryRecord(dlv)
			withTimeout(context.Background(), 3*time.Second, func(uctx context.Context) {
				s.warnErr("fail webhook outbox failed", osStore.CompleteWebhookOutbox(uctx, item.ID, "failed", dlv.ErrorMessage), "outbox_id", item.ID)
			})
		} else {
			nextAt := time.Now().UTC().Add(s.outboxRetryDelay(item.Attempts))
			withTimeout(context.Background(), 3*time.Second, func(uctx context.Context) {
				s.warnErr("reschedule webhook outbox failed", osStore.RescheduleWebhookOutbox(uctx, item.ID, dlv.ErrorMessage, nextAt), "outbox_id", item.ID)
			})
		}
	}
	return len(items)
}

func (s *HubService) persistDeliveryRecord(dlv domain.WebhookDelivery) {
	if s.meta == nil {
		return
	}
	withTimeout(context.Background(), 5*time.Second, func(pCtx context.Context) {
		s.warnErr("persist webhook delivery failed", s.meta.CreateWebhookDelivery(pCtx, dlv), "delivery_id", dlv.ID)
	})
}

func (s *HubService) deliverWebhookAttempt(ctx context.Context, target webhookTarget, payload domain.WebhookPayload, attemptNum int, persist bool) domain.WebhookDelivery {
	deliveryID := "dlv-" + strings.TrimPrefix(NewReqID(), "req-")
	payload.DeliveryID = deliveryID
	body, _ := json.Marshal(payload)
	client, started := s.whClient, time.Now()
	if client == nil {
		client = defaultWebhookHTTPClient
	}
	ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	var httpStatus int
	var respBody, lastErr string
	var succeeded bool

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		lastErr = err.Error()
	} else {
		// INV-36b: Apply custom headers FIRST and disallow clobbering Apex security headers.
		for k, v := range target.Headers {
			if low := strings.ToLower(strings.TrimSpace(k)); low != "" && low != "host" && low != "content-length" && !strings.HasPrefix(low, "x-apex-") {
				req.Header.Set(k, v)
			}
		}
		for k, v := range map[string]string{"Content-Type": "application/json", "User-Agent": "Apex-Webhook/1.0", "X-Apex-Event": payload.Event, "X-Apex-Delivery": deliveryID, "X-Apex-Timestamp": ts} {
			req.Header.Set(k, v)
		}
		if target.Secret != "" {
			req.Header.Set("X-Apex-Signature-256", SignWebhookPayload(target.Secret, ts, body))
		}
		resp, derr := client.Do(req)
		if derr != nil {
			lastErr = derr.Error()
		} else {
			rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			httpStatus, respBody = resp.StatusCode, strings.TrimSpace(string(rawResp))
			if len(respBody) > 512 {
				respBody = respBody[:512] + "..."
			}
			if resp.StatusCode/100 == 2 {
				succeeded = true
			} else {
				lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
		}
	}
	s.metrics.ObserveWebhook(succeeded)
	if !succeeded {
		s.log.Warn("webhook delivery failed", "delivery_id", deliveryID, "url", target.URL, "event", payload.Event, "attempts", attemptNum, "http_status", httpStatus, "error", lastErr)
	}
	dlv := domain.WebhookDelivery{ID: deliveryID, TenantID: target.TenantID, WebhookID: target.WebhookID, RunID: target.RunID, TaskName: target.TaskName, Event: payload.Event, URL: target.URL, Status: pick(succeeded, "succeeded", "failed"), HTTPStatus: httpStatus, Attempts: attemptNum, ResponseBody: respBody, ErrorMessage: lastErr, Payload: json.RawMessage(body), DurationMs: time.Since(started).Milliseconds(), CreatedAt: time.Now().UTC()}
	if persist {
		s.persistDeliveryRecord(dlv)
	}
	return dlv
}

func (s *HubService) deliverWebhook(ctx context.Context, target webhookTarget, payload domain.WebhookPayload, maxAttempts int) domain.WebhookDelivery {
	deliveryID := "dlv-" + strings.TrimPrefix(NewReqID(), "req-")
	payload.DeliveryID = deliveryID
	body, _ := json.Marshal(payload)
	client, backoffs, started := s.whClient, s.webhookBackoffs, time.Now()
	if client == nil {
		client = defaultWebhookHTTPClient
	}
	if len(backoffs) == 0 {
		backoffs = []time.Duration{0, 2 * time.Second, 6 * time.Second}
	}
	var httpStatus, attempts int
	var respBody, lastErr, ts string
	var succeeded bool

retryLoop:
	for attempt := 1; attempt <= max(1, maxAttempts); attempt++ {
		if attempt > 1 {
			timer := time.NewTimer(backoffs[min(attempt-1, len(backoffs)-1)])
			select {
			case <-ctx.Done():
				timer.Stop()
				lastErr = ctx.Err().Error()
				break retryLoop
			case <-timer.C:
			}
		}
		attempts, ts = attempt, strconv.FormatInt(time.Now().UTC().Unix(), 10)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
		if err != nil {
			lastErr = err.Error()
			break
		}
		// INV-36b: Apply custom headers FIRST and disallow clobbering Apex security headers.
		for k, v := range target.Headers {
			if low := strings.ToLower(strings.TrimSpace(k)); low != "" && low != "host" && low != "content-length" && !strings.HasPrefix(low, "x-apex-") {
				req.Header.Set(k, v)
			}
		}
		for k, v := range map[string]string{"Content-Type": "application/json", "User-Agent": "Apex-Webhook/1.0", "X-Apex-Event": payload.Event, "X-Apex-Delivery": deliveryID, "X-Apex-Timestamp": ts} {
			req.Header.Set(k, v)
		}
		if target.Secret != "" {
			req.Header.Set("X-Apex-Signature-256", SignWebhookPayload(target.Secret, ts, body))
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr, httpStatus = err.Error(), 0
			continue
		}
		rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		httpStatus, respBody = resp.StatusCode, strings.TrimSpace(string(rawResp))
		if len(respBody) > 512 {
			respBody = respBody[:512] + "..."
		}
		if resp.StatusCode/100 == 2 {
			succeeded, lastErr = true, ""
			break
		}
		lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
			break
		}
	}
	s.metrics.ObserveWebhook(succeeded)
	if !succeeded {
		s.log.Warn("webhook delivery failed", "delivery_id", deliveryID, "url", target.URL, "event", payload.Event, "attempts", attempts, "http_status", httpStatus, "error", lastErr)
	}
	dlv := domain.WebhookDelivery{ID: deliveryID, TenantID: target.TenantID, WebhookID: target.WebhookID, RunID: target.RunID, TaskName: target.TaskName, Event: payload.Event, URL: target.URL, Status: pick(succeeded, "succeeded", "failed"), HTTPStatus: httpStatus, Attempts: attempts, ResponseBody: respBody, ErrorMessage: lastErr, Payload: json.RawMessage(body), DurationMs: time.Since(started).Milliseconds(), CreatedAt: time.Now().UTC()}
	s.persistDeliveryRecord(dlv)
	return dlv
}
