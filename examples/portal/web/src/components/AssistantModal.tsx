import { useEffect, useState } from 'react';
import { Sparkles } from 'lucide-react';
import type { Assistant, FriendlyCapability, SaveAssistantPayload } from '../types';
import { cx, Field, Overlay } from './ui';

const ICONS = ['sparkles', 'bot', 'book', 'code', 'briefcase', 'globe', 'chart', 'shield'];
const initForm = (e: Assistant | null, models: FriendlyCapability[]) => ({
  name: e?.name || '', description: e?.description || '', icon: e?.icon || 'sparkles',
  welcome: e ? e.welcome_message || '' : '你好！我是你的专属 AI 助手，有什么可以帮你？',
  promptsText: e ? (e.suggested_prompts || []).join('\n') : '帮我整理一份重点总结\n给我三个可执行建议',
  systemPrompt: e ? e.system_prompt || '' : '你是一位清晰、友好、专业的中文 AI 助手，善于先给核心结论再补充细节。',
  modelID: e?.model_config_id || models.find((m) => m.is_default)?.id || (e ? '' : models[0]?.id || ''),
  enableTools: e ? Boolean(e.tool_preset && e.tool_preset !== 'none') : false,
  skillIDs: e?.skill_ids || ([] as string[]), mcpIDs: e?.mcp_ids || ([] as string[]),
  visibility: (e?.visibility === 'private' ? 'private' : 'tenant') as 'private' | 'tenant',
});

