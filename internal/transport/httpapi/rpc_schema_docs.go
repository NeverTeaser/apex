package httpapi

import (
	"strings"
	"unicode"
)

// localizeSchema deep-clones a JSON Schema and populates concise Chinese or English
// descriptions on every property across nested objects, arrays, and maps.
func localizeSchema(schema map[string]any, isZH bool) map[string]any {
	if schema == nil {
		return nil
	}
	return localizeNode(schema, "", isZH)
}

func localizeNode(node map[string]any, fieldName string, isZH bool) map[string]any {
	out := make(map[string]any, len(node)+1)
	for k, v := range node {
		if k == "x-doc-zh" || k == "x-doc-en" || (k == "description" && fieldName != "") {
			continue
		}
		switch k {
		case "properties":
			if pm, ok := v.(map[string]any); ok {
				next := make(map[string]any, len(pm))
				for propName, pv := range pm {
					if child, ok := pv.(map[string]any); ok {
						next[propName] = localizeNode(child, propName, isZH)
					} else {
						next[propName] = pv
					}
				}
				out[k] = next
				continue
			}
		case "items", "additionalProperties":
			if child, ok := v.(map[string]any); ok {
				out[k] = localizeNode(child, "", isZH)
				continue
			}
		}
		out[k] = v
	}
	if fieldName != "" {
		if desc := resolveFieldDoc(node, fieldName, isZH); desc != "" {
			out["description"] = desc
		}
	}
	return out
}

