package httpapi

import (
	"reflect"
	"strings"
	"time"
)

var timeReflectType = reflect.TypeOf(time.Time{})

// buildJSONSchema converts a Go reflect.Type into a clean OpenAPI 3.1 / JSON Schema map.
// Called once at server startup when registering RPC methods (never on the request hot path).
func buildJSONSchema(t reflect.Type) map[string]any {
	return buildJSONSchemaDepth(t, 0, map[reflect.Type]bool{})
}

func buildJSONSchemaDepth(t reflect.Type, depth int, seen map[reflect.Type]bool) map[string]any {
	if t == nil {
		return map[string]any{"type": "object"}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if depth > 6 {
		return map[string]any{"type": "object"}
	}
	if t == timeReflectType {
		return map[string]any{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{
			"type":  "array",
			"items": buildJSONSchemaDepth(t.Elem(), depth+1, seen),
		}
	case reflect.Map:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": buildJSONSchemaDepth(t.Elem(), depth+1, seen),
		}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if seen[t] {
			return map[string]any{"type": "object"}
		}
		seen[t] = true
		defer delete(seen, t)
		props := map[string]any{}
		var required []string
		collectStructFields(t, depth, seen, props, &required)
		schema := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	default:
		return map[string]any{"type": "object"}
	}
}

func collectStructFields(t reflect.Type, depth int, seen map[reflect.Type]bool, props map[string]any, required *[]string) {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() && !f.Anonymous {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				collectStructFields(ft, depth, seen, props, required)
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		fieldSchema := buildJSONSchemaDepth(f.Type, depth+1, seen)
		if desc := strings.TrimSpace(f.Tag.Get("doc")); desc != "" {
			fieldSchema["description"] = desc
		}
		if enumRaw := strings.TrimSpace(f.Tag.Get("enum")); enumRaw != "" {
			parts := strings.Split(enumRaw, ",")
			vals := make([]any, 0, len(parts))
			for _, p := range parts {
				if v := strings.TrimSpace(p); v != "" {
					vals = append(vals, v)
				}
			}
			if len(vals) > 0 {
				fieldSchema["enum"] = vals
			}
		}
		props[name] = fieldSchema
		isOmitEmpty := strings.Contains(opts, "omitempty")
		isExplicitReq := strings.EqualFold(f.Tag.Get("required"), "true")
		if isExplicitReq || (!isOmitEmpty && f.Type.Kind() != reflect.Pointer && f.Type.Kind() != reflect.Slice && f.Type.Kind() != reflect.Map && f.Type.Kind() != reflect.Bool) {
			if isExplicitReq {
				*required = append(*required, name)
			}
		}
	}
}

func (reg *rpcRegistry) buildOpenAPI(lang, brand string) map[string]any {
	isZH := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")
	brand = strings.TrimSpace(brand)
	if brand == "" {
		brand = "Apex"
	}
	paths := map[string]any{}
	tagSeen := map[string]bool{}
	var tags []map[string]any

	for _, m := range reg.ordered {
		if !tagSeen[m.Group] {
			tagSeen[m.Group] = true
			tags = append(tags, map[string]any{
				"name":        m.Group,
				"description": rpcGroupLabel(m.Group, isZH),
			})
		}
		summary := m.SummaryEN
		desc := m.DescEN
		if isZH {
			summary = m.SummaryZH
			desc = m.DescZH
		}
		reqBody := map[string]any{
			"required": false,
			"content": map[string]any{
				"application/json": map[string]any{
					"schema":  m.InputSchema,
					"example": m.Example,
				},
			},
		}
		var okContent map[string]any
		if m.Streaming {
			okContent = map[string]any{
				"text/event-stream": map[string]any{
					"schema": map[string]any{"type": "string", "description": "Server-Sent Events stream (run_started, delta, thinking, tool_call, tool_result, artifact, done, error)"},
				},
			}
		} else {
			okContent = map[string]any{
				"application/json": map[string]any{
					"schema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"ok":   map[string]any{"type": "boolean", "example": true},
							"data": m.OutputSchema,
						},
						"required": []string{"ok", "data"},
					},
				},
			}
		}
		paths["/rpc/v1/"+m.Method] = map[string]any{
			"post": map[string]any{
				"operationId": m.Method,
				"tags":        []string{m.Group},
				"summary":     summary,
				"description": desc,
				"requestBody": reqBody,
				"responses": map[string]any{
					"200": map[string]any{
						"description": pickStr(isZH, "成功", "OK"),
						"content":     okContent,
					},
					"400": map[string]any{"$ref": "#/components/responses/RPCError"},
					"401": map[string]any{"$ref": "#/components/responses/RPCError"},
					"403": map[string]any{"$ref": "#/components/responses/RPCError"},
					"404": map[string]any{"$ref": "#/components/responses/RPCError"},
				},
			},
		}
	}

	title := brand + " Action JSON-RPC v1"
	description := "Action-oriented JSON-RPC over HTTP using POST /rpc/v1/{domain}.{action}. All request parameters live in a single JSON body; responses use {ok, data} or {ok: false, error: {code, message}}."
	if isZH {
		title = brand + " Action JSON-RPC v1 接口文档"
		description = "动作式 JSON-RPC over HTTP，统一调用 POST /rpc/v1/{domain}.{action}。请求参数集中在 JSON 请求体中，响应统一返回 {ok, data} 或 {ok: false, error: {code, message}}；文件上传与产物下载走 /rpc/v1/files/*。"
	}
	const schemeName = "BearerAPIKey"
	type openAPISecurityScheme struct {
		Type   string `json:"type"`
		Scheme string `json:"scheme"`
		Format string `json:"bearerFormat,omitempty"`
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       title,
			"version":     "1.0.0",
			"description": description,
		},
		"tags":     tags,
		"security": []map[string]any{{schemeName: []string{}}},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]openAPISecurityScheme{
				schemeName: {
					Type:   "http",
					Scheme: "bearer",
					Format: "API Key (kak_...)",
				},
			},
			"responses": map[string]any{
				"RPCError": map[string]any{
					"description": pickStr(isZH, "错误响应", "Error response"),
					"content": map[string]any{
						"application/json": map[string]any{
							"schema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"ok": map[string]any{"type": "boolean", "example": false},
									"error": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"code":    map[string]any{"type": "string", "example": "invalid_argument"},
											"message": map[string]any{"type": "string"},
										},
										"required": []string{"code", "message"},
									},
								},
								"required": []string{"ok", "error"},
							},
						},
					},
				},
			},
		},
	}
}

