import { APP_BASE, FULL_RPC_BASE } from './api';
import { getLang, type Lang } from './i18n';

export type CodeLang = 'curl' | 'ts' | 'go' | 'py';

export interface SnippetCtx {
  taskName?: string;
  teamID?: string;
  leaderTask?: string;
  tenant?: string;
  defaultGateway?: string;
  defaultBaseURL?: string;
}

const origin = () => `${window.location.origin}${APP_BASE}`;

export function buildAgentSnippet(
  mode: 'invoke' | 'async' | 'chat' | 'a2a' | 'life',
  lang: CodeLang,
  ctx: SnippetCtx,
  uiLang: Lang = getLang(),
): string {
  const en = uiLang === 'en';
  const n = ctx.taskName || 'my-agent-1';
  const tenant = ctx.tenant || 'default';
  const base = origin();
  const invokeURL = `${FULL_RPC_BASE}/agent.invoke`;
  const chatURL = `${FULL_RPC_BASE}/agent.invokeStream`;
  const cardURL = `${base}/a2a/${tenant}/${n}/.well-known/agent-card.json`;
  const rpcURL = `${base}/a2a/${tenant}/${n}`;
  const artURL = `${FULL_RPC_BASE}/artifact.list`;
  const suspendURL = `${FULL_RPC_BASE}/agent.suspend`;

  if (mode === 'invoke') {
    const msg = en ? 'Analyze the workspace and write a report to /workspace/outputs/report.md' : '分析当前工作区并在 /workspace/outputs/report.md 生成报告';
    const msg2 = en ? 'Summarize the report above' : '总结上面的报告';
    if (lang === 'curl') return `# ${en ? 'Pass end_user_id to isolate end-user sessions and observability attribution' : '透传 end_user_id 自动隔离终端用户会话与观测归因'}\ncurl -sS -X POST "${invokeURL}" \\\n  -H "Authorization: Bearer $APEX_API_KEY" \\\n  -H "Content-Type: application/json" \\\n  -d '{"task":"${n}","message":"${msg}","session_id":"default","end_user_id":"user-42","timeout_seconds":180}'`;
    if (lang === 'ts') return `import { ApexClient } from '@apex-agent/sdk';\nconst client = new ApexClient({ baseUrl: '${base}', apiKey: process.env.APEX_API_KEY! });\nconst res = await client.invokeTask('${n}', { message: '${msg}', session_id: 'default', timeout_seconds: 180 }, { endUserId: 'user-42' });\nconsole.log(res.content, res.run_id);\nfor await (const ev of client.streamChat('${n}', { message: '${msg2}', session_id: 'default' }, { endUserId: 'user-42' })) {\n  if (ev.event === 'delta') process.stdout.write(ev.content ?? '');\n}`;
    if (lang === 'py') return `import os\nfrom apex_sdk import ApexClient, ChatRequest, InvokeRequest\nclient = ApexClient(base_url="${base}", api_key=os.environ["APEX_API_KEY"])\nres = client.invoke_task("${n}", InvokeRequest(message="${msg}", session_id="default", timeout_seconds=180), end_user_id="user-42")\nprint(res.content, res.run_id)\nfor ev in client.stream_chat("${n}", ChatRequest(message="${msg2}", session_id="default"), end_user_id="user-42"):\n    if ev.event == "delta" and ev.content: print(ev.content, end="", flush=True)`;
    return `client := sdk.New("${base}", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")))\nres, err := client.InvokeTask(ctx, "${n}", sdk.InvokeRequest{Message: "${msg}", SessionID: "default", TimeoutSeconds: 180}, sdk.ForEndUser("user-42"))\nif err != nil { return err }\nfmt.Println(res.Content, res.RunID)\nstats, _ := client.GetRunStats(ctx, sdk.RunStatsQuery{Task: "${n}", Range: "7d", EndUserID: "user-42"})\nfmt.Println(stats.TotalRuns, stats.EstimatedCost)`;
  }

  if (mode === 'async') {
    const msg = en ? 'Analyze the codebase and write /workspace/outputs/report.md' : '分析代码库并生成 /workspace/outputs/report.md';
    if (lang === 'curl') return `# ${en ? '1. Submit async run and receive signed Webhook callback on completion' : '1. 异步提交任务，完成后推送带 X-Apex-Signature-256 签名的 Webhook 回调'}\ncurl -sS -X POST "${invokeURL}" \\\n  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \\\n  -d '{"task":"${n}","message":"${msg}","session_id":"job-1001","async":true,"callback_url":"https://your-service.example.com/callbacks/agent-done","callback_secret":"your-hmac-secret"}'\n# ${en ? '2. Poll run status' : '2. 查询状态'}: curl -sS -X POST "${FULL_RPC_BASE}/run.get" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"id":"<run_id>"}'`;
    if (lang === 'py') return `import hashlib, hmac, os, requests\nresp = requests.post("${invokeURL}", headers={"Authorization": f"Bearer {os.environ['APEX_API_KEY']}"}, json={"task": "${n}", "message": "${msg}", "async": True, "callback_url": "https://your-service.example.com/callbacks/agent-done", "callback_secret": "your-hmac-secret"}, timeout=30)\nprint(resp.status_code, resp.json())\ndef verify_signature(secret: str, ts: str, raw_body: bytes, sig: str) -> bool:\n    return hmac.compare_digest("sha256=" + hmac.new(secret.encode(), f"{ts}.".encode() + raw_body, hashlib.sha256).hexdigest(), sig)`;
    return `body, _ := json.Marshal(map[string]any{"task": "${n}", "message": "${msg}", "async": true, "callback_url": "https://your-service.example.com/callbacks/agent-done", "callback_secret": "your-hmac-secret"})\nreq, _ := http.NewRequest("POST", "${invokeURL}", bytes.NewReader(body))\nreq.Header.Set("Content-Type", "application/json")\nreq.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)`;
  }

  if (mode === 'chat') {
    const msg = en ? 'Inspect the sandbox environment and write /workspace/outputs/env.md' : '帮我检查沙箱环境并写入 /workspace/outputs/env.md';
    if (lang === 'curl') return `curl -N -sS -X POST "${chatURL}" \\\n  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \\\n  -d '{"task":"${n}","message":"${msg}"}'`;
    if (lang === 'py') return `import os, requests\nwith requests.post("${chatURL}", headers={"Authorization": f"Bearer {os.environ['APEX_API_KEY']}"}, json={"task": "${n}", "message": "${msg}"}, stream=True, timeout=300) as r:\n    for line in r.iter_lines(decode_unicode=True):\n        if line and line.startswith("data:"): print(line[5:].strip())`;
    return `req, _ := http.NewRequest("POST", "${chatURL}", strings.NewReader(\`{"task":"${n}","message":"${msg}"}\`))\nreq.Header.Set("Content-Type", "application/json")\nreq.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, _ := (&http.Client{}).Do(req); defer resp.Body.Close()\nfor sc := bufio.NewScanner(resp.Body); sc.Scan(); {\n    if l := sc.Text(); strings.HasPrefix(l, "data:") { fmt.Println(strings.TrimSpace(strings.TrimPrefix(l, "data:"))) }\n}`;
  }

  if (mode === 'a2a') {
    const msg = en ? 'Inspect the current workspace and report a brief summary' : '请检查当前工作区并汇报概要';
    const rpcBody = `{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"msg-1","contextId":"conv-1","role":"ROLE_USER","parts":[{"text":"${msg}"}]}}}`;
    if (lang === 'curl') return `# ${en ? '1. Fetch A2A Agent Card' : '1. 拉取 A2A Agent Card'}\ncurl -sS "${cardURL}" -H "Authorization: Bearer $APEX_API_KEY"\n# ${en ? '2. SendMessage' : '2. SendMessage'}\ncurl -sS -X POST "${rpcURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "A2A-Version: 1.0" -H "Content-Type: application/json" -d '${rpcBody}'\n# 3. GetTask / SendStreamingMessage\ncurl -sS -X POST "${rpcURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "A2A-Version: 1.0" -H "Content-Type: application/json" -d '{"jsonrpc":"2.0","id":2,"method":"GetTask","params":{"id":"<TASK_ID>"}}'`;
    if (lang === 'ts') return `const headers = { Authorization: \`Bearer \${process.env.APEX_API_KEY}\`, 'A2A-Version': '1.0', 'Content-Type': 'application/json' };\nconst card = await fetch('${cardURL}', { headers }).then((r) => r.json());\nconst res = await fetch(card.supportedInterfaces[0].url, { method: 'POST', headers, body: '${rpcBody}' }).then((r) => r.json());\nconsole.log(res.result.task);`;
    if (lang === 'py') return `import os, requests\nheaders = {"Authorization": f"Bearer {os.environ['APEX_API_KEY']}", "A2A-Version": "1.0"}\ncard = requests.get("${cardURL}", headers=headers, timeout=15).json()\nres = requests.post(card["supportedInterfaces"][0]["url"], headers=headers, json=${rpcBody}, timeout=190).json()\nprint(res["result"]["task"])`;
    return `req, _ := http.NewRequest("POST", "${rpcURL}", strings.NewReader(\`${rpcBody}\`))\nreq.Header.Set("Content-Type", "application/json"); req.Header.Set("A2A-Version", "1.0")\nreq.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, err := (&http.Client{Timeout: 190 * time.Second}).Do(req)`;
  }

  // lifecycle
  if (lang === 'curl') return `# ${en ? '1. Deploy instance' : '1. 部署实例'}\ncurl -sS -X POST "${FULL_RPC_BASE}/agent.create" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"name":"biz-agent-1","runner":"builtin-react","gateway_name":"${ctx.defaultGateway || 'platform-ai-gw'}"}'\n# ${en ? '2. List artifacts' : '2. 查询产物'}\ncurl -sS -X POST "${artURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"task":"${n}"}'\n# ${en ? '3. Suspend environment' : '3. 休眠环境'}\ncurl -sS -X POST "${suspendURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"task":"${n}"}'`;
  if (lang === 'py') return `import os, requests\nh = {"Authorization": f"Bearer {os.environ['APEX_API_KEY']}"}\nrequests.post("${FULL_RPC_BASE}/agent.create", headers=h, json={"name": "biz-agent-1", "runner": "builtin-react", "gateway_name": "${ctx.defaultGateway || 'platform-ai-gw'}"}).raise_for_status()\nprint(requests.post("${artURL}", headers=h, json={"task": "${n}"}).json())\nrequests.post("${suspendURL}", headers=h, json={"task": "${n}"}).raise_for_status()`;
  return `// ${en ? 'Create' : '创建'}: POST ${FULL_RPC_BASE}/agent.create | ${en ? 'Artifacts' : '产物'}: POST ${artURL} | ${en ? 'Suspend' : '休眠'}: POST ${suspendURL}\nreq, _ := http.NewRequest("POST", "${artURL}", strings.NewReader(\`{"task":"${n}"}\`))\nreq.Header.Set("Content-Type", "application/json"); req.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, _ := (&http.Client{}).Do(req); defer resp.Body.Close(); io.Copy(os.Stdout, resp.Body)`;
}

