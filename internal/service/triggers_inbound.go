package service

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

// InboundHookOutcome describes the HTTP response produced by an inbound trigger webhook or IM callback.
type InboundHookOutcome struct {
	Challenge map[string]any            `json:"challenge,omitempty"`
	Result    *domain.TriggerFireResult `json:"result,omitempty"`
	Ignored   bool                      `json:"ignored,omitempty"`
	Message   string                    `json:"message,omitempty"`
}

// HandleInboundHook verifies signatures, handles IM URL challenges or approval button callbacks,
// and fires the target Agent trigger asynchronously.
func (s *HubService) HandleInboundHook(ctx context.Context, triggerID string, headers http.Header, body []byte) (InboundHookOutcome, error) {
	ts, err := s.triggerStore()
	if err != nil {
		return InboundHookOutcome{}, err
	}
	trg, err := ts.GetTrigger(ctx, strings.TrimSpace(triggerID))
	if err != nil {
		return InboundHookOutcome{}, errUp(err)
	}
	if trg == nil {
		return InboundHookOutcome{}, errNotFound("trigger %q not found", triggerID)
	}
	if trg.Kind == domain.TriggerKindCron {
		return InboundHookOutcome{}, errInvalid("cron trigger does not accept inbound webhook requests")
	}
	if !trg.Enabled {
		return InboundHookOutcome{Ignored: true, Message: "trigger is disabled"}, nil
	}

	var payload map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &payload)
	}
	if payload == nil {
		payload = map[string]any{}
	}

	// IM channel handshake (Feishu / Slack url_verification) before launching runs.
	if trg.Kind == domain.TriggerKindFeishu || trg.Kind == domain.TriggerKindSlack {
		if challenge := extractIMChallenge(payload); challenge != "" {
			if err := verifyIMChallengeAuth(*trg, headers, body, payload); err != nil {
				return InboundHookOutcome{}, err
			}
			return InboundHookOutcome{Challenge: map[string]any{"challenge": challenge}}, nil
		}
	}

	if err := verifyInboundSignature(*trg, headers, body, payload); err != nil {
		return InboundHookOutcome{}, err
	}

	// Support IM interactive approval button callbacks scoped strictly to the trigger's tenant and target agent.
	if isIMTriggerKind(trg.Kind) {
		if approvalID := strings.TrimSpace(strVal(payload["approval_id"])); approvalID != "" {
			if approved, ok := payload["approved"].(bool); ok {
				as, hasStore := s.meta.(toolApprovalStore)
				if !hasStore {
					return InboundHookOutcome{}, errUnavail("当前存储不支持工具审批")
				}
				ap, gerr := as.GetToolApproval(ctx, approvalID)
				if gerr != nil {
					return InboundHookOutcome{}, errUp(gerr)
				}
				if ap == nil {
					return InboundHookOutcome{}, errNotFound("审批请求不存在")
				}
				if !strings.EqualFold(ap.Atespace, trg.Atespace) || ap.TaskName != trg.TaskName {
					return InboundHookOutcome{}, errForbid("当前触发器无权审批其他租户或实例的工具请求")
				}
				actCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
					User:          domain.User{ID: defaultStr(trg.OwnerID, "im-bot"), Username: defaultStr(strVal(payload["sender"]), "im:"+trg.Kind), Role: "admin"},
					AuthType:      "trigger",
					TenantID:      trg.Atespace,
					AllowedAgents: []string{trg.TaskName},
				})
				if _, derr := s.DecideToolApproval(actCtx, approvalID, domain.ApprovalDecisionRequest{
					Approved: approved,
					Reason:   defaultStr(strVal(payload["reason"]), "decided via "+trg.Kind),
				}); derr != nil {
					return InboundHookOutcome{}, derr
				}
				return InboundHookOutcome{Message: "approval decision applied"}, nil
			}
		}
	}

	eventName, vars, threadKey, endUserID, ignore := parseInboundEvent(*trg, headers, payload)
	if ignore {
		return InboundHookOutcome{Ignored: true, Message: "event filtered out"}, nil
	}
	res, ferr := s.executeTrigger(ctx, *trg, eventName, vars, threadKey, endUserID)
	if ferr != nil {
		return InboundHookOutcome{}, ferr
	}
	return InboundHookOutcome{Result: &res, Message: res.Message}, nil
}

