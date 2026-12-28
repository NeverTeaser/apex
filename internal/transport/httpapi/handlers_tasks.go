package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type chatStreamParams struct {
	execCtx                                                               context.Context
	atespace, taskName, mappedSID, message, model, runnerLabel, wakingMsg string
	autoResume                                                            bool
	startOpts                                                             service.StartRunOptions
	downlink                                                              protocol.DownlinkMessage
	startPayload                                                          func(runID, traceID string) map[string]any
	errPayload                                                            func(runID string, err error) any
	transformEv                                                           func(ev protocol.BridgeEvent) protocol.BridgeEvent
}

func (s *Server) streamChatSSE(w http.ResponseWriter, r *http.Request, p chatStreamParams) {
	if err := s.svc.CheckRunQuota(p.execCtx, p.atespace); err != nil {
		writeDomainError(w, err)
		return
	}
	if err := s.svc.EnsureTaskExists(p.execCtx, p.atespace, p.taskName); err != nil {
		writeDomainError(w, err)
		return
	}
	flusher, ok := initSSE(w)
	if !ok {
		return
	}
	started, reqID := time.Now(), service.NewReqID()
	if err := s.svc.EnsureBridgeOnline(p.execCtx, p.atespace, p.taskName, p.mappedSID, p.autoResume, func() {
		sendSSE(w, flusher, "status", map[string]any{"req_id": reqID, "message": p.wakingMsg})
	}); err != nil {
		sendSSE(w, flusher, "error", p.errPayload(reqID, err))
		return
	}
	p.startOpts.RunID = reqID
	if p.startOpts.TeamID != "" && p.startOpts.Source != domain.RunSourceCollab {
		_, _ = s.svc.PostTeamBoard(p.execCtx, p.startOpts.TeamID, domain.TeamBoardMessage{SessionID: p.startOpts.SessionID, Kind: "goal", From: "user", To: p.taskName, Content: p.message})
	}
	traceID := s.svc.StartRunWithOptions(p.execCtx, p.startOpts)
	sendSSE(w, flusher, "run_started", p.startPayload(reqID, traceID))

	p.downlink.ReqID, p.downlink.TraceID = reqID, traceID
	s.svc.EnrichDownlinkForSession(p.execCtx, p.atespace, p.taskName, p.mappedSID, &p.downlink)
	evCh, cleanup, err := s.svc.OpenRunRequest(p.execCtx, p.atespace, p.taskName, p.downlink)
	if err != nil {
		s.svc.FailOrphanedRun(p.execCtx, reqID, err.Error())
		sendSSE(w, flusher, "error", p.errPayload(reqID, err))
		return
	}
	defer cleanup()

	var tb *service.TurnBuilder
	if !s.svc.HasMetadataStore() {
		tb = service.NewTurnBuilder(p.runnerLabel)
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-evCh:
			if tb != nil {
				tb.Apply(ev)
			}
			out := ev
			if p.transformEv != nil {
				out = p.transformEv(ev)
			}
			if out.Seq > 0 {
				b, _ := json.Marshal(out)
				fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", out.Seq, ev.Type, b)
				flusher.Flush()
			} else {
				sendSSE(w, flusher, ev.Type, out)
			}
			if ev.Type == protocol.EventDone || ev.Type == protocol.EventError {
				if tb != nil {
					s.svc.SaveTurnBackground(p.atespace, p.taskName, p.mappedSID, p.message, started, tb.Build(time.Now().UTC()))
				}
				return
			}
		}
	}
}

func (s *Server) streamRunEvents(w http.ResponseWriter, r *http.Request, runID string, afterSeq int) {
	afterSeq = max(0, afterSeq)
	if hdr := strings.TrimSpace(r.Header.Get("Last-Event-ID")); hdr != "" {
		if parsed, err := strconv.Atoi(hdr); err == nil && parsed > afterSeq {
			afterSeq = parsed
		}
	}
	run, err := s.svc.GetRun(r.Context(), runID)
	if err != nil {
		writeRPCDomainError(w, err)
		return
	}
	flusher, ok := initSSE(w)
	if !ok {
		return
	}
	// Subscribe BEFORE initial DB catch-up so zero live events can slip between DB read and subscription.
	liveCh, unsub := s.svc.Hub().SubscribeRun(runID)
	defer unsub()
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sendEvent := func(rec domain.RunEventRecord) bool {
		if rec.Seq > 0 && rec.Seq <= afterSeq {
			return false
		}
		ev := rec.Event
		ev.Seq = rec.Seq
		meta := maps.Clone(ev.Meta)
		if meta == nil {
			meta = map[string]any{}
		}
		meta["seq"] = rec.Seq
		ev.Meta = meta
		b, _ := json.Marshal(ev)
		fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", rec.Seq, ev.Type, b)
		flusher.Flush()
		afterSeq = max(afterSeq, rec.Seq)
		return rec.EventType == protocol.EventDone || rec.EventType == protocol.EventError
	}
	flushPending := func() bool {
		if records, lerr := s.svc.ListRunEvents(r.Context(), runID, afterSeq); lerr == nil {
			for _, rec := range records {
				if sendEvent(rec) {
					return true
				}
			}
		}
		if cur, gerr := s.svc.GetRun(r.Context(), runID); gerr == nil && cur != nil && cur.Status != "running" {
			return true
		}
		if s.svc.CheckStaleRun(r.Context(), runID) {
			if tail, terr := s.svc.ListRunEvents(r.Context(), runID, afterSeq); terr == nil {
				for _, rec := range tail {
					sendEvent(rec)
				}
			}
			return true
		}
		return false
	}
	if flushPending() || run.Status != "running" {
		return
	}
	fallback := time.NewTicker(15 * time.Second)
	defer fallback.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case rec := <-liveCh:
			if sendEvent(rec) {
				return
			}
		case <-fallback.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
			if flushPending() {
				return
			}
		}
	}
}