export function buildTeamSnippet(mode: 'run' | 'stream' | 'board', lang: CodeLang, ctx: SnippetCtx, uiLang: Lang = getLang()): string {
  const en = uiLang === 'en';
  const id = ctx.teamID || 'my-team';
  const leader = ctx.leaderTask || `team-${id}-leader`;
  const runURL = `${FULL_RPC_BASE}/team.run`;
  const boardListURL = `${FULL_RPC_BASE}/team.listBoard`;
  const boardPostURL = `${FULL_RPC_BASE}/team.postBoard`;
  const streamURL = `${FULL_RPC_BASE}/agent.invokeStream`;
  const base = origin();

  if (mode === 'board') {
    const note = en ? 'Please focus on concurrency safety checks' : '请重点检查并发安全';
    return `# ${en ? '1. Read shared Team Board' : '1. 读取协作共享消息板'}\ncurl -sS -X POST "${boardListURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"team_id":"${id}","limit":50}'\n# ${en ? '2. Post an external note' : '2. 外部系统写入指令'}\ncurl -sS -X POST "${boardPostURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"team_id":"${id}","from":"ci-bot","to":"all","content":"${note}"}'\n# ${en ? '3. List teams' : '3. 查询团队列表'}\ncurl -sS -X POST "${FULL_RPC_BASE}/team.list" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{}'`;
  }
  if (mode === 'stream') {
    const msg = en ? 'Coordinate the team to complete the task and write /workspace/outputs/summary.md' : '请协同团队完成当前任务并写入 /workspace/outputs/summary.md';
    if (lang === 'curl') return `curl -N -sS -X POST "${streamURL}" -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" -d '{"task":"${leader}","message":"${msg}"}'`;
    if (lang === 'py') return `import json, os, requests\nwith requests.post("${streamURL}", headers={"Authorization": f"Bearer {os.environ['APEX_API_KEY']}"}, json={"task": "${leader}", "message": "${msg}"}, stream=True, timeout=300) as r:\n    for line in r.iter_lines(decode_unicode=True):\n        if line and line.startswith("data:"):\n            ev = json.loads(line[5:].strip())\n            if ev.get("type") == "delta": print(ev.get("content", ""), end="", flush=True)`;
    return `req, _ := http.NewRequest("POST", "${streamURL}", strings.NewReader(\`{"task":"${leader}","message":"${msg}"}\`))\nreq.Header.Set("Content-Type", "application/json"); req.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, _ := (&http.Client{}).Do(req); defer resp.Body.Close()\nfor sc := bufio.NewScanner(resp.Body); sc.Scan(); { if l := sc.Text(); strings.HasPrefix(l, "data:") { fmt.Println(strings.TrimPrefix(l, "data:")) } }`;
  }
  const goal = en ? 'Delegate specialist agents in parallel to analyze the codebase, write /workspace/outputs/arch.md, and summarize findings' : '并行委派专职 Agent 分析代码库并输出 /workspace/outputs/arch.md，最后汇总给我';
  if (lang === 'curl') return `curl -sS -X POST "${runURL}" \\\n  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \\\n  -d '{"team_id":"${id}","goal":"${goal}","timeout_seconds":300}'`;
  if (lang === 'ts') return `import { ApexClient } from '@apex-agent/sdk';\nconst client = new ApexClient({ baseUrl: '${base}', apiKey: process.env.APEX_API_KEY! });\nconst data = await client.runTeam('${id}', { goal: '${goal}', timeout_seconds: 300 });\nconsole.log(data.result.content);`;
  if (lang === 'py') return `import os\nfrom apex_sdk import ApexClient, RunTeamRequest\nclient = ApexClient(base_url="${base}", api_key=os.environ["APEX_API_KEY"])\ndata = client.run_team("${id}", RunTeamRequest(goal="${goal}", timeout_seconds=300))\nprint("${en ? 'Final Summary' : '最终汇报'}:\\n", data.result.content)\nfor art in data.result.artifacts: print("${en ? 'Artifact' : '产物'}:", art.filename, art.download_path)`;
  return `body, _ := json.Marshal(map[string]any{"team_id": "${id}", "goal": "${goal}", "timeout_seconds": 300})\nreq, _ := http.NewRequest("POST", "${runURL}", bytes.NewReader(body))\nreq.Header.Set("Content-Type", "application/json"); req.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, err := (&http.Client{Timeout: 310 * time.Second}).Do(req)\nif err != nil { return err }; defer resp.Body.Close()\nvar res struct { Data struct { Result struct { Content string \`json:"content"\` } \`json:"result"\` } \`json:"data"\` }\n_ = json.NewDecoder(resp.Body).Decode(&res)`;
}