func extractIMChallenge(payload map[string]any) string {
	typ := strings.ToLower(strings.TrimSpace(strVal(payload["type"])))
	if typ == "url_verification" {
		return strings.TrimSpace(strVal(payload["challenge"]))
	}
	return ""
}

func isIMTriggerKind(kind string) bool {
	return kind == domain.TriggerKindFeishu || kind == domain.TriggerKindSlack || kind == domain.TriggerKindDingTalk
}

func verifyIMChallengeAuth(trg domain.AgentTrigger, headers http.Header, body []byte, payload map[string]any) error {
	secret := strings.TrimSpace(trg.Secret)
	if secret == "" {
		return errWrap(domain.ErrUnauthorized, "trigger webhook secret is not configured")
	}
	if verifyInboundSignature(trg, headers, body, payload) == nil {
		return nil
	}
	tok := strings.TrimSpace(strVal(payload["token"]))
	if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1 {
		return nil
	}
	return errWrap(domain.ErrUnauthorized, "invalid IM verification token")
}

func verifyInboundSignature(trg domain.AgentTrigger, headers http.Header, body []byte, payload map[string]any) error {
	secret := strings.TrimSpace(trg.Secret)
	if secret == "" {
		return errWrap(domain.ErrUnauthorized, "trigger webhook secret is not configured")
	}
	switch trg.Kind {
	case domain.TriggerKindGitHub:
		sig := strings.TrimSpace(headers.Get("X-Hub-Signature-256"))
		if !verifyHMACSHA256(secret, body, strings.TrimPrefix(sig, "sha256=")) {
			return errWrap(domain.ErrUnauthorized, "invalid GitHub X-Hub-Signature-256")
		}
	case domain.TriggerKindGitLab:
		tok := strings.TrimSpace(headers.Get("X-Gitlab-Token"))
		if subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) != 1 {
			return errWrap(domain.ErrUnauthorized, "invalid GitLab X-Gitlab-Token")
		}
	case domain.TriggerKindSlack:
		ts := strings.TrimSpace(headers.Get("X-Slack-Request-Timestamp"))
		sig := strings.TrimSpace(headers.Get("X-Slack-Signature"))
		if sig != "" && ts != "" {
			tsInt, err := strconv.ParseInt(ts, 10, 64)
			if err != nil {
				return errWrap(domain.ErrUnauthorized, "invalid Slack request timestamp")
			}
			skew := time.Now().Unix() - tsInt
			if skew < -300 || skew > 300 {
				return errWrap(domain.ErrUnauthorized, "stale Slack request timestamp")
			}
			base := []byte("v0:" + ts + ":" + string(body))
			if verifyHMACSHA256(secret, base, strings.TrimPrefix(sig, "v0=")) {
				return nil
			}
		}
		if hdrTok := strings.TrimSpace(headers.Get("X-Apex-Secret")); subtle.ConstantTimeCompare([]byte(hdrTok), []byte(secret)) == 1 {
			return nil
		}
		return errWrap(domain.ErrUnauthorized, "invalid Slack signature")
	case domain.TriggerKindFeishu, domain.TriggerKindDingTalk:
		if hdrTok := strings.TrimSpace(headers.Get("X-Apex-Secret")); subtle.ConstantTimeCompare([]byte(hdrTok), []byte(secret)) == 1 {
			return nil
		}
		if tok := strings.TrimSpace(strVal(payload["token"])); tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1 {
			return nil
		}
		if hdr := mapObj(payload, "header"); hdr != nil {
			if tok := strings.TrimSpace(strVal(hdr["token"])); tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1 {
				return nil
			}
		}
		return errWrap(domain.ErrUnauthorized, "invalid IM verification token")
	default:
		if sig := strings.TrimSpace(headers.Get("X-Apex-Signature-256")); sig != "" {
			if verifyHMACSHA256(secret, body, strings.TrimPrefix(sig, "sha256=")) {
				return nil
			}
			return errWrap(domain.ErrUnauthorized, "invalid X-Apex-Signature-256")
		}
		tok := strings.TrimSpace(cmp.Or(headers.Get("X-Apex-Secret"), strings.TrimPrefix(headers.Get("Authorization"), "Bearer ")))
		if subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) != 1 {
			return errWrap(domain.ErrUnauthorized, "missing or invalid webhook secret")
		}
	}
	return nil
}