func rpcGroupLabel(group string, zh bool) string {
	switch group {
	case "agent":
		return pickStr(zh, "Agent 实例与调用", "Agent Instances & Invocation")
	case "session":
		return pickStr(zh, "会话与配置", "Sessions & Configuration")
	case "run":
		return pickStr(zh, "运行记录与追踪", "Runs & Traces")
	case "memory":
		return pickStr(zh, "记忆与 Dreaming", "Memories & Dreaming")
	case "team":
		return pickStr(zh, "多 Agent 协作", "Multi-Agent Teams")
	case "artifact":
		return pickStr(zh, "产物存储", "Artifacts")
	case "approval":
		return pickStr(zh, "人工审批", "Human-in-the-Loop Approvals")
	case "auth":
		return pickStr(zh, "身份认证", "Authentication")
	case "user":
		return pickStr(zh, "用户管理", "Users")
	case "tenant":
		return pickStr(zh, "租户空间与配额", "Tenants & Quotas")
	case "apiKey":
		return pickStr(zh, "API 密钥", "API Keys")
	case "audit":
		return pickStr(zh, "审计日志", "Audit Logs")
	case "system":
		return pickStr(zh, "系统信息与资源", "System & Resources")
	case "template":
		return pickStr(zh, "运行时模板", "Templates")
	case "model":
		return pickStr(zh, "模型配置", "Model Configurations")
	case "gateway":
		return pickStr(zh, "出口网关", "Egress Gateways")
	case "workspace":
		return pickStr(zh, "工作区", "Workspaces")
	case "skill":
		return pickStr(zh, "技能库", "Skills")
	case "mcp":
		return pickStr(zh, "MCP 服务", "MCP Servers")
	case "envProfile":
		return pickStr(zh, "环境变量配置组", "Environment Profiles")
	case "webhook":
		return pickStr(zh, "Webhook 订阅", "Webhooks")
	default:
		return group
	}
}

func pickStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
