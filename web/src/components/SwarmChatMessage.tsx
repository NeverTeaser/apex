import { memo, useMemo, useState } from 'react';
import { Bell, ChevronDown, ChevronRight, ClipboardList, MessageSquare } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { TranscriptMessage } from '../types/api';
import { MarkdownView } from './MarkdownView';
import { MessageBubble } from './MessageBubble';

interface ParsedBoardItem {
  seq: string;
  agent: string;
  target: string;
  channel: string;
  body: string;
}

type ParsedUserPrompt =
  | { kind: 'plain'; text: string }
  | { kind: 'user_goal'; text: string }
  | { kind: 'doorbell'; items: ParsedBoardItem[] }
  | { kind: 'brief'; member: string; adder: string; seq: string; brief: string }
  | { kind: 'nudge'; member: string };

const BOARD_LINE_RE = /^#(\d+)\s+([^\s→:]+)(?:\s+→\s+([^:[\n]+?))?(?:\s+\[#([^\]]+)\])?:\s*([\s\S]*)$/;

function stripLeadingTarget(text: string, viewedMember: string): string {
  const trimmed = text.trim();
  if (!viewedMember) return trimmed;
  const re = new RegExp(`^@${viewedMember.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s+`, 'i');
  return trimmed.replace(re, '').trim() || trimmed;
}

