import { useEffect, useState } from 'react';
import { ArrowUpRight, Copy, Download } from 'lucide-react';
import { APP_BASE, FULL_RPC_BASE, artifactDownloadURL, getActiveTenant, hubAPI } from '../lib/api';
import { useI18n, type TranslateFn } from '../lib/i18n';
import { buildAgentSnippet, buildTeamSnippet, type CodeLang } from '../lib/snippets';
import type { AgentTeam, MCPServerItem, SkillItem, TemplateSkill } from '../types/api';
import { MarkdownView } from './MarkdownView';
import { AdvancedSection, Btn, CLS, CodeBox, Field, Modal, SectionCard, Spinner, Tabs, ToggleChip, toggleItem } from './ui';

const LibLink = ({ label, onClick }: { label: string; onClick: () => void }) => (
  <button type="button" onClick={onClick} className="inline-flex items-center gap-0.5 font-medium text-indigo-600 hover:underline dark:text-indigo-400">
    {label}<ArrowUpRight className="h-3 w-3" />
  </button>
);

const EndpointStrip = ({ label, url, tone = 'slate', btnLabel, onCopy }: { label: string; url: string; tone?: 'slate' | 'blue'; btnLabel?: string; onCopy: (t: string) => void }) => {
  const { t } = useI18n();
  return (
    <div className={`flex items-center justify-between gap-2 rounded-lg border px-3 py-2 font-mono text-xs ${tone === 'blue' ? 'border-indigo-200/80 bg-indigo-50/70 dark:border-indigo-500/30 dark:bg-indigo-500/10' : 'border-zinc-200 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#0D1017]'}`}>
      <div className="truncate"><span className={`mr-2 font-bold ${tone === 'blue' ? 'text-emerald-600 dark:text-emerald-400' : 'text-indigo-600 dark:text-indigo-400'}`}>{label}</span><span>{url}</span></div>
      <Btn size="xs" variant={tone === 'blue' ? 'soft' : 'secondary'} onClick={() => onCopy(url)}>{btnLabel ?? t('复制地址', 'Copy URL')}</Btn>
    </div>
  );
};

/* --- 1. API Integration Modals --- */
export function IntegrateModal({ taskName, onClose, onOpenDebug, onCopy }: { taskName: string | null; onClose: () => void; onOpenDebug: (name: string) => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<'invoke' | 'async' | 'chat' | 'a2a' | 'life'>('invoke');
  const [lang, setLang] = useState<CodeLang>('curl');
  const n = taskName || 'my-agent-1', tenant = getActiveTenant() || 'default', base = `${window.location.origin}${APP_BASE}`;
  const endpoint = mode === 'invoke' || mode === 'async' ? `${FULL_RPC_BASE}/agent.invoke` : mode === 'chat' ? `${FULL_RPC_BASE}/agent.invokeStream` : mode === 'a2a' ? `${base}/a2a/${tenant}/${n}` : `${FULL_RPC_BASE}/agent.create`;
  return (
    <Modal open={Boolean(taskName)} title={`API · ${n}`} wide onClose={onClose} footer={<><Btn onClick={() => { onClose(); onOpenDebug(n); }}>{t('发送消息', 'Send Message')}</Btn><Btn variant="primary" onClick={onClose}>{t('完成', 'Done')}</Btn></>}>
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={mode} onChange={setMode} items={[{ id: 'invoke', label: t('同步调用', 'Sync Invoke') }, { id: 'async', label: t('异步+回调', 'Async + Webhook') }, { id: 'chat', label: t('流式调用', 'Streaming') }, { id: 'a2a', label: 'A2A' }, { id: 'life', label: t('生命周期', 'Lifecycle') }]} />
          <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'go', label: 'Go' }, { id: 'py', label: 'Python' }]} />
        </div>
        {mode === 'a2a' && <EndpointStrip label="CARD" url={`${base}/a2a/${tenant}/${n}/.well-known/agent-card.json`} tone="blue" btnLabel={t('复制 Card URL', 'Copy Card URL')} onCopy={onCopy} />}
        <EndpointStrip label={mode === 'a2a' ? 'A2A' : 'RPC'} url={endpoint} onCopy={onCopy} />
        <CodeBox code={buildAgentSnippet(mode, lang, { taskName: n, tenant })} lang={lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : 'go'} onCopy={onCopy} />
      </div>
    </Modal>
  );
}

