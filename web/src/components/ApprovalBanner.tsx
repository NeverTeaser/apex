import { useEffect, useState } from 'react';
import { ArrowUpRight, Check, Clock, Loader2, ShieldAlert, X } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { toolDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { ToolApproval } from '../types/api';
import { Badge, Btn, CLS } from './ui';

export function formatApprovalInput(raw?: string): string {
  const s = String(raw ?? '').trim();
  if (!s) return '';
  try {
    const parsed = JSON.parse(s) as Record<string, unknown>;
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      if (typeof parsed.command === 'string' && parsed.command.trim()) {
        const cwd = typeof parsed.cwd === 'string' && parsed.cwd.trim() ? ` [${parsed.cwd.trim()}]` : '';
        return `$ ${parsed.command.trim()}${cwd}`;
      }
      return JSON.stringify(parsed, null, 2);
    }
  } catch { /* raw text */ }
  return s;
}

const HIGH_RISK_CMD_RE = /\b(rm\s+-|rm\s+\/|sudo\b|chmod\b|chown\b|mkfs\b|dd\s+if=|git\s+push|git\s+reset\s+--hard|kubectl\s+delete|drop\s+table|truncate\s+table|curl\b.*\|\s*(sh|bash))\b/i;

function classifyApprovalRisk(toolName: string, formattedInput: string): 'high' | 'write' | 'external' {
  const tool = toolName.toLowerCase();
  if (tool.includes('shell') || tool === 'bash' || tool.includes('exec') || HIGH_RISK_CMD_RE.test(formattedInput)) {
    return 'high';
  }
  if (tool.includes('write') || tool.includes('edit') || tool.includes('delete') || tool.includes('remove') || tool.includes('publish')) {
    return 'write';
  }
  return 'external';
}

function formatRemaining(expiresAt: string, nowMs: number): { sec: number; text: string } | null {
  const ts = Date.parse(expiresAt);
  if (!Number.isFinite(ts)) return null;
  const sec = Math.max(0, Math.ceil((ts - nowMs) / 1000));
  const mins = Math.floor(sec / 60);
  const rem = sec % 60;
  return { sec, text: `${String(mins).padStart(2, '0')}:${String(rem).padStart(2, '0')}` };
}

interface InlineApprovalBarProps {
  approvals: ToolApproval[];
  canDecide?: boolean;
  showTaskContext?: boolean;
  onOpenTask?: (taskName: string) => void;
  onDecided: (updated: ToolApproval) => void;
  onNotify?: (msg: string, kind?: 'ok' | 'err') => void;
}

