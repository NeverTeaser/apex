import { memo, useMemo, type ReactNode } from 'react';
import { Copy } from 'lucide-react';
import { useI18n } from '../lib/i18n';

type Align = 'left' | 'center' | 'right';
type MDBlock =
  | { type: 'code'; lang: string; body: string }
  | { type: 'heading'; level: 1 | 2 | 3 | 4; text: string }
  | { type: 'hr' }
  | { type: 'blockquote'; lines: string[] }
  | { type: 'table'; headers: string[]; aligns: Align[]; rows: string[][] }
  | { type: 'list'; ordered: boolean; items: Array<{ indent: number; text: string }> }
  | { type: 'paragraph'; text: string };

const splitRow = (line: string) => line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());
const isTableSep = (line: string) => { const t = line.trim(); if (!t.includes('|')) return false; const c = splitRow(t); return c.length > 0 && c.every((x) => /^:?-{2,}:?$/.test(x)); };
const parseAligns = (line: string): Align[] => splitRow(line).map((c) => (c.startsWith(':') && c.endsWith(':') ? 'center' : c.endsWith(':') ? 'right' : 'left'));

function parseBlocks(src: string): MDBlock[] {
  const lines = (src || '').replace(/\r\n/g, '\n').split('\n');
  const blocks: MDBlock[] = [];
  for (let i = 0; i < lines.length; ) {
    const line = lines[i], t = line.trim();
    if (!t) { i++; continue; }
    const fence = t.match(/^```(.*)$/);
    if (fence) {
      const lang = (fence[1] || '').trim().split(/\s+/)[0] || 'text', body: string[] = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith('```'); i++) body.push(lines[i]);
      if (i < lines.length) i++;
      blocks.push({ type: 'code', lang, body: body.join('\n') }); continue;
    }
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(t)) { blocks.push({ type: 'hr' }); i++; continue; }
    const h = t.match(/^(#{1,4})\s+(.+)$/);
    if (h) { blocks.push({ type: 'heading', level: h[1].length as 1 | 2 | 3 | 4, text: h[2].trim() }); i++; continue; }
    if (t.includes('|') && i + 1 < lines.length && isTableSep(lines[i + 1])) {
      const headers = splitRow(t), aligns = parseAligns(lines[i + 1]), rows: string[][] = [];
      for (i += 2; i < lines.length && lines[i].trim() && lines[i].includes('|'); i++) rows.push(splitRow(lines[i]));
      blocks.push({ type: 'table', headers, aligns, rows }); continue;
    }
    if (t.startsWith('>')) {
      const q: string[] = [];
      for (; i < lines.length && lines[i].trim().startsWith('>'); i++) q.push(lines[i].trim().replace(/^>\s?/, ''));
      blocks.push({ type: 'blockquote', lines: q }); continue;
    }
    const ul = line.match(/^(\s*)[-*+]\s+(.+)$/), ol = line.match(/^(\s*)\d+\.\s+(.+)$/);
    if (ul || ol) {
      const ordered = Boolean(ol), items: Array<{ indent: number; text: string }> = [];
      const re = ordered ? /^(\s*)\d+\.\s+(.+)$/ : /^(\s*)[-*+]\s+(.+)$/;
      while (i < lines.length) {
        const cur = lines[i], m = cur.match(re);
        if (m) { items.push({ indent: Math.floor(m[1].length / 2), text: m[2] }); i++; }
        else if (cur.trim() && /^\s{2,}/.test(cur) && items.length) { items[items.length - 1].text += ' ' + cur.trim(); i++; }
        else break;
      }
      blocks.push({ type: 'list', ordered, items }); continue;
    }
    const p: string[] = [];
    while (i < lines.length) {
      const cur = lines[i], ct = cur.trim();
      if (p.length && (!ct || ct.startsWith('```') || /^#{1,4}\s+\S/.test(ct) || /^(-{3,}|\*{3,}|_{3,})$/.test(ct) || ct.startsWith('>') || /^(\s*)([-*+]|\d+\.)\s+\S/.test(cur) || (ct.includes('|') && i + 1 < lines.length && isTableSep(lines[i + 1])))) break;
      p.push(cur); i++;
    }
    if (p.length) blocks.push({ type: 'paragraph', text: p.join('\n') });
  }
  return blocks;
}

function renderInline(text: string): ReactNode[] {
  const nodes: ReactNode[] = [], re = /(`[^`\n]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*|\[[^\]\n]+\]\([^)\n]+\))/g;
  let last = 0, k = 0, m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) nodes.push(text.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('`')) nodes.push(<code key={k++} className="rounded-sm border border-zinc-200/80 bg-[#F2F3F7] px-1.5 py-0.5 font-mono text-[12px] text-indigo-700 dark:border-zinc-700/80 dark:bg-zinc-800/80 dark:text-indigo-300">{tok.slice(1, -1)}</code>);
    else if (tok.startsWith('**')) nodes.push(<strong key={k++} className="font-semibold text-zinc-950 dark:text-zinc-50">{renderInline(tok.slice(2, -2))}</strong>);
    else if (tok.startsWith('*')) nodes.push(<em key={k++} className="italic">{tok.slice(1, -1)}</em>);
    else {
      const lm = tok.match(/^\[([^\]\n]+)\]\(([^)\n]+)\)$/);
      if (lm && /^https?:\/\//i.test(lm[2].trim())) nodes.push(<a key={k++} href={lm[2].trim()} target="_blank" rel="noreferrer" className="text-indigo-600 underline decoration-indigo-300 underline-offset-2 hover:text-indigo-700 dark:text-indigo-400 dark:decoration-indigo-500/50">{lm[1]}</a>);
      else if (lm) nodes.push(<code key={k++} className="rounded-sm bg-zinc-100 px-1.5 py-0.5 font-mono text-[12px] text-zinc-700 dark:bg-zinc-800 dark:text-zinc-300">{lm[1]}</code>);
      else nodes.push(tok);
    }
    last = m.index + tok.length;
  }
  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

