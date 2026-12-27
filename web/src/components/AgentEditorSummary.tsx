import { useMemo } from 'react';
import {
  AlertTriangle, BookOpen, CheckCircle2, Cpu, FileText, Globe, Loader2,
  Network, Plug, SlidersHorizontal, Wrench, X,
} from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { AgentForm } from '../lib/agentForm';
import type { MCPServerItem, ModelConfig, SkillItem } from '../types/api';
import { Badge, Btn, type Tone } from './ui';

export type EditorSectionID = 'basic' | 'prompt' | 'skills' | 'mcps' | 'tools' | 'collab' | 'advanced';

export interface AgentEditorSummaryProps {
  form: AgentForm;
  isRecreate: boolean;
  isFormDirty: boolean;
  deploy: { active: boolean; pct: number; sec: number };
  selectedModel?: ModelConfig;
  runtimeLabel: string;
  specChip: string;
  defaultGateway: string;
  effectiveWebSearch: boolean;
  wsQuotaKnown: boolean;
  wsQuotaMatches: boolean;
  runnerImgMismatch: boolean;
  selectedWSCPU: string;
  selectedWSMem: string;
  supportsSkills: boolean;
  supportsMCP: boolean;
  skills: SkillItem[];
  mcps: MCPServerItem[];
  skillsCnt: number;
  mcpSelectedCnt: number;
  toolSummaryText: string;
  toolTone: Tone;
  collabSummaryText: string;
  envTotalCnt: number;
  onJumpSection: (id: EditorSectionID) => void;
  onRemoveSkill: (id: string) => void;
  onRemoveMCP: (id: string) => void;
  onAlignQuota: () => void;
  onLeave: () => void;
  onSubmit: () => void;
}