func resolveFieldDoc(node map[string]any, fieldName string, isZH bool) string {
	zhTag, _ := node["x-doc-zh"].(string)
	enTag, _ := node["x-doc-en"].(string)
	existing, _ := node["description"].(string)
	pair, hasDict := lookupFieldDoc(fieldName)
	if isZH {
		if s := strings.TrimSpace(zhTag); s != "" {
			return s
		}
		if hasDict && pair[0] != "" {
			return pair[0]
		}
		return strings.TrimSpace(existing)
	}
	if s := strings.TrimSpace(enTag); s != "" {
		return s
	}
	if hasDict && pair[1] != "" {
		return pair[1]
	}
	if s := strings.TrimSpace(existing); s != "" && !containsCJK(s) {
		return s
	}
	return ""
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func lookupFieldDoc(name string) ([2]string, bool) {
	if pair, ok := rpcFieldDocsA[name]; ok {
		return pair, true
	}
	if pair, ok := rpcFieldDocsB[name]; ok {
		return pair, true
	}
	return [2]string{}, false
}

// rpcFieldDocsA holds bilingual [zh, en] field descriptions for keys A-L.
var rpcFieldDocsA = map[string][2]string{
	"action":                     {"审计操作动作名称", "Audited action identifier"},
	"actor":                      {"按操作者用户名筛选", "Filter by actor username"},
	"actor_user_id":              {"审计操作发起人用户 ID", "Actor user ID who performed the audited action"},
	"actor_username":             {"审计操作发起人用户名", "Actor username who performed the audited action"},
	"active_run":                 {"当前会话正在执行中的运行快照", "In-progress run snapshot for the session"},
	"active_runs":                {"当前正在运行中的任务数量", "Number of currently active runs"},
	"after_seq":                  {"断线续传起始事件序号，仅推送大于该序号的事件", "Resume event sequence cursor; only events after this sequence are streamed"},
	"agents_md":                  {"写入工作区根目录的 AGENTS.md 协作指引内容", "AGENTS.md instructions written to the workspace root"},
	"ai_hostname":                {"模型接口域名，用于出网白名单与密钥注入", "Upstream AI API hostname for egress allowlist and key injection"},
	"alerts":                     {"当前触发的系统告警列表", "Active system resource or health alerts"},
	"all":                        {"是否列出全部租户下的资源", "Whether to list resources across all tenants"},
	"allocated_cpu_millicores":   {"已分配沙箱 CPU 总额，单位毫核", "Allocated sandbox CPU in millicores"},
	"allocated_memory_bytes":     {"已分配沙箱内存总额，单位字节", "Allocated sandbox memory in bytes"},
	"allow_dev_net":              {"是否放行常用开发包镜像源域名", "Whether common package registry egress hosts are allowed"},
	"allow_platform":             {"是否放行回连控制面所需的出网规则", "Whether egress back to the control plane is allowed"},
	"allowed_agents":             {"允许访问的 Agent 名称列表，填 * 表示全部", "Allowed agent names; use * for all agents"},
	"allowed_templates":          {"允许团队动态派生的运行时模板 ID 列表", "Runtime template IDs allowed for team delegation"},
	"allowed_tools":              {"允许调用的 MCP 工具白名单，留空表示不限制", "Allowed MCP tool names; empty allows all"},
	"apiVersion":                 {"资源 API 版本号", "Resource API version"},
	"api_key":                    {"上游模型或服务 API 密钥，创建后仅写入 Secret 不回显", "Upstream API key stored securely in K8s Secret"},
	"api_keys":                   {"API 密钥列表", "List of API keys"},
	"artifact_key":               {"已上传文件或产物的对象存储 Key", "Object storage key of an uploaded file or artifact"},
	"attachments":                {"多模态输入附件列表，支持图片与 PDF 文档", "Multimodal input attachments supporting images and PDF documents"},
	"api_protocol":               {"模型接口协议，如 openai-completions、anthropic-messages、openai-responses", "Model API protocol such as openai-completions, anthropic-messages, or openai-responses"},
	"approval_tools":             {"调用前需人工审批的工具名称列表", "Tool names requiring human approval before execution"},
	"approvals":                  {"工具审批单列表", "List of tool approval requests"},
	"approved":                   {"是否批准该次工具调用", "Whether the tool execution request is approved"},
	"args":                       {"命令行启动参数列表", "Command-line arguments"},
	"artifact_count":             {"该实例累计生成的产物数量", "Total artifact count produced by this agent"},
	"artifact_total_bytes":       {"产物总大小，单位字节", "Total artifact storage size in bytes"},
	"artifacts":                  {"产物文件信息列表", "List of produced artifact records"},
	"async":                      {"是否异步执行，true 时立即返回 run_id", "Run asynchronously and return run_id immediately when true"},
	"atespace":                   {"租户命名空间标识，默认 default", "Tenant namespace identifier, defaults to default"},
	"attempts":                   {"Webhook 投递尝试次数", "Number of webhook delivery attempts"},
	"audit_logs":                 {"审计日志记录列表", "List of audit log entries"},
	"auth_enabled":               {"当前平台是否启用了身份认证", "Whether authentication is enabled on this server"},
	"auth_header_mode":           {"认证请求头模式：bearer 或 x-api-key", "Auth header mode: bearer or x-api-key"},
	"auth_header_name":           {"自定义认证请求头名称", "Custom authentication header name"},
	"auth_header_prefix":         {"认证请求头值前缀，如 Bearer ", "Authentication header value prefix such as Bearer "},
	"auth_type":                  {"当前认证方式：user 或 api_key", "Current authentication type: user or api_key"},
	"auto_inject":                {"是否自动注入到匹配运行时的所有新实例", "Whether to auto-inject into matching new agent instances"},
	"auto_resume":                {"实例休眠时是否自动唤醒后再执行", "Whether to auto-resume a suspended instance before execution"},
	"auto_save":                  {"Dreaming 完成后是否自动保存为记忆文档", "Whether to automatically save Dreaming output as a memory"},
	"auto_suspend_seconds":       {"全局沙箱空闲自动休眠秒数，0 表示禁用", "Global idle auto-suspend threshold in seconds; 0 disables"},
	"available_cpu_millicores":   {"算力池剩余可用 CPU，单位毫核", "Available CPU capacity in millicores"},
	"available_memory_bytes":     {"算力池剩余可用内存，单位字节", "Available memory capacity in bytes"},
	"avg_duration_ms":            {"平均单次运行耗时，单位毫秒", "Average run duration in milliseconds"},
	"avg_first_token_ms":         {"平均首字响应耗时，单位毫秒", "Average time to first token in milliseconds"},
	"avg_ready_ms":               {"平均沙箱就绪耗时，单位毫秒", "Average sandbox startup time in milliseconds"},
	"ax_server":                  {"后端 AX Server gRPC 地址", "Backend AX Server gRPC address"},
	"badge":                      {"模板展示徽标文案", "Display badge text for the template"},
	"base_runner":                {"底层基础运行时引擎，如 builtin-react、omp、pi、acp、cli-json", "Base runtime engine such as builtin-react, omp, pi, acp, or cli-json"},
	"base_url":                   {"服务接口基础地址", "Service API base URL"},
	"board":                      {"本次协作产生的团队消息板记录", "Team board messages produced during the run"},
	"board_count":                {"团队消息板累计消息条数", "Total message count on the team board"},
	"brand_name":                 {"平台当前配置的品牌名称", "Configured platform brand name"},
	"bridge":                     {"沙箱 Bridge 在线状态与运行时信息", "Sandbox bridge connectivity and runtime info"},
	"bridge_binary_ready":        {"服务端 agent-bridge 二进制文件是否就绪", "Whether the agent-bridge binary is available on the server"},
	"bridge_online":              {"沙箱 Bridge 当前是否在线", "Whether the sandbox bridge is currently online"},
	"bucket":                     {"MinIO 对象存储桶名称", "MinIO object storage bucket name"},
	"builtin":                    {"是否为系统内置只读模板", "Whether this template is built in and read-only"},
	"bundle_id":                  {"上传的工作区压缩包唯一 ID", "Uploaded workspace bundle identifier"},
	"bundle_url":                 {"技能或资源压缩包下载地址", "Download URL for the skill or resource bundle"},
	"by_agent":                   {"按 Agent 实例维度的统计明细", "Usage and run breakdown by agent instance"},
	"by_end_user":                {"按终端用户维度的统计明细", "Usage and run breakdown by end user"},
	"by_source":                  {"按调用来源维度的统计明细", "Usage and run breakdown by invocation source"},
	"cache_read_tokens":          {"提示词缓存命中的 Token 数", "Prompt cache read token count"},
	"cache_write_tokens":         {"写入提示词缓存的 Token 数", "Prompt cache write token count"},
	"cached_tools":               {"最近一次探测缓存的 MCP 工具列表", "Cached MCP tools from the last discovery"},
	"callback_headers":           {"异步结果回调时附带的自定义 HTTP 请求头", "Custom HTTP headers sent with async callback requests"},
	"callback_secret":            {"异步回调 HMAC-SHA256 签名密钥", "HMAC-SHA256 signing secret for async callbacks"},
	"callback_url":               {"异步任务完成后的结果回调 URL", "Webhook URL invoked when an async run finishes"},
	"caller":                     {"发起调用的用户名", "Username of the caller"},
	"caller_id":                  {"发起调用的用户或密钥 ID", "Caller user or API key ID"},
	"caller_name":                {"发起调用者名称", "Caller display or username"},
	"caller_type":                {"调用者类型：user、api_key 或 agent", "Caller type: user, api_key, or agent"},
	"canceled_runs":              {"已取消的运行次数", "Number of canceled runs"},
	"capacity_cpu_millicores":    {"算力池总 CPU 容量，单位毫核", "Total worker pool CPU capacity in millicores"},
	"capacity_memory_bytes":      {"算力池总内存容量，单位字节", "Total worker pool memory capacity in bytes"},
	"category":                   {"分类标签，用于目录归类与检索", "Category tag for grouping and filtering"},
	"change_note":                {"本次记忆版本变更说明", "Summary note for this memory revision"},
	"channel":                    {"高可用事件总线订阅频道名", "HA event bus pub/sub channel name"},
	"children":                   {"嵌套委派的子运行链路节点", "Nested child trace nodes from sub-agent delegations"},
	"cleared":                    {"历史消息是否已清空", "Whether session transcript messages were cleared"},
	"cli_command":                {"自定义运行时或 ACP 启动命令", "Startup command for custom cli-json or ACP runtimes"},
	"client_ip":                  {"发起请求的客户端来源 IP 地址", "Client source IP address"},
	"code":                       {"机器可读错误码，如 invalid_argument、not_found", "Machine-readable error code such as invalid_argument or not_found"},
	"collab_allowed_agents":      {"允许协作调用的目标 Agent 列表，填 * 表示不限制", "Allowed collaborator agent names; use * for unrestricted"},
	"collab_enabled":             {"会话级协作开关，仅在 Agent 已开启协作时支持关闭收窄", "Session-level collaboration toggle; can disable collaboration when enabled on the agent"},
	"collected_at":               {"资源指标采集时间", "Timestamp when metrics were collected"},
	"command":                    {"要执行的命令或进程入口", "Command or executable to run"},
	"completed_runs":             {"执行成功的运行次数", "Number of completed runs"},
	"content":                    {"文本正文内容", "Main text or markdown content"},
	"content_type":               {"文件 MIME 类型", "MIME content type"},
	"data_base64":                {"附件原始字节的 Base64 编码或 Data URI", "Base64-encoded attachment bytes or data URI"},
	"json_schema":                {"JSON Schema 结构化输出定义", "JSON Schema definition for structured output"},
	"context_window":             {"模型最大上下文窗口 Token 数", "Maximum model context window in tokens"},
	"cost_by_currency":           {"按币种汇总的估算费用", "Estimated cost totals grouped by currency"},
	"cost_currency":              {"计费币种代码，如 USD、CNY", "Billing currency code such as USD or CNY"},
	"cpu_allocatable_millicores": {"节点可分配 CPU，单位毫核", "Node allocatable CPU in millicores"},
	"cpu_capacity_millicores":    {"节点物理总 CPU，单位毫核", "Node total CPU capacity in millicores"},
	"cpu_limit":                  {"沙箱 CPU 上限，如 500m、2", "Sandbox CPU limit such as 500m or 2"},
	"cpu_limit_millicores":       {"Pod CPU 上限，单位毫核", "Pod CPU limit in millicores"},
	"cpu_millicores":             {"占用 CPU，单位毫核", "CPU allocation in millicores"},
	"cpu_request_millicores":     {"Pod CPU 请求值，单位毫核", "Pod CPU request in millicores"},
	"cpu_utilization_pct":        {"算力池 CPU 分配利用率百分比", "Worker pool CPU allocation utilization percentage"},
	"createTime":                 {"资源创建时间，RFC3339 格式", "Resource creation timestamp in RFC3339 format"},
	"created_at":                 {"创建时间，RFC3339 格式", "Creation timestamp in RFC3339 format"},
	"created_by":                 {"创建者用户名", "Username of the creator"},
	"current_phase":              {"运行中当前所处的标准化阶段标识", "Normalized execution phase of the active run"},
	"current_step":               {"运行中当前步骤的一句话摘要", "Concise summary of the currently executing step"},
	"custom_configured":          {"当前租户是否已配置自定义沙箱回收策略", "Whether a custom sandbox policy is configured for this tenant"},
	"daily_cost":                 {"今日累计估算费用", "Estimated cost accumulated today"},
	"daily_cost_limit":           {"每日费用预算熔断上限，0 表示不限制", "Daily cost budget circuit breaker; 0 disables"},
	"daily_token_limit":          {"每日 Token 用量上限，0 表示不限制", "Daily token quota limit; 0 disables"},
	"daily_tokens":               {"今日累计 Token 消耗量", "Total tokens consumed today"},
	"decided_at":                 {"审批处理时间", "Timestamp when the approval was decided"},
	"decision_by":                {"审批处理人用户名", "Reviewer username who decided the approval"},
	"decision_reason":            {"审批通过或拒绝的说明理由", "Reviewer reason for approval or rejection"},
	"default_ai_base_url":        {"平台默认模型网关 Base URL", "Default upstream model API base URL"},
	"default_allowed_tools":      {"MCP 服务默认允许暴露的工具列表", "Default tool allowlist exposed by this MCP server"},
	"default_atespace":           {"平台默认租户空间名称", "Default tenant namespace name"},
	"default_gateway_name":       {"平台默认出口网关名称", "Default egress gateway name"},
	"default_image":              {"平台默认基础运行时容器镜像", "Default base runner container image"},
	"default_model":              {"平台默认模型 ID", "Default model identifier"},
	"default_secret":             {"平台默认 AI 凭据 K8s Secret 名称", "Default K8s Secret name for AI credentials"},
	"default_task_cpu":           {"新建实例默认 CPU 配额", "Default CPU limit for new agent instances"},
	"default_task_memory":        {"新建实例默认内存配额", "Default memory limit for new agent instances"},
	"default_warm_pool_size":     {"默认模板预热池目标实例数，范围 0 到 16", "Default target pre-warmed pool size per template, from 0 to 16"},
	"default_workspace":          {"模板默认绑定的工作区名称", "Default workspace name for this template"},
	"defaults":                   {"平台环境默认沙箱回收策略配置", "Platform default sandbox policy values"},
	"deleted":                    {"目标资源是否已删除", "Whether the target resource was deleted"},
	"deliveries":                 {"Webhook 投递记录列表", "List of webhook delivery records"},
	"depth":                      {"Git 浅克隆深度", "Git shallow clone depth"},
	"description":                {"功能简介与用途说明", "Human-readable description"},
	"detail":                     {"审计事件附加详情 JSON", "Additional structured audit detail payload"},
	"dir":                        {"工作区内目标子目录路径", "Target subdirectory inside the workspace"},
	"disabled":                   {"用户账号是否被禁用", "Whether the user account is disabled"},
	"display_name":               {"用户展示昵称", "User display name"},
	"download_path":              {"产物文件 HTTP GET 下载相对路径", "HTTP GET download path for the artifact"},
	"duration_ms":                {"执行总耗时，单位毫秒", "Execution duration in milliseconds"},
	"egress_alias_domain":        {"出网域名映射后缀", "Egress DNS alias domain suffix"},
	"enable_collab":              {"是否启用多 Agent 动态协作工具", "Whether multi-agent dynamic collaboration tools are enabled"},
	"enabled":                    {"该配置或组件是否处于启用状态", "Whether this configuration or component is enabled"},
	"enabled_tools":              {"自定义工具白名单，仅在 tool_preset 为 custom 时生效", "Explicitly enabled tool names when tool_preset is custom"},
	"end_at":                     {"时间范围或跨度结束时间", "End timestamp of the window or span"},
	"end_user_id":                {"终端用户隔离标识，用于多终端用户会话与产物隔离", "End-user identifier for isolated sessions and artifacts"},
	"endpoint":                   {"服务端点 URL", "Service endpoint URL"},
	"entries":                    {"环境变量键值条目列表", "List of environment variable entries"},
	"env":                        {"进程环境变量键值映射", "Environment variable key-value map"},
	"env_profile_ids":            {"绑定的环境变量配置组 ID 列表", "Bound environment profile IDs"},
	"env_profiles":               {"环境变量配置组列表", "List of environment profiles"},
	"ephemeral_idle_seconds":     {"临时会话沙箱空闲销毁秒数，范围 30 到 86400", "Idle timeout in seconds before destroying ephemeral session sandboxes, from 30 to 86400"},
	"error":                      {"错误信息描述", "Error detail message"},
	"error_message":              {"运行失败或异常的具体错误信息", "Detailed error message when a run fails"},
	"estimated_cost":             {"本次或累计估算模型费用", "Estimated LLM cost"},
	"estimated_pro_slots":        {"按高配规格估算剩余可开沙箱槽位数", "Estimated remaining high-spec sandbox slots"},
	"estimated_standard_slots":   {"按标准规格估算剩余可开沙箱槽位数", "Estimated remaining standard sandbox slots"},
	"event":                      {"Webhook 触发事件类型", "Webhook event type"},
	"events":                     {"订阅的 Webhook 事件类型列表", "Subscribed webhook event types"},
	"execution_mode":             {"执行模式：harness 表示无状态控制面与按需沙箱，空值表示常驻沙箱", "Execution mode: harness for stateless brain + lazy sandbox"},
	"exit_code":                  {"工具或命令进程退出码，0 表示成功", "Tool or command exit code; 0 indicates success"},
	"expected_version":           {"乐观锁期望版本号，不匹配时拒绝写入", "Expected version for optimistic concurrency control"},
	"expires_at":                 {"会话或密钥过期时间，RFC3339 格式", "Expiration timestamp in RFC3339 format"},
	"expires_in_days":            {"密钥有效天数，0 表示永不过期", "Key validity in days; 0 never expires"},
	"external_id":                {"外部系统同步映射 ID", "External system identifier for sync"},
	"extra_default_egress_hosts": {"平台默认追加放行的出网域名列表", "Additional default allowed egress hostnames"},
	"extra_env":                  {"追加的自定义环境变量键值映射", "Additional custom environment variables"},
	"extra_http":                 {"额外放行的明文 HTTP 出网域名列表", "Additional allowed plaintext HTTP egress hostnames"},
	"extra_https":                {"额外放行的 HTTPS 出网域名列表", "Additional allowed HTTPS egress hostnames"},
	"failed":                     {"批量操作失败条目数", "Count of failed items"},
	"failed_runs":                {"执行失败的运行次数", "Number of failed runs"},
	"failure":                    {"启动或唤醒失败原因", "Startup or wake failure reason"},
	"file_count":                 {"上传压缩包内包含的文件数量", "Number of files inside the uploaded bundle"},
	"filename":                   {"产物文件名", "Artifact filename"},
	"files":                      {"预置写入工作区的文件列表", "Files pre-populated into the workspace"},
	"files_count":                {"包含的预置文件数量", "Number of included files"},
	"finished_at":                {"任务完成时间，RFC3339 格式", "Completion timestamp in RFC3339 format"},
	"first_token_ms":             {"首字响应延迟，单位毫秒", "Time to first token in milliseconds"},
	"focus_run_id":               {"当前聚焦查看的运行 ID", "Focused run ID within the trace"},
	"freed_cpu_millicores":       {"本次休眠释放的 CPU，单位毫核", "CPU freed by suspending idle sandboxes in millicores"},
	"freed_memory_bytes":         {"本次休眠释放的内存，单位字节", "Memory freed by suspending idle sandboxes in bytes"},
	"from":                       {"发送者名称或查询起始时间", "Sender name or query start timestamp"},
	"gateway_name":               {"绑定的出口网关名称", "Bound egress gateway name"},
	"gateways":                   {"出口网关资源列表", "List of egress gateways"},
	"git_header_mode":            {"Git 凭证认证方式：basic 或 bearer", "Git credential auth mode: basic or bearer"},
	"git_hostname":               {"Git 仓库服务域名", "Git provider hostname"},
	"git_repos":                  {"工作区初始化自动克隆的 Git 仓库列表", "Git repositories cloned during workspace setup"},
	"git_secret_name":            {"存放 Git 访问令牌的 K8s Secret 名称", "K8s Secret name storing the Git token"},
	"git_token":                  {"Git 访问令牌，仅写入 Secret 不回显", "Git access token stored in K8s Secret"},
	"git_username":               {"Git 认证用户名", "Git authentication username"},
	"go_version":                 {"控制面 Go 运行时版本", "Control plane Go runtime version"},
	"goal":                       {"实例目标说明或团队协作任务目标", "Agent instance description or team collaboration goal"},
	"goroutines":                 {"当前控制面活跃 Goroutine 数量", "Current control plane goroutine count"},
	"ha_bus":                     {"多副本高可用事件总线运行状态", "Multi-replica HA event bus runtime status"},
	"ha_bus_mode":                {"高可用总线模式：local、postgres 或 redis", "HA bus mode: local, postgres, or redis"},
	"ha_bus_ready":               {"高可用总线是否就绪", "Whether the HA bus is ready"},
	"ha_mode":                    {"平台高可用模式配置", "Configured platform HA mode"},
	"has_secret":                 {"该 Webhook 是否已配置签名密钥", "Whether a signing secret is configured"},
	"has_value":                  {"该机密环境变量是否已设置非空值", "Whether this secret environment variable has a non-empty value"},
	"header_name":                {"上游鉴权 HTTP 请求头名", "Upstream authentication HTTP header name"},
	"header_prefix":              {"上游鉴权请求头前缀", "Upstream authentication header prefix"},
	"headers":                    {"自定义 HTTP 请求头键值映射", "Custom HTTP headers map"},
	"heap_alloc_bytes":           {"控制面当前堆分配内存，单位字节", "Control plane current heap allocation in bytes"},
	"historical":                 {"是否为已结束的历史记录", "Whether this entry is historical"},
	"http_status":                {"目标端返回的 HTTP 状态码", "HTTP status code returned by target endpoint"},
	"id":                         {"资源全局唯一标识符", "Globally unique resource identifier"},
	"idle_minutes":               {"判定空闲的分钟阈值", "Idle duration threshold in minutes"},
	"idle_seconds":               {"距上次活动已经过的空闲秒数", "Idle seconds since last activity"},
	"image":                      {"容器镜像地址，支持 tag 或 sha256 摘要", "Container image reference with tag or sha256 digest"},
	"infra":                      {"控制面与基础组件健康指标快照", "Control plane and infrastructure health metrics"},
	"inject_mode":                {"记忆注入模式：auto、inline 或 on_demand", "Memory injection mode: auto, inline, or on_demand"},
	"input":                      {"工具调用原始 JSON 参数", "Raw JSON input arguments for the tool call"},
	"input_artifacts":            {"调用前自动下载至 /workspace/inputs 的产物 Key 列表", "Artifact keys automatically synced into /workspace/inputs before execution"},
	"input_price_per_1m":         {"每百万输入 Token 单价", "Input price per 1M tokens"},
	"input_schema":               {"MCP 工具入参 JSON Schema 定义", "JSON Schema definition of the MCP tool parameters"},
	"input_tokens":               {"输入提示词 Token 数", "Input prompt token count"},
	"instance_id":                {"当前控制面副本唯一实例 ID", "Unique control plane replica instance ID"},
	"instruction":                {"Dreaming 提炼附加指令", "Additional consolidation instruction for Dreaming"},
	"is_default":                 {"是否为平台默认选项", "Whether this entry is the platform default"},
	"is_shared":                  {"是否对当前租户下所有成员共享可见", "Whether shared across all members of the tenant"},
	"jobs":                       {"异步记忆提炼任务列表", "List of memory Dreaming jobs"},
	"k8s_available":              {"Kubernetes 集群指标接口是否可用", "Whether Kubernetes resource inspection is available"},
	"k8s_error":                  {"Kubernetes 查询异常信息", "Error message if Kubernetes inspection failed"},
	"key":                        {"对象存储 Key、环境变量名或密钥元数据对象", "Object storage key, environment variable name, or API key record"},
	"key_id":                     {"使用的 API 密钥唯一 ID", "API key identifier used for the request"},
	"key_prefix":                 {"API 密钥脱敏展示前缀", "Masked display prefix of the API key"},
	"kind":                       {"资源、步骤或消息子类型", "Resource, step, or message subtype"},
	"kubelet_version":            {"集群节点 Kubelet 版本", "Node kubelet version"},
	"labels":                     {"资源标签键值映射", "Resource label key-value pairs"},
	"last_active":                {"最近活跃时间", "Last activity timestamp"},
	"last_active_at":             {"最近一次活动时间", "Last active timestamp"},
	"last_activity_at":           {"会话最近一次活动时间", "Timestamp of the most recent session activity"},
	"last_duration_ms":           {"最近一次运行耗时，单位毫秒", "Duration of the most recent run in milliseconds"},
	"last_error":                 {"最近一次错误信息", "Most recent error message"},
	"last_message":               {"最近一条回复或消息摘要", "Latest assistant reply or message preview"},
	"last_model":                 {"最近一次运行实际使用的模型名称", "Model identifier used in the most recent run"},
	"last_modified":              {"文件最后修改时间", "File last modified timestamp"},
	"last_prompt":                {"最近一次用户输入摘要", "Latest user prompt preview"},
	"last_seq":                   {"当前已消费的最新事件序号", "Latest event sequence number"},
	"last_updated_at":            {"最近更新时间", "Last updated timestamp"},
	"last_used_at":               {"最近使用时间", "Last used timestamp"},
	"latency_ms":                 {"请求总延迟，单位毫秒", "Total request latency in milliseconds"},
	"latest_start":               {"最近一次冷启动耗时明细", "Most recent cold start timing"},
	"latest_wake":                {"最近一次休眠唤醒耗时明细", "Most recent resume wake timing"},
	"leader_model":               {"团队统筹者覆盖模型 ID", "Model override for the team leader"},
	"leader_online":              {"团队统筹者当前是否在线", "Whether the team leader is online"},
	"leader_runner":              {"团队统筹者运行时引擎", "Runtime engine of the team leader"},
	"leader_task":                {"团队统筹者绑定的实例名称", "Bound agent instance name of the team leader"},
	"level":                      {"告警级别：info、warning 或 critical", "Alert severity: info, warning, or critical"},
	"limit":                      {"单页最大返回条数", "Maximum items to return"},
	"logged_out":                 {"是否已成功登出", "Whether logout succeeded"},
}
