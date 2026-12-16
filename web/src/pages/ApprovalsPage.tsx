import { useCallback, useEffect, useMemo, useState } from 'react';
import { Check, Clock, GitBranch, Loader2, RefreshCw, Search, ShieldAlert, ShieldCheck, X } from 'lucide-react';
import { formatApprovalInput } from '../components/ApprovalBanner';
import { TraceDrawer } from '../components/TraceDrawer';
import { Badge, Btn, CLS, EmptyState, Tabs } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { ToolApproval } from '../types/api';

type ApprovalFilter = 'pending' | 'approved' | 'rejected' | 'canceled' | 'all';

interface ApprovalsPageProps {
  canManage: boolean;
  onOpenAgent: (name: string) => void;
  onApprovalsChanged?: () => void;
  onCopy: (text: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}

export function ApprovalsPage({ canManage, onOpenAgent, onApprovalsChanged, onCopy, onNotify }: ApprovalsPageProps) {
  const { lang, t } = useI18n();
  const [statusTab, setStatusTab] = useState<ApprovalFilter>('pending');
  const [items, setItems] = useState<ToolApproval[]>([]);
  const [pendingCount, setPendingCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [search, setSearch] = useState('');
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const [busyID, setBusyID] = useState('');
  const [traceRunID, setTraceRunID] = useState<string | null>(null);

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const statusParam = statusTab === 'all' ? '' : statusTab;
      const [res, pendRes] = await Promise.all([
        hubAPI.listApprovals({ ...(statusParam ? { status: statusParam } : {}), limit: 100 }),
        statusTab === 'pending'
          ? Promise.resolve(null)
          : hubAPI.listApprovals({ status: 'pending', limit: 100 }).catch(() => null),
      ]);
      const list = res.approvals || [];
      setItems(list);
      if (statusTab === 'pending') {
        setPendingCount(list.length);
      } else if (pendRes) {
        setPendingCount((pendRes.approvals || []).length);
      }
    } catch (err) {
      if (!silent) onNotify(t('加载审批列表失败: {err}', 'Failed to load approvals: {err}', { err: (err as Error).message }), 'err');
    } finally {
      if (!silent) setLoading(false);
    }
  }, [statusTab, onNotify, t]);

  useEffect(() => { void load(false); }, [load]);

  useEffect(() => {
    const interval = statusTab === 'pending' ? 4000 : 12000;
    const timer = window.setInterval(() => { void load(true); }, interval);
    return () => window.clearInterval(timer);
  }, [load, statusTab]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return items;
    return items.filter((it) => (
      String(it.id ?? '').toLowerCase().includes(q)
      || String(it.task_name ?? '').toLowerCase().includes(q)
      || String(it.tool_name ?? '').toLowerCase().includes(q)
      || String(it.run_id ?? '').toLowerCase().includes(q)
      || String(it.tool_input ?? '').toLowerCase().includes(q)
    ));
  }, [items, search]);

  const handleDecide = useCallback(async (item: ToolApproval, approved: boolean) => {
    setBusyID(item.id);
    try {
      const updated = await hubAPI.decideApproval(item.id, approved, reasons[item.id] || '');
      setItems((prev) => (statusTab === 'pending' ? prev.filter((x) => x.id !== item.id) : prev.map((x) => (x.id === item.id ? updated : x))));
      setPendingCount((c) => Math.max(0, c - 1));
      onApprovalsChanged?.();
      onNotify(
        approved
          ? t('已批准 {task} 执行 {tool}', 'Approved {tool} on {task}', { task: item.task_name, tool: item.tool_name })
          : t('已拒绝 {task} 执行 {tool}', 'Rejected {tool} on {task}', { task: item.task_name, tool: item.tool_name }),
        'ok',
      );
    } catch (err) {
      onNotify(t('审批处理失败: {err}', 'Approval decision failed: {err}', { err: (err as Error).message }), 'err');
      void load(true);
    } finally {
      setBusyID('');
    }
  }, [reasons, statusTab, onApprovalsChanged, onNotify, t, load]);

  const statusMeta = (st: string) => {
    switch (String(st || '')) {
      case 'pending': return { tone: 'amber' as const, label: t('待审批', 'Pending') };
      case 'approved': return { tone: 'emerald' as const, label: t('已通过', 'Approved') };
      case 'rejected': return { tone: 'red' as const, label: t('已拒绝', 'Rejected') };
      case 'canceled': return { tone: 'slate' as const, label: t('已取消', 'Canceled') };
      default: return { tone: 'slate' as const, label: st || '-' };
    }
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className={CLS.header}>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h1 className="text-[17px] font-semibold tracking-tight">{t('人工审批', 'Human Approvals')}</h1>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-zinc-400">
              {t('实时拦截受控工具调用，审查命令与参数后放行或拒绝。', 'Review and approve or reject guarded tool calls before execution.')}
            </p>
          </div>
          <div className="flex items-center gap-2">
            {pendingCount > 0 && (
              <Badge tone="amber">
                <ShieldAlert className="h-3 w-3" />
                {t('{n} 条待审批', '{n} pending', { n: pendingCount })}
              </Badge>
            )}
            <Btn size="sm" onClick={() => void load(false)}>
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
              {t('刷新', 'Refresh')}
            </Btn>
          </div>
        </div>
        <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
          <Tabs
            value={statusTab}
            onChange={(v) => setStatusTab(v as ApprovalFilter)}
            items={[
              { id: 'pending', label: t('待审批', 'Pending'), badge: pendingCount || undefined },
              { id: 'approved', label: t('已通过', 'Approved') },
              { id: 'rejected', label: t('已拒绝', 'Rejected') },
              { id: 'canceled', label: t('已取消', 'Canceled') },
              { id: 'all', label: t('全部', 'All') },
            ]}
          />
          <div className="relative w-full max-w-xs">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('搜索实例、工具名、参数或 Run ID...', 'Filter by agent, tool, input, or run ID...')}
              className={`${CLS.input} h-8 pl-8 text-xs`}
            />
          </div>
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
        <div className="mx-auto max-w-5xl space-y-3">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-20 text-xs text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin" />
              <span>{t('加载审批记录...', 'Loading approvals...')}</span>
            </div>
          ) : !filtered.length ? (
            <EmptyState
              icon={<ShieldCheck className="h-7 w-7 text-emerald-500" />}
              title={statusTab === 'pending' ? t('暂无待审批请求', 'No pending approvals') : t('暂无审批记录', 'No approval records')}
              desc={statusTab === 'pending'
                ? t('在创建或编辑 Agent 实例的「工具」标签页中配置需审批工具后，受控调用会自动进入此处。', 'Configure approval tools under the Tools tab when creating or editing an Agent to review calls here.')
                : t('当前筛选条件下没有匹配的审批记录。', 'No records match the current filter.')}
            />
          ) : filtered.map((item) => {
            const st = statusMeta(item.status);
            const isPending = String(item.status) === 'pending';
            const formatted = formatApprovalInput(item.tool_input);
            const busy = busyID === item.id;
            return (
              <div
                key={item.id}
                data-approval-card={item.id}
                className={`${CLS.card} rounded-xl p-4 transition ${isPending ? 'border-amber-300/90 dark:border-amber-500/40' : ''}`}
              >
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge tone={st.tone}>{st.label}</Badge>
                      <Badge tone="blue" mono>{item.tool_name}</Badge>
                      <button
                        type="button"
                        onClick={() => onOpenAgent(item.task_name)}
                        className="font-mono text-xs font-semibold text-slate-800 hover:text-blue-600 hover:underline dark:text-zinc-100 dark:hover:text-blue-400"
                      >
                        {item.task_name}
                      </button>
                      <span className="font-mono text-[11px] text-slate-400 dark:text-zinc-500">{item.id}</span>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-slate-500 dark:text-zinc-400">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="h-3 w-3" />
                        {formatTime(item.created_at, lang)}
                      </span>
                      {item.run_id && (
                        <button
                          type="button"
                          onClick={() => setTraceRunID(item.run_id)}
                          className="inline-flex items-center gap-1 font-mono text-blue-600 hover:underline dark:text-blue-400"
                        >
                          <GitBranch className="h-3 w-3" />
                          {item.run_id}
                        </button>
                      )}
                      {isPending && item.expires_at && (
                        <span>{t('过期于 {time}', 'Expires {time}', { time: formatTime(item.expires_at, lang) })}</span>
                      )}
                      {!isPending && item.decision_by && (
                        <span>
                          {t('处理人：{user}', 'Reviewed by {user}', { user: item.decision_by })}
                          {item.decided_at ? ` · ${formatTime(item.decided_at, lang)}` : ''}
                        </span>
                      )}
                    </div>
                  </div>
                </div>

                {formatted && (
                  <pre className="mt-3 max-h-48 overflow-auto rounded-lg border border-slate-200/80 bg-slate-50 px-3 py-2.5 font-mono text-[11.5px] whitespace-pre-wrap break-all text-slate-800 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-200">
                    {formatted}
                  </pre>
                )}

                {!isPending && item.decision_reason && (
                  <div className="mt-2.5 text-xs text-slate-600 dark:text-zinc-300">
                    <span className="font-medium text-slate-500 dark:text-zinc-400">{t('处理意见：', 'Note: ')}</span>
                    {item.decision_reason}
                  </div>
                )}

                {isPending && canManage && (
                  <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-slate-100 pt-3 dark:border-zinc-800">
                    <input
                      value={reasons[item.id] ?? ''}
                      onChange={(e) => setReasons((prev) => ({ ...prev, [item.id]: e.target.value }))}
                      placeholder={t('审批意见，选填', 'Optional decision note')}
                      disabled={busy}
                      className={`${CLS.input} h-8 min-w-[200px] flex-1 text-xs`}
                    />
                    <Btn size="sm" variant="danger" disabled={busy} onClick={() => void handleDecide(item, false)}>
                      {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <X className="h-3.5 w-3.5" />}
                      {t('拒绝', 'Reject')}
                    </Btn>
                    <Btn size="sm" variant="primary" disabled={busy} onClick={() => void handleDecide(item, true)}>
                      {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}
                      {t('批准执行', 'Approve')}
                    </Btn>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>

      <TraceDrawer
        runID={traceRunID}
        onClose={() => setTraceRunID(null)}
        onOpenAgent={onOpenAgent}
        onCopy={onCopy}
      />
    </div>
  );
}
