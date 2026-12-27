import { useMemo, useState } from 'react';
import { ChevronDown, ChevronRight, Plus, Sparkles, Trash2, Users } from 'lucide-react';
import { runnerDisplayName } from '../lib/format';
import { localizeTemplate, useI18n, type TranslateFn } from '../lib/i18n';
import type { AgentTemplate, MCPServerItem, ModelConfig, SkillItem, TeamExpert } from '../types/api';
import { Badge, Btn, CLS, Field, Select, ToggleChip, toggleItem } from './ui';

const CALLSIGN_RE = /^[a-z][a-z0-9_-]{0,23}$/;
const GROUP_NUM_RE = /-\d+$/;
const RESERVED_CALLSIGNS = new Set(['coordinator', 'you', 'monitor', 'all', 'everyone', 'swarm', 'user', 'me', 'system']);

function sanitizeCallsign(raw: string): string {
  return raw.toLowerCase().replace(/[^a-z0-9_-]/g, '').slice(0, 24);
}

export function validateExpertCallsign(raw: string, t: TranslateFn): string {
  const name = raw.trim().toLowerCase();
  if (!name) return t('角色标识不能为空', 'Callsign is required');
  if (!CALLSIGN_RE.test(name)) return t('需以小写字母开头，仅含小写字母、数字、- 和 _，最长 24 位', 'Start with a lowercase letter; use a-z, 0-9, -, _ up to 24 chars');
  if (RESERVED_CALLSIGNS.has(name)) return t('"{name}" 为系统保留名称', '"{name}" is a reserved name', { name });
  if (GROUP_NUM_RE.test(name)) return t('不能以 -数字 结尾', 'Cannot end with -digits');
  return '';
}