export function TeamIntegrateModal({ team, onClose, onCopy }: { team: AgentTeam | null; onClose: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<'run' | 'stream' | 'board'>('run');
  const [lang, setLang] = useState<CodeLang>('curl');
  const id = team?.id || 'my-team', leaderTask = team?.leader_task || `team-${id}-leader`;
  const endpoint = mode === 'run' ? `${FULL_RPC_BASE}/team.run` : mode === 'stream' ? `${FULL_RPC_BASE}/agent.invokeStream` : `${FULL_RPC_BASE}/team.listBoard`;
  return (
    <Modal open={Boolean(team)} wide title={`API · ${team?.name || id}`} onClose={onClose} footer={<Btn variant="primary" onClick={onClose}>{t('完成', 'Done')}</Btn>}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={mode} onChange={setMode} items={[{ id: 'run', label: t('同步运行', 'Sync Run') }, { id: 'stream', label: t('流式调用', 'Streaming') }, { id: 'board', label: t('消息板', 'Message Board') }]} />
          {mode !== 'board' && <Tabs value={lang} onChange={setLang} items={[{ id: 'curl', label: 'cURL' }, { id: 'py', label: 'Python' }, { id: 'go', label: 'Go' }]} />}
        </div>
        <EndpointStrip label="RPC" url={endpoint} onCopy={onCopy} />
        <CodeBox code={buildTeamSnippet(mode, lang, { teamID: id, leaderTask })} lang={mode === 'board' || lang === 'curl' ? 'bash' : lang === 'py' ? 'python' : 'go'} onCopy={onCopy} />
      </div>
    </Modal>
  );
}

/* --- 2. Register Custom Agent Modal --- */
const buildStarterPython = (t: TranslateFn) => `#!/usr/bin/env python3
import json, os
from pathlib import Path
from urllib.request import Request, urlopen

def emit(ev): print(json.dumps(ev, ensure_ascii=False), flush=True)
prompt = os.environ.get("AGENT_PROMPT", "").strip()
base_url = os.environ.get("AI_BASE_URL", "https://api.openai.com/v1").rstrip("/")
model, api_key = os.environ.get("AI_MODEL", "gpt-4o-mini"), os.environ.get("OPENAI_API_KEY", "placeholder")
emit({"type": "thinking", "content": f"${t('正在通过 AX 网关调用 {model} 处理任务...', 'Calling {model} via AX Gateway...')}"})
req = Request(f"{base_url}/chat/completions", data=json.dumps({"model": model, "messages": [{"role": "user", "content": prompt}]}).encode(), headers={"Content-Type": "application/json", "Authorization": f"Bearer {api_key}"})
with urlopen(req, timeout=120) as resp: answer = json.load(resp)["choices"][0]["message"]["content"]
out = Path("/workspace/outputs"); out.mkdir(parents=True, exist_ok=True)
(out / "custom-result.md").write_text(f"# Agent Output\\n\\n{answer}\\n", encoding="utf-8")
emit({"type": "delta", "content": answer})
`;

export function RegisterTemplateModal({ open, onClose, onOpenSpec, onNavigate, onRegistered, onNotify }: {
  open: boolean; onClose: () => void; onOpenSpec: () => void;
  onNavigate?: (target: 'skills' | 'mcps') => void; onRegistered: () => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const [f, setF] = useState(() => ({
    mode: 'script' as 'script' | 'image' | 'acp' | 'omp-pi', baseRunner: 'builtin-react' as 'builtin-react' | 'omp' | 'pi',
    id: '', name: '', desc: '', image: '', cmd: 'python3 /workspace/agent.py', filePath: 'agent.py', fileContent: buildStarterPython(t),
    selectedSkillIDs: [] as string[], selectedMCPIDs: [] as string[], showCustomMCP: false, showCustomSkills: false, showAdv: false,
    mcpJSON: '', systemPrompt: '', skills: [{ name: '', content: '' }] as TemplateSkill[],
  }));
  const [lib, setLib] = useState<{ skills: SkillItem[]; mcps: MCPServerItem[] }>({ skills: [], mcps: [] });
  const [saving, setSaving] = useState(false);
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) => setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) }));

  useEffect(() => {
    if (!open) return;
    setF((prev) => ({ ...prev, showAdv: false }));
    Promise.all([hubAPI.listSkills().catch(() => ({ skills: [] })), hubAPI.listMCPServers().catch(() => ({ mcp_servers: [] }))])
      .then(([s, m]) => setLib({ skills: s.skills || [], mcps: (m.mcp_servers || []).filter((x) => x.enabled) }));
  }, [open]);

  const handleSubmit = async () => {
    if (!f.name.trim() && !f.id.trim()) return onNotify(t('请填写运行时名称', 'Please enter a runtime name'), 'err');
    if (f.mode !== 'omp-pi' && !f.cmd.trim()) return onNotify(t('请填写启动命令', 'Please enter a startup command'), 'err');
    const cleanSkills = f.skills.map((s) => ({ name: s.name.trim(), content: s.content.trim() })).filter((s) => s.name || s.content);
    const hasCaps = f.mode === 'omp-pi' || f.mode === 'acp';
    const supportsMCP = f.mode === 'acp' || f.baseRunner === 'builtin-react' || f.baseRunner === 'omp';
    setSaving(true);
    try {
      const created = await hubAPI.registerTemplate({
        ...(f.id.trim() ? { id: f.id.trim() } : {}),
        name: f.name.trim() || f.id.trim(), description: f.desc.trim(),
        base_runner: f.mode === 'omp-pi' ? f.baseRunner : f.mode === 'acp' ? 'acp' : 'cli-json', command: f.mode === 'omp-pi' ? '' : f.cmd.trim(),
        image: f.mode !== 'script' ? f.image.trim() : '', files: f.mode === 'script' ? [{ path: f.filePath.trim() || 'agent.py', content: f.fileContent }] : [],
        ...(hasCaps && supportsMCP && f.selectedMCPIDs.length ? { mcp_bindings: f.selectedMCPIDs.map((mcp_id) => ({ mcp_id })) } : {}),
        ...(hasCaps && supportsMCP && f.mcpJSON.trim() ? { mcp_json: f.mcpJSON.trim() } : {}),
        ...(hasCaps && f.selectedSkillIDs.length ? { skill_ids: f.selectedSkillIDs } : {}),
        ...(hasCaps && cleanSkills.length ? { skills: cleanSkills } : {}),
        ...(hasCaps && f.systemPrompt.trim() ? { system_prompt: f.systemPrompt.trim() } : {}),
      });
      onNotify(t('自定义运行时 {name} 已注册', 'Registered custom runtime {name}', { name: created?.name || created?.id || f.name.trim() }), 'ok'); onRegistered(); onClose();
    } catch (err) { onNotify(t('注册失败: {err}', 'Registration failed: {err}', { err: (err as Error).message }), 'err'); } finally { setSaving(false); }
  };

  return (
    <Modal open={open} title={t('注册运行时', 'Register Runtime')} wide onClose={onClose} footer={<><Btn onClick={onOpenSpec}>{t('开发规范', 'Dev Spec')}</Btn><Btn onClick={onClose}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={saving} onClick={() => void handleSubmit()}>{saving ? t('注册中...', 'Registering...') : t('注册', 'Register')}</Btn></>}>
      <div className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Tabs value={f.mode} onChange={(m) => patch({ mode: m, ...(m === 'script' ? { cmd: 'python3 /workspace/agent.py' } : m === 'image' ? { cmd: '/usr/local/bin/my-agent' } : m === 'acp' ? { cmd: 'opencode acp' } : {}) })} items={[{ id: 'script', label: t('脚本', 'Script') }, { id: 'image', label: t('镜像', 'Image') }, { id: 'acp', label: t('ACP 协议', 'ACP Protocol') }, { id: 'omp-pi', label: t('基于内置引擎', 'Built-in Engine') }]} />
          {f.mode === 'script' && <Btn variant="soft" size="xs" onClick={() => patch({ fileContent: buildStarterPython(t) })}>{t('重置示例', 'Reset Example')}</Btn>}
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label={t('名称 *', 'Name *')}><input value={f.name} onChange={(e) => patch({ name: e.target.value })} placeholder={f.mode === 'acp' ? 'OpenCode ACP' : t('例如：周报助手', 'e.g. Report Helper')} className={CLS.input} /></Field>
          <Field label={t('描述', 'Description')}><input value={f.desc} onChange={(e) => patch({ desc: e.target.value })} placeholder={t('可选', 'Optional')} className={CLS.input} /></Field>
        </div>
        {f.mode !== 'script' && <Field label={f.mode === 'omp-pi' ? t('镜像地址，留空使用引擎默认镜像', 'Image URL, leave blank for engine default') : t('镜像地址', 'Image URL')}><input value={f.image} onChange={(e) => patch({ image: e.target.value })} placeholder="ghcr.io/example/opencode:v1" className={`${CLS.input} font-mono`} /></Field>}
        {f.mode !== 'omp-pi' && <Field label={f.mode === 'acp' ? t('ACP 启动命令', 'ACP Command') : t('启动命令', 'Startup Command')}><input value={f.cmd} onChange={(e) => patch({ cmd: e.target.value })} placeholder={f.mode === 'acp' ? 'opencode acp' : ''} className={`${CLS.input} font-mono`} /></Field>}
        {(f.mode === 'omp-pi' || f.mode === 'acp') && (
          <div className="space-y-3">
            {f.mode === 'omp-pi' && <Field label={t('底层引擎', 'Base Engine')}><Tabs value={f.baseRunner} onChange={(baseRunner) => patch({ baseRunner })} items={[{ id: 'builtin-react', label: t('默认运行时', 'Default Runtime') }, { id: 'omp', label: 'OMP' }, { id: 'pi', label: 'Pi' }]} /></Field>}
            {(f.mode === 'acp' || f.baseRunner === 'builtin-react' || f.baseRunner === 'omp') && (
              <SectionCard title={t('绑定连接器 · 已选 {n}', 'Bind Connectors · {n} selected', { n: f.selectedMCPIDs.length })} extra={<div className="flex items-center gap-2 text-[11px]">{onNavigate && <LibLink label={t('管理连接器', 'Manage Connectors')} onClick={() => onNavigate('mcps')} />}<button type="button" onClick={() => patch((p) => ({ showCustomMCP: !p.showCustomMCP }))} className="text-zinc-500 hover:underline dark:text-zinc-400">{f.showCustomMCP ? t('收起自定义 JSON', 'Hide Custom JSON') : t('自定义 JSON', 'Custom JSON')}</button></div>}>
                {!lib.mcps.length ? <p className="text-xs text-zinc-500 dark:text-zinc-400">{t('暂无已启用的连接器，可前往连接器接入后再勾选。', 'No enabled connectors. Add them in Connectors first.')}</p> : <div className="flex flex-wrap gap-1.5">{lib.mcps.map((m) => <ToggleChip key={m.id} accent="violet" active={f.selectedMCPIDs.includes(m.id)} label={m.name} onClick={() => patch((p) => ({ selectedMCPIDs: toggleItem(p.selectedMCPIDs, m.id) }))} />)}</div>}
                {f.showCustomMCP && <textarea rows={4} value={f.mcpJSON} onChange={(e) => patch({ mcpJSON: e.target.value })} placeholder='{"mcpServers": {...}}' className={`${CLS.textarea} font-mono`} />}
              </SectionCard>
            )}
            <SectionCard title={t('绑定技能库 Skill · 已选 {n}', 'Bind Library Skills · {n} selected', { n: f.selectedSkillIDs.length })} extra={<div className="flex items-center gap-2 text-[11px]">{onNavigate && <LibLink label={t('管理技能库', 'Manage Skills')} onClick={() => onNavigate('skills')} />}<button type="button" onClick={() => patch((p) => ({ showCustomSkills: !p.showCustomSkills }))} className="text-zinc-500 hover:underline dark:text-zinc-400">{f.showCustomSkills ? t('收起内联 Skill', 'Hide Inline Skills') : t('内联 Skill', 'Inline Skills')}</button></div>}>
              {!lib.skills.length ? <p className="text-xs text-zinc-500 dark:text-zinc-400">{t('暂无技能库 Skill，可前往技能库新建后再勾选。', 'No skills in library. Create them in the Skill Library first.')}</p> : <div className="flex flex-wrap gap-1.5">{lib.skills.map((sk) => <ToggleChip key={sk.id} active={f.selectedSkillIDs.includes(sk.id)} label={sk.name} onClick={() => patch((p) => ({ selectedSkillIDs: toggleItem(p.selectedSkillIDs, sk.id) }))} />)}</div>}
              {f.showCustomSkills && (
                <div className="space-y-2 pt-1">
                  <div className="flex justify-end"><Btn size="xs" onClick={() => patch((p) => ({ skills: [...p.skills, { name: '', content: '' }] }))}>{t('+ 添加 Skill', '+ Add Skill')}</Btn></div>
                  {f.skills.map((sk, idx) => (
                    <div key={idx} className="space-y-1.5 rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800 dark:bg-[#151822]">
                      <div className="flex items-center gap-2">
                        <input value={sk.name} onChange={(e) => patch((p) => ({ skills: p.skills.map((x, i) => (i === idx ? { ...x, name: e.target.value } : x)) }))} placeholder={t('Skill 名称', 'Skill name')} className={`${CLS.input} font-mono`} />
                        {f.skills.length > 1 && <button type="button" onClick={() => patch((p) => ({ skills: p.skills.filter((_, i) => i !== idx) }))} className="text-xs text-red-500 hover:underline">{t('移除', 'Remove')}</button>}
                      </div>
                      <textarea rows={3} value={sk.content} onChange={(e) => patch((p) => ({ skills: p.skills.map((x, i) => (i === idx ? { ...x, content: e.target.value } : x)) }))} placeholder={t('SKILL.md 内容', 'SKILL.md content')} className={`${CLS.textarea} font-mono`} />
                    </div>
                  ))}
                </div>
              )}
            </SectionCard>
          </div>
        )}
        {f.mode === 'script' && (
          <textarea rows={10} value={f.fileContent} onChange={(e) => patch({ fileContent: e.target.value })} className={`${CLS.textarea} bg-[#F7F8FB] font-mono`} />
        )}
        <AdvancedSection open={f.showAdv} onToggle={() => patch((p) => ({ showAdv: !p.showAdv }))} label={t('高级设置', 'Advanced')}>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('运行时 ID', 'Runtime ID')}><input value={f.id} onChange={(e) => patch({ id: e.target.value })} placeholder={t('留空自动生成', 'Auto-generated if blank')} className={`${CLS.input} font-mono`} /></Field>
            {f.mode === 'script' && <Field label={t('脚本路径', 'Script Path')}><input value={f.filePath} onChange={(e) => patch({ filePath: e.target.value })} className={`${CLS.input} font-mono`} /></Field>}
          </div>
          {(f.mode === 'omp-pi' || f.mode === 'acp') && (
            <Field label={t('系统提示词', 'System Prompt')}><textarea rows={6} value={f.systemPrompt} onChange={(e) => patch({ systemPrompt: e.target.value })} placeholder={t('可选', 'Optional')} className={`${CLS.textarea} min-h-[140px] resize-y leading-relaxed`} /></Field>
          )}
        </AdvancedSection>
      </div>
    </Modal>
  );
}

