import { useState } from 'react';
import { AlertCircle, ArrowRight, CheckCircle2, Loader2, Network, Plus, Users } from 'lucide-react';
import { hubAPI } from '../lib/api';
import { runnerDisplayName } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { CopilotTeamProposal } from '../types/api';
import { Badge, Btn, CLS } from './ui';

export function TeamProposalCard({
  proposal,
  onCreated,
  onOpenTeam,
  onNotify,
}: {
  proposal: CopilotTeamProposal;
  onCreated: (teamID: string) => void;
  onOpenTeam: (teamID: string) => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { lang, t } = useI18n();
  const [teamID, setTeamID] = useState(proposal.request.id || '');
  const [teamName, setTeamName] = useState(proposal.request.name || '');
  const [creating, setCreating] = useState(false);
  const [createdID, setCreatedID] = useState('');
  const [errMsg, setErrMsg] = useState('');

  const roster = proposal.request.roster ?? [];

  const handleCreate = async () => {
    const cleanID = teamID.trim().toLowerCase();
    const cleanName = teamName.trim() || cleanID;
    if (!cleanID) {
      setErrMsg(t('请填写团队 ID', 'Team ID is required'));
      return;
    }
    setCreating(true);
    setErrMsg('');
    try {
      const created = await hubAPI.createTeam({
        ...proposal.request,
        id: cleanID,
        name: cleanName,
      });
      const finalID = created.id || cleanID;
      setCreatedID(finalID);
      onCreated(finalID);
      onNotify(t('已创建 Agent 团队 {name}', 'Created Agent team {name}', { name: cleanName }), 'ok');
    } catch (err) {
      setErrMsg((err as Error).message || t('创建团队失败', 'Failed to create team'));
    } finally {
      setCreating(false);
    }
  };

  return (
    <div className="overflow-hidden rounded-xl border border-violet-200/85 bg-violet-50/35 dark:border-violet-500/30 dark:bg-violet-500/8">
      <div className="flex items-center justify-between gap-2 border-b border-violet-200/70 bg-white/90 px-3.5 py-2.5 dark:border-violet-500/20 dark:bg-[#151822]">
        <span className="inline-flex items-center gap-2 text-xs font-semibold text-zinc-900 dark:text-zinc-100">
          <Network className="h-4 w-4 text-violet-600 dark:text-violet-400" />
          {t('Agent 团队创建方案', 'Agent Team Proposal')}
        </span>
        {createdID ? (
          <Badge tone="emerald"><CheckCircle2 className="h-3 w-3" /> {t('已创建', 'Created')}</Badge>
        ) : (
          <Badge tone="violet">{t('待确认', 'Ready to Create')}</Badge>
        )}
      </div>

      <div className="space-y-3 p-3.5 text-xs">
        {proposal.summary && (
          <p className="text-zinc-600 dark:text-zinc-300">{proposal.summary}</p>
        )}

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('团队 ID', 'Team ID')}</div>
            <input
              value={teamID}
              disabled={creating || Boolean(createdID)}
              onChange={(e) => setTeamID(e.target.value)}
              className={`${CLS.input} h-8 font-mono text-xs`}
            />
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('团队名称', 'Team Name')}</div>
            <input
              value={teamName}
              disabled={creating || Boolean(createdID)}
              onChange={(e) => setTeamName(e.target.value)}
              className={`${CLS.input} h-8 text-xs`}
            />
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('协调者模型', 'Coordinator Model')}</div>
            <div className="flex h-8 items-center rounded-md border border-zinc-200/90 bg-white px-2.5 font-medium text-zinc-700 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-200">
              <span className="truncate">{proposal.model_name || proposal.request.leader_model || t('默认模型', 'Default Model')}</span>
            </div>
          </div>
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('运行时与并发护栏', 'Runtime & Limits')}</div>
            <div className="truncate font-mono text-zinc-700 dark:text-zinc-200">
              {runnerDisplayName(proposal.request.leader_runner, lang)} · {proposal.request.max_subagents || 4} / {proposal.request.max_calls || 16}
            </div>
          </div>
        </div>

        {proposal.request.description && (
          <div>
            <div className="mb-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('团队职责', 'Mission')}</div>
            <div className="rounded-lg border border-zinc-200/80 bg-white px-2.5 py-2 text-zinc-700 dark:border-zinc-800 dark:bg-[#161923] dark:text-zinc-300">
              {proposal.request.description}
            </div>
          </div>
        )}

        {roster.length > 0 && (
          <div className="space-y-1.5">
            <div className="flex items-center gap-1.5 text-[11px] font-medium text-zinc-500 dark:text-zinc-400">
              <Users className="h-3.5 w-3.5" />
              <span>{t('专家名册 · {n} 名成员', 'Specialist Roster · {n} members', { n: roster.length })}</span>
            </div>
            <div className="space-y-1.5">
              {roster.map((ex) => (
                <div key={ex.name} className="rounded-lg border border-zinc-200/80 bg-white px-3 py-2 dark:border-zinc-800 dark:bg-[#161923]">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono font-semibold text-violet-700 dark:text-violet-300">@{ex.name}</span>
                    {ex.title && <span className="font-medium text-zinc-800 dark:text-zinc-100">{ex.title}</span>}
                    {ex.auto_join && <Badge tone="emerald">{t('默认入群', 'Auto-join')}</Badge>}
                    {(ex.skill_ids?.length ?? 0) > 0 && <Badge tone="slate">{ex.skill_ids!.length} Skills</Badge>}
                  </div>
                  {ex.description && <p className="mt-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">{ex.description}</p>}
                  {ex.system_prompt && (
                    <details className="mt-1">
                      <summary className="cursor-pointer text-[11px] text-zinc-500 select-none hover:text-zinc-700 dark:text-zinc-400">
                        {t('查看专家提示词', 'View Prompt')}
                      </summary>
                      <pre className="mt-1 max-h-28 overflow-auto rounded bg-zinc-50 p-2 whitespace-pre-wrap font-mono text-[10.5px] text-zinc-700 dark:bg-zinc-900 dark:text-zinc-300">
                        {ex.system_prompt}
                      </pre>
                    </details>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}

        {(proposal.warnings?.length ?? 0) > 0 && (
          <div className="space-y-1 rounded-lg border border-amber-200 bg-amber-50/80 px-2.5 py-2 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-300">
            {proposal.warnings!.map((w, i) => <div key={i}>• {w}</div>)}
          </div>
        )}

        {errMsg && (
          <div className="flex items-center gap-1.5 rounded-lg border border-red-200 bg-red-50 px-2.5 py-2 text-[11px] text-red-700 dark:border-red-500/30 dark:bg-red-950/30 dark:text-red-300">
            <AlertCircle className="h-3.5 w-3.5 shrink-0" />
            <span>{errMsg}</span>
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-1">
          {createdID ? (
            <Btn variant="primary" size="xs" onClick={() => onOpenTeam(createdID)}>
              {t('打开团队', 'Open Team')} <ArrowRight className="h-3 w-3" />
            </Btn>
          ) : (
            <Btn variant="primary" size="xs" disabled={creating} onClick={() => void handleCreate()}>
              {creating ? <Loader2 className="h-3 w-3 animate-spin" /> : <Plus className="h-3 w-3" />}
              {creating ? t('创建中...', 'Creating...') : t('确认创建团队', 'Confirm Create Team')}
            </Btn>
          )}
        </div>
      </div>
    </div>
  );
}