const HEADING_CLS: Record<1 | 2 | 3 | 4, string> = {
  1: 'border-b border-zinc-200 pb-2.5 text-xl font-semibold tracking-[-0.025em] text-zinc-950 dark:border-zinc-800 dark:text-zinc-50',
  2: 'pt-3 text-[16px] font-semibold tracking-[-0.02em] text-zinc-950 dark:text-zinc-50',
  3: 'pt-1.5 text-[14.5px] font-semibold text-zinc-900 dark:text-zinc-100',
  4: 'text-[13.5px] font-semibold text-zinc-800 dark:text-zinc-200',
};

export const MarkdownView = memo(function MarkdownView({ content, onCopy }: { content: string; onCopy?: (text: string) => void }) {
  const { t } = useI18n();
  const blocks = useMemo(() => parseBlocks(content || ''), [content]);
  return (
    <div className="space-y-3.5 text-[13.5px] leading-relaxed text-zinc-700 dark:text-zinc-300 break-words">
      {blocks.map((b, idx) => {
        if (b.type === 'code') return (
          <div key={idx} className="overflow-hidden rounded-lg border border-zinc-200/90 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#0C0E14]">
            <div className="flex items-center justify-between border-b border-zinc-200/80 bg-[#F2F3F7]/90 px-3 py-1.5 font-mono text-[11.5px] text-zinc-600 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-300">
              <span>{b.lang}</span>
              {onCopy && <button type="button" onClick={() => onCopy(b.body)} className="inline-flex min-h-6 items-center gap-1 rounded-sm px-1.5 py-0.5 text-zinc-700 hover:bg-zinc-200/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:text-zinc-200 dark:hover:bg-zinc-800"><Copy className="h-3 w-3" /> {t('复制', 'Copy')}</button>}
            </div>
            <pre className="overflow-x-auto p-3.5 font-mono text-[12.5px] leading-relaxed text-zinc-900 dark:text-zinc-100"><code>{b.body}</code></pre>
          </div>
        );
        if (b.type === 'heading') {
          const Tag = `h${b.level}` as 'h1' | 'h2' | 'h3' | 'h4';
          return <Tag key={idx} className={HEADING_CLS[b.level]}>{renderInline(b.text)}</Tag>;
        }
        if (b.type === 'hr') return <hr key={idx} className="my-4 border-zinc-200 dark:border-zinc-800" />;
        if (b.type === 'blockquote') return <blockquote key={idx} className="rounded-lg border border-zinc-200/85 bg-[#F7F8FB] px-3.5 py-2.5 text-[12.5px] text-zinc-700 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-300">{b.lines.map((l, i) => <p key={i}>{renderInline(l)}</p>)}</blockquote>;
        if (b.type === 'table') return (
          <div key={idx} className="overflow-x-auto rounded-lg border border-zinc-200/90 bg-white dark:border-zinc-800 dark:bg-[#12151E]">
            <table className="w-full border-collapse text-left text-[12.5px]">
              <thead><tr className="border-b border-zinc-200/80 bg-[#F7F8FB] dark:border-zinc-800 dark:bg-[#161923]">{b.headers.map((h, i) => <th key={i} className="px-3.5 py-2.5 font-semibold text-zinc-700 dark:text-zinc-200" style={{ textAlign: b.aligns[i] || 'left' }}>{renderInline(h)}</th>)}</tr></thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {b.rows.map((row, ri) => <tr key={ri} className="hover:bg-[#F7F8FB]/70 dark:hover:bg-white/[0.02]">{b.headers.map((_, ci) => <td key={ci} className="px-3.5 py-2.5 align-top text-zinc-600 dark:text-zinc-300" style={{ textAlign: b.aligns[ci] || 'left' }}>{renderInline(row[ci] ?? '')}</td>)}</tr>)}
              </tbody>
            </table>
          </div>
        );
        if (b.type === 'list') {
          const Tag = b.ordered ? 'ol' : 'ul';
          return (
            <Tag key={idx} className={`space-y-1.5 pl-5 ${b.ordered ? 'list-decimal' : 'list-disc'}`}>
              {b.items.map((item, i) => <li key={i} style={item.indent > 0 ? { marginLeft: `${item.indent * 16}px` } : undefined} className={!b.ordered && item.indent > 0 ? 'list-[circle] pl-1' : 'pl-1'}>{renderInline(item.text)}</li>)}
            </Tag>
          );
        }
        return <p key={idx} className="leading-relaxed">{b.text.split('\n').map((l, i) => <span key={i}>{i > 0 && <br />}{renderInline(l)}</span>)}</p>;
      })}
    </div>
  );
});