export function InlineApprovalBar({
  approvals, canDecide = true, showTaskContext = false, onOpenTask, onDecided, onNotify,
}: InlineApprovalBarProps) {
  const { lang, t } = useI18n();
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [busyID, setBusyID] = useState<string>('');
  const [nowMs, setNowMs] = useState(() => Date.now());

  const pending = approvals.filter((a) => String(a.status ?? 'pending') === 'pending');

  useEffect(() => {
    if (!pending.length) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [pending.length]);

  if (!pending.length) return null;

  const submit = async (item: ToolApproval, approved: boolean) => {
    setBusyID(item.id);
    try {
      const updated = await hubAPI.decideApproval(item.id, approved, reasons[item.id] || '');
      onDecided(updated);
      onNotify?.(
        approved
          ? t('已批准执行 {tool}', 'Approved {tool}', { tool: toolDisplayName(item.tool_name, lang) })
          : t('已拒绝执行 {tool}', 'Rejected {tool}', { tool: toolDisplayName(item.tool_name, lang) }),
        'ok',
      );
    } catch (err) {
      onNotify?.(t('审批提交失败: {err}', 'Approval failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setBusyID('');
    }
  };

  return (
    <div className="space-y-2.5" role="region" aria-label={t('待人工审批列表', 'Pending approvals')}>
      {pending.map((item) => {
        const formatted = formatApprovalInput(item.tool_input);
        const busy = busyID === item.id;
        const risk = classifyApprovalRisk(item.tool_name, formatted);
        const remaining = formatRemaining(item.expires_at, nowMs);
        const expired = remaining !== null && remaining.sec <= 0;
        const urgent = remaining !== null && remaining.sec > 0 && remaining.sec <= 120;
        return (
          <div
            key={item.id}
            data-approval-id={item.id}
            className={`rounded-xl border p-3 ${
              risk === 'high'
                ? 'border-red-300/90 bg-red-50/75 dark:border-red-500/40 dark:bg-red-950/30'
                : 'border-amber-300/90 bg-amber-50/85 dark:border-amber-500/40 dark:bg-amber-950/35'
            }`}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <ShieldAlert className={`h-4 w-4 shrink-0 ${risk === 'high' ? 'text-red-600 dark:text-red-400' : 'text-amber-600 dark:text-amber-400'}`} />
                <span className={`text-xs font-semibold ${risk === 'high' ? 'text-red-900 dark:text-red-200' : 'text-amber-900 dark:text-amber-200'}`}>
                  {t('等待人工审批', 'Awaiting Human Approval')}
                </span>
                <Badge tone={risk === 'high' ? 'red' : risk === 'write' ? 'amber' : 'indigo'}>
                  {risk === 'high' ? t('高危执行', 'High Risk') : risk === 'write' ? t('写入变更', 'Write Action') : t('外部调用', 'External Tool')}
                </Badge>
                <Badge tone="amber" title={item.tool_name}>{toolDisplayName(item.tool_name, lang)}</Badge>
                {showTaskContext && item.task_name && (
                  onOpenTask ? (
                    <button
                      type="button"
                      onClick={() => onOpenTask(item.task_name)}
                      className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px] font-medium text-indigo-700 hover:bg-indigo-100/70 dark:text-indigo-300 dark:hover:bg-indigo-500/20"
                    >
                      <span>{item.task_name}</span>
                      <ArrowUpRight className="h-3 w-3" />
                    </button>
                  ) : (
                    <Badge mono>{item.task_name}</Badge>
                  )
                )}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                {remaining && (
                  <Badge tone={expired || urgent ? 'red' : 'amber'} mono>
                    <Clock className="h-3 w-3" />
                    {expired ? t('已超时', 'Expired') : t('剩余 {time}', '{time} left', { time: remaining.text })}
                  </Badge>
                )}
                {!canDecide && (
                  <span className="text-[11px] text-amber-800 dark:text-amber-300">
                    {t('当前角色仅可查看', 'Read-only role')}
                  </span>
                )}
              </div>
            </div>
            {formatted && (
              <pre className="mt-2 max-h-32 overflow-auto rounded-lg border border-amber-200/80 bg-white/95 px-2.5 py-2 font-mono text-[11px] whitespace-pre-wrap break-all text-zinc-800 dark:border-amber-500/25 dark:bg-[#12151E] dark:text-zinc-200">
                {formatted}
              </pre>
            )}
            {canDecide && (
              <div className="mt-2.5 flex flex-wrap items-center gap-2">
                <input
                  aria-label={t('审批意见', 'Decision note')}
                  value={reasons[item.id] ?? ''}
                  onChange={(e) => setReasons((prev) => ({ ...prev, [item.id]: e.target.value }))}
                  placeholder={t('审批意见，选填', 'Optional decision note')}
                  disabled={busy || expired}
                  className={`${CLS.input} h-8 min-w-[180px] flex-1 bg-white text-xs dark:bg-[#161923]`}
                />
                <Btn
                  size="xs"
                  variant="danger"
                  disabled={busy || expired}
                  onClick={() => void submit(item, false)}
                >
                  {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <X className="h-3 w-3" />}
                  {t('拒绝', 'Reject')}
                </Btn>
                <Btn
                  size="xs"
                  variant="primary"
                  disabled={busy || expired}
                  onClick={() => void submit(item, true)}
                >
                  {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <Check className="h-3 w-3" />}
                  {t('批准执行', 'Approve')}
                </Btn>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