function parseSwarmUserPrompt(raw: string, viewedMember: string): ParsedUserPrompt {
  const content = String(raw || '').trim();
  if (!content) return { kind: 'plain', text: '' };

  // 1. Silent-turn nudge
  const nudgeMatch = content.match(/^\[swarm\]\s+@([a-z0-9_-]+),\s+your previous turn ended without posting/i);
  if (nudgeMatch) {
    return { kind: 'nudge', member: nudgeMatch[1] };
  }

  // 2. Worker initial brief (BuildWorkerPrompt)
  const briefMatch = content.match(
    /^You are @([a-z0-9_-]+), a worker member of swarm[\s\S]*?Your brief \(#(\d+), from @([a-z0-9_-]+)\)[^\n]*\n\n([\s\S]*?)(?:\n\nSwarm operating rules:[\s\S]*)?$/,
  );
  if (briefMatch) {
    return {
      kind: 'brief',
      member: briefMatch[1],
      seq: briefMatch[2],
      adder: briefMatch[3],
      brief: briefMatch[4].trim(),
    };
  }

  // 3. Doorbell wake prompt (BuildWakePrompt)
  const wakeHead = content.match(/^\[swarm\s+"[^"]*"\]\s+New on the board for @([a-z0-9_-]+):\n\n([\s\S]*)$/);
  if (wakeHead) {
    let body = wakeHead[2];
    const footIdx = body.search(/\n\n(?:\(\d+ earlier posts for you;|Your runtime resumed after pausing;|Respond via swarm_post )/);
    if (footIdx >= 0) body = body.slice(0, footIdx);

    const blocks: string[] = [];
    for (const part of body.split(/\n\n(?=#\d+\s+)/)) {
      const p = part.trim();
      if (p) blocks.push(p);
    }
    const items: ParsedBoardItem[] = [];
    for (const blk of blocks) {
      const m = blk.match(BOARD_LINE_RE);
      if (m) {
        items.push({
          seq: m[1],
          agent: m[2],
          target: (m[3] || '').trim(),
          channel: (m[4] || '').trim(),
          body: m[5].trim(),
        });
      }
    }

    if (items.length > 0) {
      const allFromYou = items.every((it) => it.agent.toLowerCase() === 'you');
      if (allFromYou) {
        const joined = items.map((it) => stripLeadingTarget(it.body, viewedMember)).join('\n\n');
        return { kind: 'user_goal', text: joined };
      }
      return { kind: 'doorbell', items };
    }
  }

  return { kind: 'plain', text: content };
}

function DoorbellEventCard({
  items,
  onSelectMemberChat,
  onOpenBoard,
}: {
  items: ParsedBoardItem[];
  onSelectMemberChat: (memberName: string) => void;
  onOpenBoard: () => void;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(items.length === 1 && (items[0]?.body.length ?? 0) <= 320);

  const summaryAuthors = useMemo(() => {
    const names = Array.from(new Set(items.map((it) => it.agent)));
    return names.map((n) => (n === 'you' ? t('你', 'You') : `@${n}`)).join(', ');
  }, [items, t]);

  const previewLine = useMemo(() => {
    const first = items[0];
    if (!first) return '';
    return first.body.replace(/\s+/g, ' ').trim();
  }, [items]);

  return (
    <div className="rounded-xl border border-zinc-200/85 bg-white text-xs dark:border-zinc-800/90 dark:bg-[#151822]">
      <button
        type="button"
        onClick={() => setExpanded((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-2 text-left transition hover:bg-zinc-50 dark:hover:bg-zinc-800/50"
      >
        {expanded ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />}
        <Bell className="h-3.5 w-3.5 shrink-0 text-zinc-500 dark:text-zinc-400" />
        <span className="shrink-0 font-medium text-zinc-700 dark:text-zinc-200">
          {t('消息板唤醒 · {authors}', 'Board wake · {authors}', { authors: summaryAuthors })}
        </span>
        <span className="shrink-0 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
          {items.map((it) => `#${it.seq}`).join(' ')}
        </span>
        {!expanded && previewLine && (
          <span className="min-w-0 flex-1 truncate text-[11px] text-zinc-500 dark:text-zinc-400">{previewLine}</span>
        )}
        <span
          role="button"
          tabIndex={0}
          onClick={(e) => { e.stopPropagation(); onOpenBoard(); }}
          onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); onOpenBoard(); } }}
          className="ml-auto shrink-0 text-[11px] font-medium text-indigo-600 hover:underline dark:text-indigo-400"
        >
          {t('消息板', 'Board')}
        </span>
      </button>

      {expanded && (
        <div className="space-y-2 border-t border-zinc-200/80 px-3.5 py-2.5 dark:border-zinc-800">
          {items.map((it) => {
            const isAgent = it.agent !== 'you' && it.agent !== 'monitor' && it.agent !== 'system';
            return (
              <div key={`${it.seq}-${it.agent}`} className="space-y-1">
                <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                  <span className="font-mono text-zinc-500 dark:text-zinc-400">#{it.seq}</span>
                  {isAgent ? (
                    <button
                      type="button"
                      onClick={() => onSelectMemberChat(it.agent)}
                      className="inline-flex items-center gap-1 font-mono font-semibold text-zinc-800 hover:text-indigo-600 hover:underline dark:text-zinc-100 dark:hover:text-indigo-400"
                    >
                      @{it.agent}
                      <MessageSquare className="h-2.5 w-2.5 text-zinc-500 dark:text-zinc-400" />
                    </button>
                  ) : (
                    <span className="font-mono font-semibold text-zinc-700 dark:text-zinc-200">
                      {it.agent === 'you' ? t('你', 'You') : it.agent}
                    </span>
                  )}
                  {it.target && <span className="font-mono text-zinc-500 dark:text-zinc-400">→ {it.target}</span>}
                  {it.channel && <span className="font-mono text-zinc-500 dark:text-zinc-400">#{it.channel}</span>}
                </div>
                <div className="text-[12.5px] leading-relaxed text-zinc-700 dark:text-zinc-300">
                  <MarkdownView content={it.body} />
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

export const SwarmChatMessage = memo(function SwarmChatMessage({
  message,
  viewedMember,
  isStreamingLast,
  progressLabel,
  onCopy,
  onPreviewArtifact,
  onInspectTrace,
  onSelectMemberChat,
  onOpenBoard,
}: {
  message: TranscriptMessage;
  viewedMember: string;
  isStreamingLast: boolean;
  progressLabel?: string;
  onCopy: (text: string) => void;
  onPreviewArtifact: (art: { key: string; filename: string; downloadPath: string }) => void;
  onInspectTrace?: (runID: string) => void;
  onSelectMemberChat: (memberName: string) => void;
  onOpenBoard: () => void;
}) {
  const { t } = useI18n();
  const parsed = useMemo(
    () => (message.role === 'user' ? parseSwarmUserPrompt(message.content, viewedMember) : null),
    [message.content, message.role, viewedMember],
  );

  if (message.role !== 'user' || !parsed) {
    return (
      <MessageBubble
        message={message}
        isStreamingLast={isStreamingLast}
        progressLabel={progressLabel}
        onCopy={onCopy}
        onPreviewArtifact={onPreviewArtifact}
        onInspectTrace={onInspectTrace}
      />
    );
  }

  if (parsed.kind === 'plain' || parsed.kind === 'user_goal') {
    const cleanMsg = parsed.text === message.content ? message : { ...message, content: parsed.text };
    return (
      <MessageBubble
        message={cleanMsg}
        isStreamingLast={false}
        onCopy={onCopy}
        onPreviewArtifact={onPreviewArtifact}
      />
    );
  }

  if (parsed.kind === 'nudge') {
    return (
      <div className="flex justify-center">
        <span className="rounded-full border border-zinc-200 bg-white px-3 py-1 text-[11px] text-zinc-500 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-400">
          {t('提醒 @{member} 在消息板汇报执行结果', 'Reminded @{member} to report on the board', { member: parsed.member })}
        </span>
      </div>
    );
  }

  if (parsed.kind === 'brief') {
    return (
      <div className="rounded-xl border border-zinc-200/85 bg-white px-4 py-3 text-xs dark:border-zinc-800/90 dark:bg-[#151822]">
        <div className="mb-1.5 flex items-center justify-between gap-2 text-[11px] text-zinc-500 dark:text-zinc-400">
          <div className="flex items-center gap-1.5">
            <ClipboardList className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
            <button
              type="button"
              onClick={() => onSelectMemberChat(parsed.adder)}
              className="font-mono font-semibold text-zinc-700 hover:text-indigo-600 hover:underline dark:text-zinc-200 dark:hover:text-indigo-400"
            >
              @{parsed.adder}
            </button>
            <span>{t('派发任务给', 'assigned to')}</span>
            <span className="font-mono font-semibold text-zinc-900 dark:text-zinc-100">@{parsed.member}</span>
          </div>
          <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">#{parsed.seq}</span>
        </div>
        <div className="text-[13px] leading-relaxed text-zinc-700 dark:text-zinc-200">
          <MarkdownView content={parsed.brief} />
        </div>
      </div>
    );
  }

  return (
    <DoorbellEventCard
      items={parsed.items}
      onSelectMemberChat={onSelectMemberChat}
      onOpenBoard={onOpenBoard}
    />
  );
});