/* --- 3 & 4. Spec & Artifact Preview Modals --- */
export function SpecModal({ open, onClose, onOpenRegister, onCopy }: { open: boolean; onClose: () => void; onOpenRegister: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [md, setMd] = useState('');
  const [loadErr, setLoadErr] = useState('');
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!open) return;
    setLoading(true);
    setLoadErr('');
    hubAPI.getSpec().then((r) => setMd(r.markdown)).catch((e) => setLoadErr((e as Error).message)).finally(() => setLoading(false));
  }, [open]);
  const displayMd = loadErr ? t('加载失败: {err}', 'Failed to load: {err}', { err: loadErr }) : md;
  return (
    <Modal open={open} title={t('开发规范', 'Runtime Dev Spec')} wide onClose={onClose} footer={<><Btn onClick={() => { onClose(); onOpenRegister(); }}>{t('注册运行时', 'Register Runtime')}</Btn><Btn variant="primary" onClick={onClose}>{t('关闭', 'Close')}</Btn></>}>
      <div className="rounded-xl border border-zinc-200 bg-[#F7F8FB] p-4 dark:border-zinc-800 dark:bg-[#0D1017]">{loading ? <Spinner /> : <MarkdownView content={displayMd} onCopy={onCopy} />}</div>
    </Modal>
  );
}