export function buildPlatformSnippet(lang: CodeLang, ctx: SnippetCtx): string {
  const gw = ctx.defaultGateway || 'platform-ai-gw';
  const baseURL = ctx.defaultBaseURL || 'https://api.openai.com/v1';
  if (lang === 'curl') return `curl -sS -X POST "${FULL_RPC_BASE}/model.upsert" \\\n  -H "Authorization: Bearer $APEX_API_KEY" -H "Content-Type: application/json" \\\n  -d '{"id":"claude-sonnet","name":"Claude Sonnet 4.5","api_protocol":"anthropic-messages","base_url":"${baseURL}","model_id":"claude-sonnet-4-5","auth_header_mode":"x-api-key","api_key":"sk-ant-...","gateway_name":"${gw}"}'`;
  if (lang === 'ts') return `import { ApexClient, verifyWebhookSignature } from '@apex-agent/sdk';\nconst client = new ApexClient({ baseUrl: '${origin()}', apiKey: process.env.APEX_API_KEY! });\nconst models = await client.callRpc('model.list', {});\nconst valid = await verifyWebhookSignature(process.env.WEBHOOK_SECRET!, req.headers['x-apex-timestamp'], rawBody, req.headers['x-apex-signature-256']);`;
  if (lang === 'py') return `import os, requests\nheaders = {"Authorization": f"Bearer {os.environ['APEX_API_KEY']}"}\nwith open("main.py", "rb") as f:\n    b = requests.post("${FULL_RPC_BASE}/files/workspaces/upload", headers=headers, files=[("files", ("main.py", f))], data={"paths": ["src/main.py"], "extract_archives": "true"}).json()\nws = requests.post("${FULL_RPC_BASE}/workspace.create", headers=headers, json={"name": "ws-my-project", "gateway_name": "${gw}", "base_runner": "builtin-react", "upload_bundles": [b]}).json()\nprint(ws["data"])`;
  return `req, _ := http.NewRequest("POST", "${FULL_RPC_BASE}/model.list", strings.NewReader("{}"))\nreq.Header.Set("Content-Type", "application/json"); req.Header.Set("Authorization", "Bearer "+os.Getenv("APEX_API_KEY"))\nresp, err := (&http.Client{}).Do(req); if err != nil { return err }\ndefer resp.Body.Close(); raw, _ := io.ReadAll(resp.Body); fmt.Println(string(raw))`;
}