export function TeamRosterEditor({
  roster,
  onChange,
  templates,
  allowedTemplates,
  models,
  skills,
  mcpServers,
}: {
  roster: TeamExpert[];
  onChange: (next: TeamExpert[]) => void;
  templates: AgentTemplate[];
  allowedTemplates: string[];
  models: ModelConfig[];
  skills: SkillItem[];
  mcpServers: MCPServerItem[];
}) {
  const { lang, t } = useI18n();
  const [expandedIdx, setExpandedIdx] = useState<number | null>(roster.length > 0 ? 0 : null);

  const runtimeOptions = useMemo(() => {
    const base = [
      { value: 'builtin-react', label: t('默认运行时', 'Default Runtime') },
      { value: 'omp', label: 'OMP' },
      { value: 'pi', label: 'Pi' },
      ...templates
        .filter((tpl) => !tpl.builtin && tpl.id !== 'cli-json' && tpl.id !== 'acp')
        .map((tpl) => {
          const lt = localizeTemplate(tpl, lang);
          return { value: tpl.id, label: `${lt.name.split(' (')[0]} · ${tpl.base_runner || tpl.id}` };
        }),
    ];
    const allowed = allowedTemplates.length > 0 ? new Set(allowedTemplates) : null;
    const filtered = allowed ? base.filter((opt) => allowed.has(opt.value)) : base;
    return [
      { value: '', label: t('跟随团队默认运行时', 'Inherit team runtime') },
      ...filtered,
    ];
  }, [allowedTemplates, lang, t, templates]);

  const modelOptions = useMemo(() => [
    { value: '', label: t('跟随团队默认模型', 'Inherit team model') },
    ...models.map((m) => ({
      value: m.id,
      label: `${m.name} · ${m.model_id}`,
      searchText: `${m.name} ${m.model_id}`,
    })),
  ], [models, t]);

  const updateItem = (idx: number, patch: Partial<TeamExpert>) => {
    onChange(roster.map((item, i) => (i === idx ? { ...item, ...patch } : item)));
  };

  const removeItem = (idx: number) => {
    const next = roster.filter((_, i) => i !== idx);
    onChange(next);
    if (expandedIdx === idx) setExpandedIdx(next.length > 0 ? Math.min(idx, next.length - 1) : null);
    else if (expandedIdx !== null && expandedIdx > idx) setExpandedIdx(expandedIdx - 1);
  };

  const addExpert = () => {
    const used = new Set(roster.map((e) => e.name.toLowerCase()));
    let idx = roster.length + 1;
    let name = `expert${idx}`;
    while (used.has(name)) {
      idx += 1;
      name = `expert${idx}`;
    }
    const next = [...roster, { name, title: '', description: '', system_prompt: '', runner: '', model_config_id: '', skill_ids: [], mcp_bindings: [], auto_join: true }];
    onChange(next);
    setExpandedIdx(next.length - 1);
  };

  const applyPreset = (kind: 'eng' | 'research') => {
    const preset: TeamExpert[] = kind === 'eng'
      ? [
          {
            name: 'backend',
            title: t('后端架构师', 'Backend Architect'),
            description: t('负责服务端接口、数据模型、并发与性能优化', 'Owns APIs, storage models, concurrency, and performance'),
            system_prompt: t('关注接口契约、并发安全、数据一致性与可维护性，给出可执行落地方案。', 'Focus on API contracts, concurrency safety, data consistency, and executable designs.'),
            auto_join: true,
          },
          {
            name: 'frontend',
            title: t('前端交互专家', 'Frontend Specialist'),
            description: t('负责页面信息架构、交互状态机与双语文案设计', 'Owns UI architecture, state machines, and bilingual copy'),
            system_prompt: t('关注信息层级、组件状态边界、异常空态与前后端字段对齐。', 'Focus on UI hierarchy, edge states, and strict alignment with backend schemas.'),
            auto_join: true,
          },
          {
            name: 'security',
            title: t('安全与运维专家', 'Security & SRE'),
            description: t('负责权限隔离、风控防绕过、降级策略与可观测性审查', 'Owns isolation, abuse prevention, fallbacks, and observability'),
            system_prompt: t('从多租户隔离、越权风险、限流绕过、熔断降级与监控告警角度严格把关。', 'Audit tenant isolation, auth boundaries, abuse vectors, fallbacks, and metrics.'),
            auto_join: true,
          },
        ]
      : [
          {
            name: 'researcher',
            title: t('调研分析专家', 'Research Analyst'),
            description: t('负责资料检索、竞品对比与关键事实核验', 'Owns fact gathering, benchmarks, and competitive analysis'),
            system_prompt: t('注重事实来源、数据口径统一和结构化对比表。', 'Prioritize verifiable facts, consistent metrics, and structured comparisons.'),
            auto_join: true,
          },
          {
            name: 'writer',
            title: t('内容撰写专家', 'Technical Writer'),
            description: t('负责整理逻辑结构并输出清晰可读的成稿', 'Owns clear structure and polished deliverables'),
            system_prompt: t('行文简洁直接、结论先行、避免冗余套话。', 'Write clearly and concisely with conclusions up front.'),
            auto_join: true,
          },
          {
            name: 'reviewer',
            title: t('质量评审专家', 'Quality Reviewer'),
            description: t('负责核对逻辑漏洞、遗漏项与最终验收标准', 'Owns gap checks, accuracy review, and final sign-off'),
            system_prompt: t('逐条核对需求覆盖度、数据一致性与结论可执行性。', 'Verify requirements coverage, consistency, and actionability item by item.'),
            auto_join: true,
          },
        ];
    onChange(preset);
    setExpandedIdx(0);
  };

  return (
    <div className="space-y-2.5 rounded-xl border border-zinc-200/90 bg-[#F7F8FB] p-3 dark:border-zinc-800 dark:bg-[#0D1017]">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5">
          <Users className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
          <span className="text-xs font-semibold text-zinc-900 dark:text-zinc-100">{t('预置专家名册', 'Preset Expert Roster')}</span>
          <Badge mono>{roster.length}</Badge>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          {roster.length === 0 && (
            <>
              <Btn size="xs" onClick={() => applyPreset('eng')}>
                <Sparkles className="h-3 w-3" /> {t('研发三人组', 'Eng Trio')}
              </Btn>
              <Btn size="xs" onClick={() => applyPreset('research')}>
                <Sparkles className="h-3 w-3" /> {t('调研写作组', 'Research Trio')}
              </Btn>
            </>
          )}
          <Btn size="xs" onClick={addExpert}>
            <Plus className="h-3 w-3" /> {t('添加专家', 'Add Expert')}
          </Btn>
        </div>
      </div>

      {!roster.length ? (
        <div className="rounded-lg border border-dashed border-zinc-200 bg-white px-3 py-3 text-[11.5px] text-zinc-500 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-400">
          {t('未配置固定专家时，协调者会在对话中按任务临时拆分角色；添加专家后，协作将优先按名册继承专属提示词、模型与能力。', 'Without a preset roster, the coordinator spawns ad-hoc workers per task. Add experts to bind reusable prompts, models, skills, and MCP servers.')}
        </div>
      ) : (
        <div className="space-y-2">
          {roster.map((item, idx) => {
            const isOpen = expandedIdx === idx;
            const callsignErr = validateExpertCallsign(item.name || '', t);
            const boundMCPIDs = (item.mcp_bindings ?? []).map((b) => b.mcp_id);
            const skillCount = item.skill_ids?.length ?? 0;
            const mcpCount = boundMCPIDs.length;
            return (
              <div key={idx} className="overflow-hidden rounded-lg border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-[#151822]">
                <div className="flex items-center gap-2 px-3 py-2">
                  <button
                    type="button"
                    onClick={() => setExpandedIdx(isOpen ? null : idx)}
                    className="flex min-w-0 flex-1 items-center gap-2 text-left"
                  >
                    {isOpen ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-zinc-400" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-zinc-400" />}
                    <span className="shrink-0 font-mono text-xs font-semibold text-zinc-900 dark:text-zinc-100">@{item.name || 'unnamed'}</span>
                    {item.title && <span className="truncate text-xs text-zinc-600 dark:text-zinc-300">{item.title}</span>}
                    <div className="ml-auto flex shrink-0 flex-wrap items-center gap-1">
                      {item.runner && <Badge>{runnerDisplayName(item.runner, lang)}</Badge>}
                      {skillCount > 0 && <Badge tone="indigo">{skillCount} Skills</Badge>}
                      {mcpCount > 0 && <Badge tone="violet">{mcpCount} MCP</Badge>}
                      {item.auto_join && <Badge tone="emerald">{t('默认参与', 'Auto')}</Badge>}
                    </div>
                  </button>
                  <button
                    type="button"
                    onClick={() => removeItem(idx)}
                    aria-label={t('移除专家', 'Remove expert')}
                    className="rounded p-1 text-zinc-400 transition hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>

                {isOpen && (
                  <div className="space-y-3 border-t border-zinc-100 px-3 py-3 dark:border-zinc-800">
                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                      <Field label={t('角色标识', 'Callsign')}>
                        <input
                          value={item.name}
                          onChange={(e) => updateItem(idx, { name: sanitizeCallsign(e.target.value) })}
                          placeholder="backend"
                          className={`${CLS.input} font-mono ${callsignErr ? 'border-red-400 focus:border-red-500 dark:border-red-500/70' : ''}`}
                        />
                        {callsignErr && <div className="mt-1 text-[11px] text-red-600 dark:text-red-400">{callsignErr}</div>}
                      </Field>
                      <Field label={t('专家职称', 'Title')}>
                        <input
                          value={item.title || ''}
                          onChange={(e) => updateItem(idx, { title: e.target.value })}
                          placeholder={t('例如：后端架构师', 'e.g. Backend Architect')}
                          className={CLS.input}
                        />
                      </Field>
                    </div>

                    <Field label={t('职责说明', 'Responsibility')}>
                      <input
                        value={item.description || ''}
                        onChange={(e) => updateItem(idx, { description: e.target.value })}
                        placeholder={t('简述该专家负责的任务边界，协调者据此分工', 'Brief scope used by the coordinator when assigning tasks')}
                        className={CLS.input}
                      />
                    </Field>

                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                      <Field label={t('运行时', 'Runtime')}>
                        <Select
                          value={item.runner || ''}
                          onChange={(runner) => updateItem(idx, { runner })}
                          options={runtimeOptions}
                        />
                      </Field>
                      <Field label={t('模型配置', 'Model')}>
                        <Select
                          value={item.model_config_id || ''}
                          onChange={(modelConfigID) => {
                            const mc = models.find((m) => m.id === modelConfigID);
                            updateItem(idx, { model_config_id: modelConfigID, model: mc?.model_id || '' });
                          }}
                          options={modelOptions}
                        />
                      </Field>
                    </div>

                    <Field label={t('专属系统提示词', 'System Prompt')}>
                      <textarea
                        rows={3}
                        value={item.system_prompt || ''}
                        onChange={(e) => updateItem(idx, { system_prompt: e.target.value })}
                        placeholder={t('输入该专家的专业规范、检查清单或输出格式要求...', 'Specialist instructions, checklists, or output guidelines...')}
                        className={CLS.textarea}
                      />
                    </Field>

                    {skills.length > 0 && (
                      <Field label={t('绑定 Skills', 'Bound Skills')}>
                        <div className="flex flex-wrap gap-1.5">
                          {skills.map((sk) => {
                            const active = (item.skill_ids ?? []).includes(sk.id);
                            return (
                              <ToggleChip
                                key={sk.id}
                                active={active}
                                label={`${active ? '✓ ' : '+ '}${sk.name}`}
                                onClick={() => updateItem(idx, { skill_ids: toggleItem(item.skill_ids ?? [], sk.id) })}
                              />
                            );
                          })}
                        </div>
                      </Field>
                    )}

                    {mcpServers.length > 0 && (
                      <Field label={t('绑定 MCP 服务', 'Bound MCP Servers')}>
                        <div className="flex flex-wrap gap-1.5">
                          {mcpServers.filter((srv) => srv.enabled !== false).map((srv) => {
                            const active = boundMCPIDs.includes(srv.id);
                            return (
                              <ToggleChip
                                key={srv.id}
                                active={active}
                                label={`${active ? '✓ ' : '+ '}${srv.name}`}
                                onClick={() => {
                                  const nextBindings = active
                                    ? (item.mcp_bindings ?? []).filter((b) => b.mcp_id !== srv.id)
                                    : [...(item.mcp_bindings ?? []), { mcp_id: srv.id }];
                                  updateItem(idx, { mcp_bindings: nextBindings });
                                }}
                              />
                            );
                          })}
                        </div>
                      </Field>
                    )}

                    <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-600 dark:text-zinc-300">
                      <input
                        type="checkbox"
                        checked={Boolean(item.auto_join)}
                        onChange={(e) => updateItem(idx, { auto_join: e.target.checked })}
                        className="h-3.5 w-3.5 rounded border-zinc-300 accent-indigo-600 dark:border-zinc-600 dark:accent-indigo-400"
                      />
                      <span>{t('默认优先参与该团队协作', 'Prioritize joining team collaborations by default')}</span>
                    </label>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
