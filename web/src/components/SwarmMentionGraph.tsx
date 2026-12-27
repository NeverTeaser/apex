import { useEffect, useMemo, useState } from 'react';
import { History, Square } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { SwarmEdge, SwarmMemberView, SwarmPost, SwarmSnapshot } from '../types/api';
import { Btn } from './ui';

interface GraphNode {
  id: string;
  label: string;
  initial: string;
  role: string;
  state: string;
  done: boolean;
  x: number;
  y: number;
  r: number;
}

export function SwarmMentionGraph({
  snapshot,
  onOpenMember,
}: {
  snapshot: SwarmSnapshot;
  onOpenMember?: (member: SwarmMemberView) => void;
}) {
  const { t } = useI18n();
  const members = snapshot.members ?? [];
  const posts = snapshot.posts ?? [];
  const [selected, setSelected] = useState<string | null>(null);
  const [replayIdx, setReplayIdx] = useState<number | null>(null);
  const [playing, setPlaying] = useState(false);

  useEffect(() => {
    if (!playing) return;
    if (posts.length === 0) { setPlaying(false); return; }
    const timer = window.setInterval(() => {
      setReplayIdx((cur) => {
        const next = (cur ?? 0) + 1;
        if (next > posts.length) {
          setPlaying(false);
          return null;
        }
        return next;
      });
    }, 520);
    return () => window.clearInterval(timer);
  }, [playing, posts.length]);

  const activePosts = useMemo<SwarmPost[]>(
    () => (replayIdx === null ? posts : posts.slice(0, replayIdx)),
    [posts, replayIdx],
  );

  const activeEdges = useMemo<SwarmEdge[]>(() => {
    if (replayIdx === null && snapshot.edges?.length) return snapshot.edges;
    const map = new Map<string, SwarmEdge>();
    for (const p of activePosts) {
      for (const to of p.to ?? []) {
        const k = `${p.agent}\0${to}`;
        const cur = map.get(k);
        if (cur) { cur.count += 1; cur.last = p.seq; }
        else map.set(k, { from: p.agent, to, count: 1, last: p.seq });
      }
    }
    return [...map.values()];
  }, [activePosts, replayIdx, snapshot.edges]);

  const maxSeq = activePosts.length ? activePosts[activePosts.length - 1].seq : 0;
  const replayPost = replayIdx !== null && activePosts.length > 0 ? activePosts[activePosts.length - 1] : null;

  const { nodes, byName, width, height } = useMemo(() => {
    const W = 780;
    const H = 430;
    const cx = W / 2;
    const cy = H / 2 + 12;
    const short = Math.min(W, H);
    const r1 = short * 0.30;
    const r2 = short * 0.44;
    const map = new Map<string, SwarmMemberView>(members.map((m) => [m.name, m]));
    const live = members.filter((m) => m.state !== 'killed');
    const ring1: SwarmMemberView[] = [];
    const kids = new Map<string, SwarmMemberView[]>();
    const out: GraphNode[] = [];

    const coord = map.get('coordinator');
    out.push({
      id: 'coordinator',
      label: 'coordinator',
      initial: 'C',
      role: 'coordinator',
      state: coord?.state ?? 'waiting',
      done: Boolean(snapshot.swarm?.done),
      x: cx,
      y: cy,
      r: 22,
    });

    for (const m of live) {
      if (m.role === 'coordinator') continue;
      if (!m.parent || m.parent === 'coordinator' || !map.has(m.parent)) {
        ring1.push(m);
      } else {
        const arr = kids.get(m.parent) ?? [];
        arr.push(m);
        kids.set(m.parent, arr);
      }
    }

    const angles = new Map<string, number>();
    ring1.forEach((m, i) => {
      let a = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, ring1.length);
      if (ring1.length > 1) a += Math.PI / ring1.length;
      angles.set(m.name, a);
      out.push({
        id: m.name,
        label: m.name,
        initial: m.name.slice(0, 1).toUpperCase(),
        role: m.role,
        state: m.state,
        done: m.done,
        x: cx + r1 * Math.cos(a),
        y: cy + r1 * Math.sin(a),
        r: 17,
      });
    });

    const placeKids = (parent: string, depth: number) => {
      const ks = kids.get(parent) ?? [];
      const base = angles.get(parent) ?? 0;
      const spread = 0.44 / Math.max(1, depth - 1);
      ks.forEach((k, i) => {
        const a = base + spread * (i - (ks.length - 1) / 2);
        angles.set(k.name, a);
        const rad = r2 + (depth - 2) * short * 0.08;
        out.push({
          id: k.name,
          label: k.name,
          initial: k.name.slice(0, 1).toUpperCase(),
          role: k.role,
          state: k.state,
          done: k.done,
          x: cx + rad * Math.cos(a),
          y: cy + rad * Math.sin(a),
          r: 13.5,
        });
        placeKids(k.name, depth + 1);
      });
    };
    ring1.forEach((m) => placeKids(m.name, 2));

    if (posts.some((p) => p.agent === 'you' || (p.to ?? []).includes('you'))) {
      out.push({
        id: 'you',
        label: t('你', 'You'),
        initial: 'Y',
        role: 'you',
        state: 'you',
        done: false,
        x: cx,
        y: 34,
        r: 15,
      });
    }

    return { nodes: out, byName: map, width: W, height: H };
  }, [members, posts, snapshot.swarm?.done, t]);

  const nodeMap = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);

  const toggleReplay = () => {
    if (playing) {
      setPlaying(false);
      setReplayIdx(null);
      return;
    }
    if (!posts.length) return;
    setReplayIdx(1);
    setPlaying(true);
  };

  return (
    <div className="relative flex h-full min-h-[380px] flex-col">
      <div className="absolute top-2 right-2 z-10 flex items-center gap-2">
        {replayIdx !== null && (
          <span className="rounded-md border border-zinc-200 bg-white/90 px-2 py-1 font-mono text-[11px] tabular-nums text-zinc-500 backdrop-blur-xs dark:border-zinc-700 dark:bg-[#151822]/90 dark:text-zinc-400">
            #{replayPost?.seq ?? 0} / {posts.length}
          </span>
        )}
        <Btn size="xs" disabled={!posts.length} onClick={toggleReplay}>
          {playing ? <><Square className="h-3 w-3" /> {t('停止', 'Stop')}</> : <><History className="h-3 w-3" /> {t('回放', 'Replay')}</>}
        </Btn>
      </div>

      <div className="flex flex-1 items-center justify-center">
        <svg viewBox={`0 0 ${width} ${height}`} className="h-full max-h-[440px] w-full select-none">
          <defs>
            <marker id="swarm-arrow-mono" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="5" markerHeight="5" orient="auto-start-reverse">
              <path d="M 0 1.5 L 10 5 L 0 8.5 z" fill="currentColor" />
            </marker>
          </defs>

          {activeEdges.map((e) => {
            const a = nodeMap.get(e.from);
            const b = nodeMap.get(e.to);
            if (!a || !b || a.id === b.id) return null;
            const dx = b.x - a.x;
            const dy = b.y - a.y;
            const len = Math.hypot(dx, dy) || 1;
            const ux = dx / len;
            const uy = dy / len;
            const sx = a.x + ux * (a.r + 4);
            const sy = a.y + uy * (a.r + 4);
            const ex = b.x - ux * (b.r + 5);
            const ey = b.y - uy * (b.r + 5);
            const bend = len * 0.14;
            const qx = (sx + ex) / 2 - uy * bend;
            const qy = (sy + ey) / 2 + ux * bend;
            const pathD = `M ${sx} ${sy} Q ${qx} ${qy} ${ex} ${ey}`;
            const rec = maxSeq > 0 ? Math.max(0, Math.min(1, 1 - (maxSeq - e.last) / 24)) : 1;
            const isLatest = maxSeq > 0 && e.last === maxSeq;
            const isYou = e.from === 'you' || e.to === 'you';
            const isFocus = !selected || selected === e.from || selected === e.to;
            const strokeW = 1 + Math.min(2.5, Math.log2(e.count + 1) * 0.85);
            const opacity = isFocus ? (isLatest ? 0.9 : 0.16 + 0.42 * rec) : 0.08;
            return (
              <g
                key={`${e.from}->${e.to}`}
                className={isYou ? 'text-indigo-600 dark:text-indigo-400' : 'text-zinc-900 dark:text-zinc-100'}
                opacity={opacity}
              >
                <path
                  d={pathD}
                  fill="none"
                  stroke="currentColor"
                  strokeWidth={strokeW}
                  strokeLinecap="round"
                  markerEnd="url(#swarm-arrow-mono)"
                />
                {isLatest && (
                  <circle r="3.2" fill="currentColor">
                    <animateMotion dur="1.1s" repeatCount="indefinite" path={pathD} />
                  </circle>
                )}
              </g>
            );
          })}

          {nodes.map((n) => {
            const isCoord = n.id === 'coordinator';
            const isYou = n.id === 'you';
            const isWorking = n.state === 'working' || n.state === 'starting';
            const isBlocked = n.state === 'blocked';
            const isSel = selected === n.id;
            const m = byName.get(n.id);
            return (
              <g
                key={n.id}
                transform={`translate(${n.x},${n.y})`}
                onClick={() => setSelected((cur) => (cur === n.id ? null : n.id))}
                onDoubleClick={() => { if (m && onOpenMember) onOpenMember(m); }}
                className="cursor-pointer"
              >
                {(isWorking || isBlocked) && (
                  <circle
                    r={n.r + 5}
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1.5"
                    opacity="0.25"
                    className={isBlocked ? 'animate-ping text-indigo-600' : 'animate-pulse text-zinc-900 dark:text-zinc-100'}
                  />
                )}
                <circle
                  r={n.r}
                  className={
                    isYou
                      ? 'fill-indigo-600 stroke-indigo-600 dark:fill-indigo-500 dark:stroke-indigo-400'
                      : isBlocked
                        ? 'fill-white stroke-indigo-600 dark:fill-[#151822] dark:stroke-indigo-400'
                        : isCoord
                          ? 'fill-zinc-900 stroke-zinc-900 dark:fill-zinc-100 dark:stroke-zinc-100'
                          : n.done
                            ? 'fill-zinc-100 stroke-zinc-400 dark:fill-zinc-800 dark:stroke-zinc-500'
                            : 'fill-white stroke-zinc-400 dark:fill-[#151822] dark:stroke-zinc-500'
                  }
                  strokeWidth={isSel ? 2.5 : 1.6}
                />
                <text
                  y={4}
                  textAnchor="middle"
                  className={`font-sans text-[11px] font-semibold ${
                    isCoord || isYou
                      ? 'fill-white dark:fill-zinc-900'
                      : isBlocked
                        ? 'fill-indigo-600 dark:fill-indigo-400'
                        : 'fill-zinc-800 dark:fill-zinc-200'
                  }`}
                >
                  {n.initial}
                </text>
                <text
                  y={n.r + 16}
                  textAnchor="middle"
                  className="fill-zinc-700 font-mono text-[11px] font-medium dark:fill-zinc-300"
                >
                  {n.label}
                </text>
                {n.done && !isCoord && !isYou && (
                  <g transform={`translate(${n.r * 0.72},${-n.r * 0.72})`}>
                    <circle r="6" className="fill-zinc-900 dark:fill-zinc-100" />
                    <path d="M -2.4 0.2 L -0.6 2.0 L 2.6 -1.6" fill="none" strokeWidth="1.5" strokeLinecap="round" className="stroke-white dark:stroke-zinc-900" />
                  </g>
                )}
              </g>
            );
          })}
        </svg>
      </div>

      {replayPost ? (
        <div className="mx-auto max-w-xl truncate px-4 pb-1 text-center font-mono text-xs text-zinc-500 dark:text-zinc-400">
          #{replayPost.seq} @{replayPost.agent}: {replayPost.text.replace(/\s+/g, ' ')}
        </div>
      ) : nodes.length <= 1 ? (
        <div className="pb-2 text-center text-xs text-zinc-500 dark:text-zinc-400">
          {t('成员间的 @ 提及关系将在此实时呈现', 'Mentions between members appear here')}
        </div>
      ) : null}
    </div>
  );
}