func verifyHMACSHA256(secret string, body []byte, hexSig string) bool {
	if hexSig == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(strings.ToLower(hexSig)), []byte(expected)) == 1
}

func parseInboundEvent(trg domain.AgentTrigger, headers http.Header, payload map[string]any) (eventName string, vars map[string]any, threadKey, endUserID string, ignore bool) {
	vars = map[string]any{}
	for k, v := range payload {
		vars[k] = v
	}
	switch trg.Kind {
	case domain.TriggerKindGitHub:
		eventName = defaultStr(strings.TrimSpace(headers.Get("X-GitHub-Event")), "github.event")
		if repo := mapObj(payload, "repository"); repo != nil {
			vars["repo"] = strVal(repo["full_name"])
		}
		if sender := mapObj(payload, "sender"); sender != nil {
			vars["sender"] = strVal(sender["login"])
		}
		vars["action"] = strVal(payload["action"])
		if pr := mapObj(payload, "pull_request"); pr != nil {
			vars["title"] = strVal(pr["title"])
			vars["url"] = strVal(pr["html_url"])
			if head := mapObj(pr, "head"); head != nil {
				vars["branch"] = strVal(head["ref"])
			}
			threadKey = fmt.Sprintf("pr-%v", pr["number"])
		} else if iss := mapObj(payload, "issue"); iss != nil {
			vars["title"] = strVal(iss["title"])
			vars["url"] = strVal(iss["html_url"])
			threadKey = fmt.Sprintf("issue-%v", iss["number"])
		} else if ref := strVal(payload["ref"]); ref != "" {
			vars["branch"] = strings.TrimPrefix(ref, "refs/heads/")
			threadKey = vars["branch"].(string)
		}
	case domain.TriggerKindGitLab:
		eventName = defaultStr(strings.TrimSpace(headers.Get("X-Gitlab-Event")), strVal(payload["object_kind"]))
		if proj := mapObj(payload, "project"); proj != nil {
			vars["repo"] = strVal(proj["path_with_namespace"])
		}
		if attrs := mapObj(payload, "object_attributes"); attrs != nil {
			vars["title"] = strVal(attrs["title"])
			vars["url"] = strVal(attrs["url"])
			vars["branch"] = strVal(attrs["source_branch"])
			if iid := attrs["iid"]; iid != nil {
				threadKey = fmt.Sprintf("mr-%v", iid)
			}
		}
	case domain.TriggerKindFeishu:
		eventName = "feishu.message"
		if ev := mapObj(payload, "event"); ev != nil {
			if msg := mapObj(ev, "message"); msg != nil {
				threadKey = cmp.Or(strVal(msg["root_id"]), strVal(msg["chat_id"]), strVal(msg["message_id"]))
				rawContent := strVal(msg["content"])
				var txtObj map[string]any
				if json.Unmarshal([]byte(rawContent), &txtObj) == nil && strVal(txtObj["text"]) != "" {
					vars["text"] = strVal(txtObj["text"])
				} else {
					vars["text"] = rawContent
				}
			}
			if sender := mapObj(ev, "sender"); sender != nil {
				if sid := mapObj(sender, "sender_id"); sid != nil {
					endUserID = cmp.Or(strVal(sid["open_id"]), strVal(sid["user_id"]))
					vars["sender"] = endUserID
				}
			}
		}
	case domain.TriggerKindSlack:
		eventName = "slack.message"
		if ev := mapObj(payload, "event"); ev != nil {
			if strVal(ev["bot_id"]) != "" {
				return eventName, vars, "", "", true
			}
			vars["text"] = strVal(ev["text"])
			endUserID = strVal(ev["user"])
			vars["sender"] = endUserID
			threadKey = cmp.Or(strVal(ev["thread_ts"]), strVal(ev["channel"]))
		}
	default:
		eventName = defaultStr(strVal(payload["event"]), "webhook.event")
		vars["text"] = cmp.Or(strVal(payload["message"]), strVal(payload["text"]))
		vars["title"] = strVal(payload["title"])
		threadKey = strVal(payload["thread_id"])
		endUserID = strVal(payload["end_user_id"])
	}
	return eventName, vars, threadKey, endUserID, false
}
