package acp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (p *acpProcess) writeJSON(v any) error {
	buf := encodeBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v) // appends '\n' directly without intermediate slice copy
	if err != nil {
		encodeBufPool.Put(buf)
		return err
	}
	p.writeMu.Lock()
	if p.stdinBuf != nil {
		_, err = p.stdinBuf.Write(buf.Bytes())
		if err == nil {
			err = p.stdinBuf.Flush()
		}
	} else {
		_, err = p.stdin.Write(buf.Bytes())
	}
	p.writeMu.Unlock()
	if buf.Cap() <= 64*1024 {
		encodeBufPool.Put(buf)
	}
	return err
}

func (p *acpProcess) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := p.nextID.Add(1)
	ch := make(chan rpcResponse, 1)
	p.pendMu.Lock()
	select {
	case <-p.done:
		p.pendMu.Unlock()
		return nil, fmt.Errorf("acp subprocess exited: %w", cmp.Or(p.exitErr, io.EOF))
	default:
		p.pending[id] = ch
	}
	p.pendMu.Unlock()

	cleanup := func() {
		p.pendMu.Lock()
		delete(p.pending, id)
		p.pendMu.Unlock()
	}

	if err := p.writeJSON(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		cleanup()
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("acp subprocess exited while awaiting %s: %w", method, cmp.Or(p.exitErr, io.EOF))
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("acp rpc %s error (%d): %s", method, resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	case <-p.done:
		cleanup()
		return nil, fmt.Errorf("acp subprocess exited while awaiting %s: %w", method, cmp.Or(p.exitErr, io.EOF))
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	}
}

func (p *acpProcess) notify(method string, params any) error {
	return p.writeJSON(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
}

func (p *acpProcess) replyResult(rawID json.RawMessage, result any) {
	_ = p.writeJSON(rpcReplyResult{JSONRPC: "2.0", ID: rawID, Result: result})
}

func (p *acpProcess) replyError(rawID json.RawMessage, code int, msg string) {
	_ = p.writeJSON(rpcReplyError{JSONRPC: "2.0", ID: rawID, Error: rpcError{Code: code, Message: msg}})
}

func (p *acpProcess) readLoop(stdout io.Reader) {
	defer func() {
		p.exitErr = p.cmd.Wait()
		if p.procCancel != nil {
			p.procCancel()
		}
		p.pendMu.Lock()
		for id, ch := range p.pending {
			close(ch)
			delete(p.pending, id)
		}
		p.pendMu.Unlock()
		close(p.done)
	}()

	br := bufio.NewReaderSize(stdout, 128*1024)
	for {
		line, err := br.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var env rpcEnvelope
			if json.Unmarshal(trimmed, &env) == nil {
				p.dispatchEnvelope(env)
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *acpProcess) dispatchEnvelope(env rpcEnvelope) {
	// 1. Response to one of our outgoing requests (has id, no method).
	if env.Method == "" && len(env.ID) > 0 {
		var id int64
		if json.Unmarshal(env.ID, &id) == nil {
			p.pendMu.Lock()
			ch := p.pending[id]
			delete(p.pending, id)
			p.pendMu.Unlock()
			if ch != nil {
				ch <- rpcResponse{Result: env.Result, Error: env.Error}
			}
		}
		return
	}
	// 2. Notification from agent (has method, no id).
	if env.Method != "" && len(env.ID) == 0 {
		if env.Method == "session/update" {
			p.handleSessionUpdate(env.Params)
		}
		return
	}
	// 3. Reverse-direction request from agent (has both method and id).
	if env.Method != "" && len(env.ID) > 0 {
		go p.handleAgentRequest(env.ID, env.Method, env.Params)
	}
}

func (t *activeTurn) pushStream(isDelta bool, text string) {
	t.emitMu.Lock()
	if t.coalescer != nil {
		t.coalescer.PushString(isDelta, text)
	} else {
		evType := protocol.EventThinking
		if isDelta {
			evType = protocol.EventDelta
		}
		t.emit(protocol.BridgeEvent{ReqID: t.reqID, SessionID: t.sid, Runner: "acp", Type: evType, Content: text})
	}
	t.emitMu.Unlock()
}

func (t *activeTurn) flushAndEmit(ev protocol.BridgeEvent) {
	t.emitMu.Lock()
	if t.coalescer != nil {
		t.coalescer.FlushAll()
	}
	t.emit(ev)
	t.emitMu.Unlock()
}

func (t *activeTurn) flushStream() {
	t.emitMu.Lock()
	if t.coalescer != nil {
		t.coalescer.FlushAll()
	}
	t.emitMu.Unlock()
}
