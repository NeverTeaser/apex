import { useState } from 'react';
import { Check, Loader2, ShieldAlert, X } from 'lucide-react';
import { hubAPI } from '../lib/api';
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

interface InlineApprovalBarProps {
  approvals: ToolApproval[];
  canDecide?: boolean;
  onDecided: (updated: ToolApproval) => void;
  onNotify?: (msg: string, kind?: 'ok' | 'err') => void;
}

export function InlineApprovalBar({ approvals, canDecide = true, onDecided, onNotify }: InlineApprovalBarProps) {
  const { t } = useI18n();
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [busyID, setBusyID] = useState<string>('');

  const pending = approvals.filter((a) => String(a.status ?? 'pending') === 'pending');
  if (!pending.length) return null;

  const submit = async (item: ToolApproval, approved: boolean) => {
    setBusyID(item.id);
    try {
      const updated = await hubAPI.decideApproval(item.id, approved, reasons[item.id] || '');
      onDecided(updated);
      onNotify?.(
        approved
          ? t('已批准执行 {tool}', 'Approved {tool}', { tool: item.tool_name })
          : t('已拒绝执行 {tool}', 'Rejected {tool}', { tool: item.tool_name }),
        'ok',
      );
    } catch (err) {
      onNotify?.(t('审批提交失败: {err}', 'Approval failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setBusyID('');
    }
  };

  return (
    <div className="space-y-2">
      {pending.map((item) => {
        const formatted = formatApprovalInput(item.tool_input);
        const busy = busyID === item.id;
        return (
          <div
            key={item.id}
            data-approval-id={item.id}
            className="rounded-xl border border-amber-300/90 bg-amber-50/90 p-3 shadow-xs dark:border-amber-500/40 dark:bg-amber-950/35"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <ShieldAlert className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
                <span className="text-xs font-semibold text-amber-900 dark:text-amber-200">
                  {t('等待人工审批', 'Awaiting Human Approval')}
                </span>
                <Badge tone="amber" mono>{item.tool_name}</Badge>
                <span className="truncate font-mono text-[10.5px] text-amber-700/80 dark:text-amber-300/80">{item.id}</span>
              </div>
              {!canDecide && (
                <span className="text-[11px] text-amber-700 dark:text-amber-300">
                  {t('当前角色仅可查看', 'Read-only role')}
                </span>
              )}
            </div>
            {formatted && (
              <pre className="mt-2 max-h-32 overflow-auto rounded-lg border border-amber-200/80 bg-white/90 px-2.5 py-2 font-mono text-[11px] whitespace-pre-wrap break-all text-slate-800 dark:border-amber-500/25 dark:bg-zinc-950/80 dark:text-zinc-200">
                {formatted}
              </pre>
            )}
            {canDecide && (
              <div className="mt-2.5 flex flex-wrap items-center gap-2">
                <input
                  value={reasons[item.id] ?? ''}
                  onChange={(e) => setReasons((prev) => ({ ...prev, [item.id]: e.target.value }))}
                  placeholder={t('审批意见，选填', 'Optional decision note')}
                  disabled={busy}
                  className={`${CLS.input} h-7 min-w-[180px] flex-1 bg-white text-xs dark:bg-zinc-900`}
                />
                <Btn
                  size="xs"
                  variant="danger"
                  disabled={busy}
                  onClick={() => void submit(item, false)}
                >
                  {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <X className="h-3 w-3" />}
                  {t('拒绝', 'Reject')}
                </Btn>
                <Btn
                  size="xs"
                  variant="primary"
                  disabled={busy}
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