export function AgentEditorSummary({
  form: f,
  isRecreate,
  isFormDirty,
  deploy,
  selectedModel,
  runtimeLabel,
  specChip,
  defaultGateway,
  effectiveWebSearch,
  wsQuotaKnown,
  wsQuotaMatches,
  runnerImgMismatch,
  selectedWSCPU,
  selectedWSMem,
  supportsSkills,
  supportsMCP,
  skills,
  mcps,
  skillsCnt,
  mcpSelectedCnt,
  toolSummaryText,
  toolTone,
  collabSummaryText,
  envTotalCnt,
  onJumpSection,
  onRemoveSkill,
  onRemoveMCP,
  onAlignQuota,
  onLeave,
  onSubmit,
}: AgentEditorSummaryProps) {
  const { t } = useI18n();

  const reasoningLabels: Record<string, string> = {
    '': t('跟随模型', 'Inherit'),
    none: t('关闭', 'None'),
    minimal: t('极低', 'Minimal'),
    low: t('低', 'Low'),
    medium: t('中', 'Medium'),
    high: t('高', 'High'),
    xhigh: t('极高', 'XHigh'),
  };

  const selectedSkills = useMemo(
    () => skills.filter((s) => f.selectedLibSkillIDs.includes(s.id)),
    [skills, f.selectedLibSkillIDs],
  );
  const selectedMCPs = useMemo(
    () => mcps.filter((m) => m.id in f.selectedMCPBindings),
    [mcps, f.selectedMCPBindings],
  );
  const inlineSkillCount = (f.skillName.trim() && f.skillContent.trim() ? 1 : 0) + f.extraSkills.length;
  const promptLen = f.systemPrompt.trim().length;
  const hasCustomMCPJSON = Boolean(f.mcpJSON.trim());
  const showQuotaWarn = wsQuotaKnown && (!wsQuotaMatches || runnerImgMismatch);

  return (
    <div className="flex max-h-[calc(100vh-104px)] flex-col overflow-hidden rounded-xl border border-zinc-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.03)] dark:border-zinc-800 dark:bg-zinc-900/90 dark:shadow-none">
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-zinc-200 px-4 py-3 dark:border-zinc-800">
        <div className="flex items-center gap-2">
          <Cpu className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
          <span className="text-xs font-semibold text-zinc-900 dark:text-zinc-100">{t('配置总览', 'Configuration Summary')}</span>
        </div>
        <div className="flex items-center gap-1.5">
          {isFormDirty && !deploy.active && <Badge tone="amber">{t('未保存', 'Unsaved')}</Badge>}
          <Badge tone="slate">{isRecreate ? t('更新', 'Edit') : t('新建', 'New')}</Badge>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
      {/* Core Specs */}
      <div className="space-y-2.5 border-b border-zinc-200 px-4 py-3.5 text-xs dark:border-zinc-800">
        <button
          type="button"
          onClick={() => onJumpSection('basic')}
          className="flex w-full items-start justify-between gap-3 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{t('实例名称', 'Instance')}</span>
          <span className={`truncate font-mono font-semibold ${f.name.trim() ? 'text-zinc-900 dark:text-zinc-100' : 'text-amber-600 dark:text-amber-400'}`}>
            {f.name.trim() || t('待填写', 'Required')}
          </span>
        </button>

        <button
          type="button"
          onClick={() => onJumpSection('basic')}
          className="flex w-full items-start justify-between gap-3 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{t('模型', 'Model')}</span>
          <div className="min-w-0 text-right">
            <div className="truncate font-medium text-zinc-900 dark:text-zinc-100">
              {selectedModel ? selectedModel.name : (f.model.trim() || '—')}
            </div>
            {selectedModel && selectedModel.model_id !== selectedModel.name && (
              <div className="truncate font-mono text-[10.5px] text-zinc-400 dark:text-zinc-500">{selectedModel.model_id}</div>
            )}
          </div>
        </button>

        <div className="flex items-center justify-between gap-3">
          <span className="text-zinc-500 dark:text-zinc-400">{t('思考强度', 'Reasoning')}</span>
          <span className="font-medium text-zinc-800 dark:text-zinc-200">{reasoningLabels[f.reasoningEffort] ?? f.reasoningEffort}</span>
        </div>

        <button
          type="button"
          onClick={() => onJumpSection('basic')}
          className="flex w-full items-center justify-between gap-3 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{t('工作环境', 'Environment')}</span>
          <div className="flex min-w-0 items-center gap-1.5">
            {wsQuotaKnown && wsQuotaMatches && !runnerImgMismatch && (
              <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
            )}
            <span className="truncate font-mono text-zinc-800 dark:text-zinc-200">
              {f.workspace || t('默认工作环境', 'Default')}
            </span>
          </div>
        </button>

        <button
          type="button"
          onClick={() => onJumpSection('advanced')}
          className="flex w-full items-center justify-between gap-3 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{t('运行时与算力', 'Runtime & Spec')}</span>
          <span className="truncate font-mono text-[11px] text-zinc-700 dark:text-zinc-300">
            {runtimeLabel} · {specChip}
          </span>
        </button>

        <div className="flex items-center justify-between gap-3">
          <span className="inline-flex items-center gap-1 text-zinc-500 dark:text-zinc-400">
            <Globe className="h-3 w-3" />
            {t('联网搜索', 'Web Search')}
          </span>
          <Badge tone={effectiveWebSearch ? 'emerald' : 'slate'}>
            {effectiveWebSearch ? t('已开启', 'On') : t('关闭', 'Off')}
          </Badge>
        </div>

        {f.gateway && f.gateway !== defaultGateway && (
          <button
            type="button"
            onClick={() => onJumpSection('advanced')}
            className="flex w-full items-center justify-between gap-3 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
          >
            <span className="shrink-0 text-zinc-500 dark:text-zinc-400">{t('出网网关', 'Gateway')}</span>
            <span className="truncate font-mono text-[11px] text-zinc-700 dark:text-zinc-300">{f.gateway}</span>
          </button>
        )}
      </div>

      {/* Capabilities & Policies */}
      <div className="space-y-3 px-4 py-3.5 text-xs">
        <button
          type="button"
          onClick={() => onJumpSection('prompt')}
          className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
            <FileText className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            {t('系统提示词', 'System Prompt')}
          </span>
          <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
            {promptLen > 0 ? t('{n} 字', '{n} chars', { n: promptLen }) : t('未设置', 'Empty')}
          </span>
        </button>

        {/* Skills */}
        <div className="space-y-1.5">
          <button
            type="button"
            onClick={() => onJumpSection('skills')}
            className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
          >
            <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
              <BookOpen className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
              {t('技能 · Skill', 'Skills')}
            </span>
            <Badge tone="slate" mono>
              {supportsSkills ? skillsCnt : t('不支持', 'N/A')}
            </Badge>
          </button>
          {supportsSkills && (selectedSkills.length > 0 || inlineSkillCount > 0) && (
            <div className="flex flex-wrap gap-1 pt-0.5">
              {selectedSkills.map((sk) => (
                <span
                  key={sk.id}
                  className="inline-flex max-w-full items-center gap-1 rounded border border-zinc-200 bg-zinc-50 px-1.5 py-0.5 text-[11px] text-zinc-800 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200"
                >
                  <span className="truncate">{sk.name}</span>
                  <button
                    type="button"
                    aria-label={t('移除技能 {name}', 'Remove skill {name}', { name: sk.name })}
                    onClick={() => onRemoveSkill(sk.id)}
                    className="shrink-0 rounded text-zinc-400 hover:bg-zinc-200/70 hover:text-zinc-900 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
                  >
                    <X className="h-2.5 w-2.5" />
                  </button>
                </span>
              ))}
              {inlineSkillCount > 0 && (
                <Badge tone="slate">{t('内联 {n}', '{n} inline', { n: inlineSkillCount })}</Badge>
              )}
            </div>
          )}
        </div>

        {/* Connectors */}
        <div className="space-y-1.5">
          <button
            type="button"
            onClick={() => onJumpSection('mcps')}
            className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
          >
            <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
              <Plug className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
              {t('连接器', 'Connectors')}
            </span>
            <Badge tone="slate" mono>
              {supportsMCP ? mcpSelectedCnt + (hasCustomMCPJSON ? 1 : 0) : t('不支持', 'N/A')}
            </Badge>
          </button>
          {supportsMCP && (selectedMCPs.length > 0 || hasCustomMCPJSON) && (
            <div className="flex flex-wrap gap-1 pt-0.5">
              {selectedMCPs.map((m) => {
                const allowed = f.selectedMCPBindings[m.id] ?? [];
                const total = m.cached_tools?.length ?? 0;
                return (
                  <span
                    key={m.id}
                    className="inline-flex max-w-full items-center gap-1 rounded border border-zinc-200 bg-zinc-50 px-1.5 py-0.5 text-[11px] text-zinc-800 dark:border-zinc-700 dark:bg-zinc-800/80 dark:text-zinc-200"
                  >
                    <span className="truncate">{m.name}</span>
                    {allowed.length > 0 && total > 0 && (
                      <span className="shrink-0 font-mono text-[10px] text-zinc-500 dark:text-zinc-400">{allowed.length}/{total}</span>
                    )}
                    <button
                      type="button"
                      aria-label={t('移除连接器 {name}', 'Remove connector {name}', { name: m.name })}
                      onClick={() => onRemoveMCP(m.id)}
                      className="shrink-0 rounded text-zinc-400 hover:bg-zinc-200/70 hover:text-zinc-900 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  </span>
                );
              })}
              {hasCustomMCPJSON && <Badge tone="slate">JSON</Badge>}
            </div>
          )}
        </div>

        {/* Tools */}
        <button
          type="button"
          onClick={() => onJumpSection('tools')}
          className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
            <Wrench className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            {t('工具策略', 'Tools')}
          </span>
          <Badge tone={toolTone}>{toolSummaryText}</Badge>
        </button>

        {/* Team Collab */}
        <button
          type="button"
          onClick={() => onJumpSection('collab')}
          className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
            <Network className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            {t('团队协作', 'Agent Team')}
          </span>
          {f.enableCollab ? (
            <Badge tone="slate">{collabSummaryText}</Badge>
          ) : (
            <span className="text-[11px] text-zinc-400 dark:text-zinc-500">{collabSummaryText}</span>
          )}
        </button>

        {/* Env Vars */}
        <button
          type="button"
          onClick={() => onJumpSection('advanced')}
          className="flex w-full items-center justify-between gap-2 rounded-md text-left transition hover:text-zinc-950 dark:hover:text-zinc-50"
        >
          <span className="inline-flex items-center gap-1.5 text-zinc-600 dark:text-zinc-300">
            <SlidersHorizontal className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" />
            {t('环境变量', 'Env Vars')}
          </span>
          <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">
            {envTotalCnt > 0 ? t('{n} 项', '{n} items', { n: envTotalCnt }) : t('默认', 'Default')}
          </span>
        </button>

        {showQuotaWarn && (
          <div className="flex items-start gap-2 rounded-lg border border-amber-200/80 bg-amber-50/70 px-2.5 py-2 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200">
            <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
            <div className="min-w-0 flex-1 space-y-1">
              <p className="leading-relaxed">
                {runnerImgMismatch
                  ? t('运行时镜像与工作区不同，首次启动将重建快照。', 'Image differs from workspace; first start rebuilds snapshot.')
                  : t('算力与工作区 {spec} 不一致。', 'Quota differs from workspace {spec}.', { spec: `${selectedWSCPU.endsWith('m') ? selectedWSCPU : `${selectedWSCPU}C`}/${selectedWSMem}` })}
              </p>
              {!runnerImgMismatch && (
                <button type="button" onClick={onAlignQuota} className="font-semibold underline hover:opacity-80">
                  {t('一键对齐规格', 'Match Workspace Spec')}
                </button>
              )}
            </div>
          </div>
        )}
      </div>

      </div>

      {/* Action Footer */}
      <div className="shrink-0 space-y-2.5 border-t border-zinc-200 bg-[#fafafa] px-4 py-3.5 dark:border-zinc-800 dark:bg-zinc-950/40">
        {deploy.active && (
          <div className="space-y-1.5">
            <div className="flex items-center justify-between font-mono text-[11px] text-zinc-600 dark:text-zinc-300">
              <span className="inline-flex items-center gap-1.5">
                <Loader2 className="h-3.5 w-3.5 animate-spin text-zinc-900 dark:text-zinc-100" />
                {isRecreate ? t('更新应用中...', 'Applying changes...') : t('部署中...', 'Deploying...')}
              </span>
              <span>{deploy.sec}s · {deploy.pct}%</span>
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
              <div className="h-full rounded-full bg-zinc-900 transition-all duration-300 dark:bg-zinc-100" style={{ width: `${deploy.pct}%` }} />
            </div>
          </div>
        )}
        <div className="flex flex-col gap-2">
          <Btn variant="primary" className="w-full" disabled={deploy.active} onClick={onSubmit}>
            {deploy.active
              ? (isRecreate ? t('更新中 · {pct}%', 'Updating · {pct}%', { pct: deploy.pct }) : t('创建中 · {pct}%', 'Creating · {pct}%', { pct: deploy.pct }))
              : isRecreate ? t('保存并应用', 'Save & Apply') : t('创建 Agent', 'Create Agent')}
          </Btn>
          <Btn className="w-full" disabled={deploy.active} onClick={onLeave}>
            {t('取消', 'Cancel')}
          </Btn>
        </div>
      </div>
    </div>
  );
}