export function buildSDKCards(lang: 'ts' | 'py' | 'go', ctx: SnippetCtx, uiLang: Lang = getLang()): { title: string; pkgPath: string; runtimeNote: string; cards: Array<{ title: string; code: string }> } {
  const en = uiLang === 'en';
  const n = ctx.taskName || 'my-agent-1';
  const tenant = ctx.tenant || 'default';
  const base = origin();
  const prompt1 = en ? 'Analyze the workspace and generate a summary report' : '分析当前工作区并生成总结报告';
  const prompt2 = en ? 'Provide optimization recommendations based on the analysis above' : '基于上面的分析给出优化建议';
  if (lang === 'py') {
    return {
      title: 'Python SDK',
      pkgPath: 'apex-agent-sdk · sdk/python',
      runtimeNote: en
        ? 'Zero third-party dependencies, Python 3.9+ stdlib only, providing both sync ApexClient and async AsyncApexClient'
        : '零第三方依赖，仅使用 Python 3.9+ 标准库，同时提供同步 ApexClient 与异步 AsyncApexClient',
      cards: [
        { title: en ? '1. Install & Initialize Client' : '1. 安装与初始化客户端', code: `# ${en ? 'Local install' : '本地安装'}：pip install -e ./sdk/python\nimport os\nfrom apex_sdk import ApexClient\nclient = ApexClient(base_url="${base}", api_key=os.environ["APEX_API_KEY"], tenant_id="${tenant}")` },
        { title: en ? '2. Sync Invoke & End-User Session Isolation' : '2. 同步调用与终端用户会话隔离', code: `from apex_sdk import InvokeRequest\n# ${en ? 'Pass end_user_id to forward X-End-User-Id and isolate sessions' : '单次请求通过 end_user_id 透传 X-End-User-Id，隔离会话和上下文'}\nres = client.invoke_task("${n}", InvokeRequest(message="${prompt1}", session_id="default", timeout_seconds=180), end_user_id="user-42")\nprint(res.run_id, res.content, res.artifacts)` },
        { title: en ? '3. SSE Streaming Chat & Async Client' : '3. SSE 流式对话与异步客户端', code: `from apex_sdk import ChatRequest\nfor ev in client.stream_chat("${n}", ChatRequest(message="${prompt2}", session_id="default"), end_user_id="user-42"):\n    if ev.event == "thinking": print("[${en ? 'thinking' : '思考'}]", ev.content)\n    elif ev.event == "tool_call": print("[${en ? 'tool' : '工具'}]", ev.tool, ev.tool_input)\n    elif ev.event == "delta" and ev.content: print(ev.content, end="", flush=True)\n    elif ev.event == "done": print("\\n${en ? 'Done' : '完成'}:", ev.run_id)\n# ${en ? 'Use AsyncApexClient for FastAPI / asyncio workloads' : 'FastAPI / asyncio 场景可直接使用 AsyncApexClient'}` },
        { title: en ? '4. Per-User Usage, OpenAPI Spec & Webhook Verification' : '4. 按用户查询账单、拉取规范与 Webhook 验签', code: `from apex_sdk import RunStatsQuery, verify_webhook_signature\nstats = client.get_run_stats(RunStatsQuery(task="${n}", range="7d", end_user_id="user-42"))\nprint(stats.total_runs, stats.estimated_cost, stats.by_end_user)\nspec_yaml = client.openapi_yaml()\nvalid = verify_webhook_signature(os.environ["WEBHOOK_SECRET"], headers["X-Apex-Timestamp"], raw_body, headers["X-Apex-Signature-256"])` },
        { title: en ? '5. Standalone Sandbox & Persistent Files' : '5. 独立沙箱执行与持久化文件', code: `from apex_sdk import SandboxClient, SandboxExecRequest\nsb = SandboxClient(base_url="${base}", api_key=os.environ["APEX_API_KEY"], end_user_id="user-42")\nsb.write_file("proj-1", "main.py", content="print('hello sandbox')\\n")\nres = sb.exec(SandboxExecRequest(template="base", storage_key="proj-1", command=["python3", "main.py"], wait_seconds=30))\nprint(res.status, res.duration_ms, res.output)` },
      ],
    };
  }
  if (lang === 'go') {
    return {
      title: 'Go SDK',
      pkgPath: 'github.com/NeverTeaser/apex/pkg/sdk',
      runtimeNote: en
        ? 'Zero third-party dependencies, Go stdlib only — ideal for backend BFFs, microservices, and CI/CD pipelines'
        : '零第三方依赖，仅使用 Go 标准库，适合后端 BFF、微服务与 CI/CD 任务编排',
      cards: [
        { title: en ? '1. Import & Initialize Client' : '1. 导入与初始化客户端', code: `// go get github.com/NeverTeaser/apex/pkg/sdk\nimport ("context"; "os"; "github.com/NeverTeaser/apex/pkg/sdk")\nclient := sdk.New("${base}", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")), sdk.WithTenant("${tenant}"))` },
        { title: en ? '2. Sync Invoke & End-User Session Isolation' : '2. 同步调用与终端用户会话隔离', code: `// ${en ? 'Use ForEndUser to forward X-End-User-Id and isolate sessions' : '通过 ForEndUser 透传 X-End-User-Id，隔离会话和上下文'}\nres, err := client.InvokeTask(ctx, "${n}", sdk.InvokeRequest{Message: "${prompt1}", SessionID: "default", TimeoutSeconds: 180}, sdk.ForEndUser("user-42"))\nif err != nil { return err }\nfmt.Println(res.RunID, res.Content)` },
        { title: en ? '3. SSE Streaming Chat & Event Subscription' : '3. SSE 流式对话与过程事件订阅', code: `err := client.ChatTaskStream(ctx, "${n}", sdk.ChatRequest{Message: "${prompt2}", SessionID: "default"}, func(ev sdk.StreamEvent) error {\n    switch ev.Event {\n    case "thinking": fmt.Printf("[${en ? 'thinking' : '思考'}] %s\\n", ev.Content)\n    case "tool_call": fmt.Printf("[${en ? 'tool' : '工具'}] %s %s\\n", ev.Tool, ev.ToolInput)\n    case "delta": fmt.Print(ev.Content)\n    case "done": fmt.Printf("\\n${en ? 'Done' : '完成'}, run_id=%s\\n", ev.RunID)\n    }\n    return nil\n}, sdk.ForEndUser("user-42"))` },
        { title: en ? '4. Per-User Usage, OpenAPI Spec & Webhook Verification' : '4. 按用户查询账单、拉取规范与 Webhook 验签', code: `stats, _ := client.GetRunStats(ctx, sdk.RunStatsQuery{Task: "${n}", Range: "7d", EndUserID: "user-42"})\nfmt.Println(stats.TotalRuns, stats.EstimatedCost, stats.ByEndUser)\nspecYAML, _ := client.OpenAPIYAML(ctx)\nok := sdk.VerifyWebhookSignature(os.Getenv("WEBHOOK_SECRET"), r.Header.Get("X-Apex-Timestamp"), rawBody, r.Header.Get("X-Apex-Signature-256"))` },
        { title: en ? '5. Standalone Sandbox & Persistent Files' : '5. 独立沙箱执行与持久化文件', code: `sb := sdk.NewSandboxClient("${base}", sdk.WithAPIKey(os.Getenv("APEX_API_KEY")), sdk.WithEndUser("user-42"))\n_, _ = sb.WriteFile(ctx, sdk.StorageWriteRequest{StorageKey: "proj-1", Path: "main.py", Content: "print('hello sandbox')\\n"})\nres, err := sb.Exec(ctx, sdk.SandboxExecRequest{Template: "base", StorageKey: "proj-1", Command: []string{"python3", "main.py"}, WaitSeconds: 30})\nfmt.Println(res.Status, res.DurationMs, res.Output, err)` },
      ],
    };
  }
  return {
    title: 'TypeScript SDK',
    pkgPath: '@apex-agent/sdk · sdk/ts',
    runtimeNote: en
      ? 'Zero runtime dependencies using native fetch, ReadableStream, and WebCrypto — compatible with Node 20+, Deno, Bun, and edge runtimes'
      : '零运行时依赖，基于原生 fetch、ReadableStream 与 WebCrypto，兼容 Node 20+、Deno、Bun 与边缘运行时',
    cards: [
      { title: en ? '1. Import & Initialize Client' : '1. 引入与初始化客户端', code: `import { ApexClient } from '@apex-agent/sdk';\nconst client = new ApexClient({ baseUrl: '${base}', apiKey: process.env.APEX_API_KEY!, tenantId: '${tenant}' });` },
      { title: en ? '2. Sync Invoke & End-User Session Isolation' : '2. 同步调用与终端用户会话隔离', code: `// ${en ? 'Pass endUserId to forward X-End-User-Id and isolate sessions' : '单次请求通过 endUserId 透传 X-End-User-Id 隔离会话'}\nconst res = await client.invokeTask('${n}', { message: '${prompt1}', session_id: 'default', timeout_seconds: 180 }, { endUserId: 'user-42' });\nconsole.log(res.run_id, res.content, res.artifacts);` },
      { title: en ? '3. SSE Streaming Chat & Event Handling' : '3. SSE 流式对话与过程事件处理', code: `for await (const ev of client.streamChat('${n}', { message: '${prompt2}', session_id: 'default' }, { endUserId: 'user-42' })) {\n  if (ev.event === 'thinking') console.log('[${en ? 'thinking' : '思考'}]', ev.content);\n  if (ev.event === 'tool_call') console.log('[${en ? 'tool' : '工具'}]', ev.tool, ev.tool_input);\n  if (ev.event === 'delta') process.stdout.write(ev.content ?? '');\n  if (ev.event === 'done') console.log('\\n${en ? 'Done' : '完成'}:', ev.run_id);\n}` },
      { title: en ? '4. Per-User Usage, OpenAPI Spec & Webhook Verification' : '4. 按用户查询账单、拉取规范与 Webhook 验签', code: `import { verifyWebhookSignature } from '@apex-agent/sdk';\nconst stats = await client.getRunStats({ task: '${n}', range: '7d', end_user_id: 'user-42' });\nconsole.log(stats.total_runs, stats.estimated_cost, stats.by_end_user);\nconst specYaml = await client.openApiYaml();\nconst valid = await verifyWebhookSignature(process.env.WEBHOOK_SECRET!, req.headers['x-apex-timestamp'], rawBody, req.headers['x-apex-signature-256']);` },
      { title: en ? '5. Standalone Sandbox & Persistent Files' : '5. 独立沙箱执行与持久化文件', code: `import { createSandboxClient } from '@apex-agent/sdk';\nconst sb = createSandboxClient({ baseUrl: '${base}', apiKey: process.env.APEX_API_KEY!, endUserId: 'user-42' });\nawait sb.writeFile({ storage_key: 'proj-1', path: 'main.py', content: "print('hello sandbox')\\n" });\nconst res = await sb.exec({ template: 'base', storage_key: 'proj-1', command: ['python3', 'main.py'], wait_seconds: 30 });\nconsole.log(res.status, res.duration_ms, res.output);` },
    ],
  };
}
