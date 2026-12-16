import { useState } from 'react';
import { Play, Users } from 'lucide-react';
import { portalAPI } from '../lib/api';
import type { ConsumerTeam } from '../types';
import { ArtifactLinks, cx } from './ui';

export function TeamView({ teams }: { teams: ConsumerTeam[] }) {
  const [selectedID, setSelectedID] = useState(teams[0]?.id || '');
  const [goal, setGoal] = useState('');
  const [st, setSt] = useState<{ running: boolean; error: string; result: { content: string; artifacts: Array<{ key: string; filename: string }>; board: any[] } | null }>({ running: false, error: '', result: null });
  const active = teams.find((t) => t.id === selectedID) || teams[0] || null;

  const handleRun = async () => {
    if (!active || !goal.trim() || st.running) return;
    setSt({ running: true, error: '', result: null });
    try {
      const r = await portalAPI.runTeam(active.id, goal.trim());
      setSt({ running: false, error: '', result: { content: r.result?.content || '', artifacts: r.result?.artifacts || [], board: r.board || [] } });
    } catch (err) { setSt({ running: false, error: (err as Error).message, result: null }); }
  };

  return (
    <div className="h-full overflow-y-auto px-6 py-8">
      <div className="mx-auto max-w-4xl space-y-6">
        <div><h1 className="text-xl font-bold tracking-tight">专家团队协作</h1><p className="mt-1 text-sm text-slate-500 dark:text-zinc-400">把复杂目标交给多个 AI 专家协同分工、交叉核验并输出最终成果报告</p></div>
        {!teams.length ? (
          <div className="rounded-3xl border border-dashed border-slate-300 bg-white p-10 text-center text-sm text-slate-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-400">当前暂无已发布的专家协作团队。管理员可在控制台编排发布后自动出现在此处。</div>
        ) : (<>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {teams.map((tm) => (
              <button key={tm.id} type="button" onClick={() => setSelectedID(tm.id)}
                className={`rounded-2xl border p-4 text-left transition ${active?.id === tm.id ? 'border-blue-500 bg-blue-50/60 ring-1 ring-blue-500/30 dark:bg-blue-500/10' : 'border-slate-200 bg-white hover:border-slate-300 dark:border-zinc-800 dark:bg-zinc-900'}`}>
                <div className="flex items-center gap-2.5">
                  <span className="grid h-8 w-8 place-items-center rounded-xl bg-indigo-500/15 text-indigo-600 dark:text-indigo-400"><Users className="h-4 w-4" /></span>
                  <div className="min-w-0"><div className="truncate text-sm font-semibold">{tm.name}</div><div className="text-[11px] text-slate-500 dark:text-zinc-400">{(tm.member_agent_ids?.length || 0) + 1} 位专家协同</div></div>
                </div>
                {tm.description && <p className="mt-2 line-clamp-2 text-xs text-slate-500 dark:text-zinc-400">{tm.description}</p>}
              </button>
            ))}
          </div>
          {active && (
            <div className={`${cx.card} p-5 shadow-2xs`}>
              <label className="mb-2 block text-xs font-semibold text-slate-600 dark:text-zinc-300">交给「{active.name}」完成的任务目标</label>
              <textarea rows={3} value={goal} onChange={(e) => setGoal(e.target.value)} placeholder="例如：分析本季度核心竞品动态，拆分优劣势并汇总成行动建议..."
                className="w-full rounded-xl border border-slate-200 bg-slate-50/60 p-3 text-sm outline-none focus:border-blue-500 focus:bg-white dark:border-zinc-700 dark:bg-zinc-950" />
              <div className="mt-3 flex items-center justify-between">
                <span className="text-xs text-slate-400">协作团队将自动分工并在完成后汇总结论</span>
                <button type="button" disabled={st.running || !goal.trim()} onClick={handleRun} className={cx.btn}><Play className="h-3.5 w-3.5" />{st.running ? '团队协同执行中...' : '开始协同任务'}</button>
              </div>
            </div>
          )}
          {st.error && <div className={cx.err}>{st.error}</div>}
          {st.result && (
            <div className={`${cx.card} space-y-4 p-6 shadow-xs`}>
              <div className="text-xs font-semibold tracking-wider text-blue-600 uppercase dark:text-blue-400">团队交付报告</div>
              <div className="whitespace-pre-wrap text-sm leading-relaxed">{st.result.content}</div>
              <ArtifactLinks items={st.result.artifacts} />
            </div>
          )}
        </>)}
      </div>
    </div>
  );
}