export function AssistantModal({ open, editing, capabilities, onClose, onSaved, onSave }: {
  open: boolean; editing: Assistant | null; capabilities: FriendlyCapability[];
  onClose: () => void; onSaved: (s: Assistant) => void; onSave: (p: SaveAssistantPayload) => Promise<Assistant>;
}) {
  const [models, skills, mcps] = (['model', 'skill', 'mcp'] as const).map((k) => capabilities.filter((c) => c.kind === k));
  const [f, setF] = useState(() => initForm(editing, models));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => { if (open) { setError(''); setF(initForm(editing, models)); } }, [open, editing]);
  const patch = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((p) => ({ ...p, [k]: v }));
  const toggle = (k: 'skillIDs' | 'mcpIDs', id: string) => setF((p) => ({ ...p, [k]: p[k].includes(id) ? p[k].filter((x) => x !== id) : [...p[k], id] }));

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!f.name.trim()) return setError('请填写助手名称');
    setSaving(true); setError('');
    try {
      const saved = await onSave({
        id: editing?.id, name: f.name.trim(), description: f.description.trim(), icon: f.icon,
        welcome_message: f.welcome.trim(), suggested_prompts: f.promptsText.split('\n').map((s) => s.trim()).filter(Boolean),
        system_prompt: f.systemPrompt.trim(), model_config_id: f.modelID || undefined,
        enable_tools: f.enableTools, skill_ids: f.skillIDs, mcp_ids: f.mcpIDs, visibility: f.visibility,
      });
      onSaved(saved); onClose();
    } catch (err) { setError((err as Error).message); } finally { setSaving(false); }
  };

  const safeClose = () => { if (!saving) onClose(); };

  return (
    <Overlay open={open} mode="modal" onClose={safeClose} icon={<span className={`${cx.grad} h-8 w-8`}><Sparkles className="h-4 w-4" /></span>}
      title={editing ? '编辑助手' : '创建我的专属助手'} subtitle="无需配置服务器或沙箱，填写人设与能力即可立即开聊"
      footer={<div className="flex items-center justify-end gap-2 border-t border-slate-100 px-5 py-3.5 dark:border-zinc-800">
        <button type="button" disabled={saving} onClick={safeClose} className="rounded-xl px-4 py-2 text-xs font-medium text-slate-600 hover:bg-slate-100 disabled:opacity-40 dark:text-zinc-300 dark:hover:bg-zinc-800">取消</button>
        <button type="submit" form="assistant-form" disabled={saving} className={cx.btn}>{saving ? '保存中...' : editing ? '保存修改' : '立即创建'}</button>
      </div>}>
      <form id="assistant-form" onSubmit={handleSubmit} className="flex-1 space-y-4 overflow-y-auto px-5 py-4 text-sm">
        {error && <div className={cx.err}>{error}</div>}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <Field label="助手名称 *" className="sm:col-span-2"><input value={f.name} onChange={(e) => patch('name', e.target.value)} placeholder="例如：产品周报助手 / 知识库问答专家" className={cx.input} /></Field>
          <Field label="可见范围"><select value={f.visibility} onChange={(e) => patch('visibility', e.target.value as 'private' | 'tenant')} className={cx.input}><option value="tenant">团队广场共享</option><option value="private">仅自己可见</option></select></Field>
        </div>
        <Field label="一句话简介"><input value={f.description} onChange={(e) => patch('description', e.target.value)} placeholder="展示在智能体广场卡片上的说明" className={cx.input} /></Field>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="图标风格"><div className="flex flex-wrap gap-1.5">
            {ICONS.map((ic) => <button key={ic} type="button" onClick={() => patch('icon', ic)} className={`rounded-lg border px-2.5 py-1 text-xs capitalize transition ${f.icon === ic ? 'border-blue-500 bg-blue-50 text-blue-700 dark:bg-blue-500/20 dark:text-blue-300' : 'border-slate-200 text-slate-500 hover:bg-slate-50 dark:border-zinc-700 dark:text-zinc-400'}`}>{ic}</button>)}
          </div></Field>
          {models.length > 0 && <Field label="智能引擎"><select value={f.modelID} onChange={(e) => patch('modelID', e.target.value)} className={cx.input}>{models.map((m) => <option key={m.id} value={m.id}>{m.name} {m.is_default ? '(推荐)' : ''}</option>)}</select></Field>}
        </div>
        <Field label="助手角色与回复要求"><textarea rows={3} value={f.systemPrompt} onChange={(e) => patch('systemPrompt', e.target.value)} placeholder="告诉助手它擅长什么、应该用什么语气和格式回答..." className={cx.input} /></Field>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="开场欢迎语"><textarea rows={2} value={f.welcome} onChange={(e) => patch('welcome', e.target.value)} className={`${cx.input} text-xs`} /></Field>
          <Field label="快捷推荐问（每行一条）"><textarea rows={2} value={f.promptsText} onChange={(e) => patch('promptsText', e.target.value)} className={`${cx.input} text-xs`} /></Field>
        </div>
        {([['挂载知识库与扩展能力', mcps, 'mcpIDs', 'border-blue-500 bg-blue-50 font-medium text-blue-700 dark:bg-blue-500/20 dark:text-blue-300'],
           ['专业技能规范', skills, 'skillIDs', 'border-indigo-500 bg-indigo-50 font-medium text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-300']] as const)
          .filter(([, l]) => l.length > 0).map(([label, list, key, activeCls]) => (
            <Field key={key} label={label}><div className="flex flex-wrap gap-2">
              {list.map((c) => <button key={c.id} type="button" onClick={() => toggle(key, c.id)} className={`rounded-xl border px-3 py-1.5 text-xs transition ${f[key].includes(c.id) ? activeCls : 'border-slate-200 text-slate-600 hover:bg-slate-50 dark:border-zinc-700 dark:text-zinc-300'}`}>{c.name}</button>)}
            </div></Field>
          ))}
        <label className="flex cursor-pointer items-center justify-between rounded-xl border border-slate-200 px-3.5 py-2.5 dark:border-zinc-800">
          <div><div className="text-xs font-medium">启用文档检索与只读工具</div><div className="text-[11px] text-slate-500 dark:text-zinc-400">允许助手读取工作区资料进行精准检索</div></div>
          <input type="checkbox" checked={f.enableTools} onChange={(e) => patch('enableTools', e.target.checked)} className="h-4 w-4 accent-blue-600" />
        </label>
      </form>
    </Overlay>
  );
}