export function ArtifactPreviewModal({ target, onClose, onCopy }: { target: { key: string; filename: string; downloadPath: string } | null; onClose: () => void; onCopy: (text: string) => void }) {
  const { t } = useI18n();
  const [content, setContent] = useState('');
  const [blobURL, setBlobURL] = useState('');
  const [loadErr, setLoadErr] = useState('');
  const [loading, setLoading] = useState(false);
  const [mode, setMode] = useState<'render' | 'raw'>('render');
  const isMd = Boolean(target && /\.md$/i.test(target.filename));
  const isImage = Boolean(target && /\.(png|jpe?g|webp|gif)$/i.test(target.filename));
  const isPDF = Boolean(target && /\.pdf$/i.test(target.filename));
  useEffect(() => {
    if (!target) return;
    let alive = true;
    let createdURL = '';
    setMode(/\.md$/i.test(target.filename) ? 'render' : 'raw');
    setLoading(true);
    setLoadErr('');
    setContent('');
    setBlobURL('');
    if (/\.(png|jpe?g|webp|gif|pdf)$/i.test(target.filename)) {
      hubAPI.fetchArtifactBlob(target.key)
        .then(({ blob }) => {
          if (!alive) return;
          createdURL = URL.createObjectURL(blob);
          setBlobURL(createdURL);
        })
        .catch((e) => { if (alive) setLoadErr((e as Error).message); })
        .finally(() => { if (alive) setLoading(false); });
    } else {
      hubAPI.fetchArtifactText(target.key)
        .then((txt) => { if (alive) setContent(txt); })
        .catch((e) => { if (alive) setLoadErr((e as Error).message); })
        .finally(() => { if (alive) setLoading(false); });
    }
    return () => {
      alive = false;
      if (createdURL) URL.revokeObjectURL(createdURL);
    };
  }, [target]);
  const displayContent = loadErr ? t('加载失败: {err}', 'Failed to load: {err}', { err: loadErr }) : content;
  return (
    <Modal open={Boolean(target)} title={target?.filename || t('产物预览', 'Artifact Preview')} wide onClose={onClose}
      headerExtra={isMd ? <Tabs value={mode} onChange={setMode} items={[{ id: 'render', label: t('渲染视图', 'Rendered') }, { id: 'raw', label: t('源码', 'Raw') }]} /> : undefined}
      footer={target && (<>{!isImage && !isPDF && <Btn onClick={() => onCopy(displayContent)}><Copy className="h-3.5 w-3.5" /> {t('复制内容', 'Copy Content')}</Btn>}<a href={artifactDownloadURL(target.downloadPath)} download className="inline-flex items-center gap-1.5 rounded-md bg-[#111318] px-3.5 py-1.5 text-xs font-medium text-white transition hover:bg-zinc-800 dark:bg-[#F3F4F8] dark:text-[#0B0D12] dark:hover:bg-white"><Download className="h-3.5 w-3.5" /> {t('下载文件', 'Download')}</a></>)}>
      <div className="rounded-xl border border-zinc-200 bg-[#F7F8FB] p-4 dark:border-zinc-800 dark:bg-[#0D1017]">
        {loading ? <Spinner /> : loadErr ? (
          <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px] leading-relaxed text-red-600 dark:text-red-400">{displayContent}</pre>
        ) : isImage && blobURL ? (
          <div className="flex justify-center"><img src={blobURL} alt={target?.filename || ''} className="max-h-[70vh] max-w-full rounded-lg object-contain" /></div>
        ) : isPDF && blobURL ? (
          <iframe src={blobURL} title={target?.filename || 'PDF'} className="h-[72vh] w-full rounded-lg border border-zinc-200 bg-white dark:border-zinc-800" />
        ) : mode === 'render' && isMd ? (
          <MarkdownView content={displayContent} onCopy={onCopy} />
        ) : (
          <pre className="whitespace-pre-wrap break-words font-mono text-[12.5px] leading-relaxed text-zinc-900 dark:text-zinc-100">{displayContent}</pre>
        )}
      </div>
    </Modal>
  );
}
