import { useMemo } from 'react';
import { ChevronRight } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { SwarmMemberView, SwarmSnapshot } from '../types/api';

export function memberDotClass(m: SwarmMemberView): string {
  switch (String(m.state || '')) {
    case 'working':
      return 'animate-pulse bg-emerald-500 dark:bg-emerald-400';
    case 'blocked':
      return 'animate-pulse bg-amber-500 ring-2 ring-amber-500/25 dark:bg-amber-400';
    case 'starting':
      return 'animate-pulse bg-zinc-400 dark:bg-zinc-500';
    case 'waiting':
      return m.done ? 'bg-zinc-500 dark:bg-zinc-300' : 'bg-zinc-400/70 dark:bg-zinc-500';
    case 'stopped':
    case 'killed':
      return 'bg-zinc-300 dark:bg-zinc-700';
    default:
      return 'bg-zinc-400';
  }
}

export function SwarmStatusStrip({
  snapshot,
  onOpenPanel,
  onJumpNeedsYou,
}: {
  snapshot: SwarmSnapshot;
  onOpenPanel: (tab?: 'overview' | 'board' | 'members' | 'graph') => void;
  onJumpNeedsYou?: () => void;
}) {
  const { t } = useI18n();
  const swarm = snapshot.swarm;
  const members = snapshot.members ?? [];

  const summary = useMemo(() => {
    const live = members.filter((m) => m.state !== 'killed');
    const workers = live.filter((m) => m.role !== 'coordinator');
    const doneWorkers = workers.filter((m) => m.done).length;
    const working = (swarm?.counts?.working ?? 0) + (swarm?.counts?.starting ?? 0);
    const waiting = swarm?.counts?.waiting ?? 0;
    const asks = swarm?.asks?.length ?? 0;
    const blocked = swarm?.blocked?.length ?? 0;
    return { live, workers, doneWorkers, working, waiting, asks, blocked, needsYou: asks + blocked };
  }, [members, swarm]);

  if (!swarm) return null;

  const isDone = Boolean(swarm.done);
  const progress = summary.workers.length > 0 ? summary.doneWorkers / summary.workers.length : isDone ? 1 : 0;
  const r = 5.5;
  const circ = 2 * Math.PI * r;
  const dashOffset = circ * (1 - progress);

  const statusParts: string[] = [];
  if (isDone) {
    statusParts.push(t('已完成', 'Done'));
  } else {
    if (summary.working > 0) statusParts.push(t('{n} 运行中', '{n} working', { n: summary.working }));
    if (summary.waiting > 0) statusParts.push(t('{n} 等待中', '{n} waiting', { n: summary.waiting }));
  }

  return (
    <div
      role="button"
      tabIndex={0}
      onClick={() => onOpenPanel(summary.asks > 0 ? 'board' : 'overview')}
      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onOpenPanel(summary.asks > 0 ? 'board' : 'overview'); } }}
      className="group flex w-full cursor-pointer items-center gap-2.5 rounded-xl border border-zinc-200/90 bg-white px-3.5 py-2 text-xs transition hover:border-indigo-300/80 hover:bg-zinc-50/70 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40 dark:hover:bg-[#191D2A]"
    >
      <div className="flex shrink-0 items-center gap-1">
        {summary.live.slice(0, 8).map((m) => (
          <span
            key={m.name}
            title={`@${m.name} · ${m.state}`}
            className={`h-2 w-2 rounded-full ${memberDotClass(m)}`}
          />
        ))}
        {summary.live.length > 8 && (
          <span className="ml-0.5 font-mono text-[11px] tabular-nums text-zinc-500 dark:text-zinc-400">+{summary.live.length - 8}</span>
        )}
      </div>

      <span className="max-w-[240px] truncate font-semibold text-zinc-900 dark:text-zinc-100" title={swarm.title}>
        {swarm.title}
      </span>

      {statusParts.length > 0 && (
        <span className="hidden shrink-0 text-zinc-500 sm:inline dark:text-zinc-400">
          {statusParts.join(' · ')}
        </span>
      )}

      <div className="flex-1" />

      {summary.needsYou > 0 && !isDone && (
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            if (onJumpNeedsYou) onJumpNeedsYou();
            else onOpenPanel(summary.blocked > 0 ? 'overview' : 'board');
          }}
          className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-amber-200 bg-amber-50 px-2 py-0.5 text-[11.5px] font-medium text-amber-800 transition hover:bg-amber-100/80 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300"
        >
          <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-amber-500 dark:bg-amber-400" />
          {t('需要你', 'Needs you')}
        </button>
      )}

      {summary.workers.length > 0 && !isDone && (
        <div className="inline-flex shrink-0 items-center gap-1.5 text-zinc-500 dark:text-zinc-400">
          <svg width="14" height="14" viewBox="0 0 14 14" className="-rotate-90">
            <circle cx="7" cy="7" r={r} fill="none" stroke="currentColor" strokeWidth="1.6" opacity="0.18" />
            {progress > 0 && (
              <circle
                cx="7"
                cy="7"
                r={r}
                fill="none"
                stroke="currentColor"
                strokeWidth="1.6"
                strokeDasharray={circ}
                strokeDashoffset={dashOffset}
                strokeLinecap="round"
                className="text-indigo-600 transition-all duration-300 dark:text-indigo-400"
              />
            )}
          </svg>
          <span className="font-mono text-[11.5px] font-medium tabular-nums">
            {summary.doneWorkers}/{summary.workers.length}
          </span>
        </div>
      )}

      <ChevronRight className="h-3.5 w-3.5 shrink-0 text-zinc-500 transition group-hover:translate-x-0.5 group-hover:text-zinc-800 dark:text-zinc-400 dark:group-hover:text-zinc-200" />
    </div>
  );
}
