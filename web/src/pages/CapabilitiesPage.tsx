import { useCallback, useEffect, useRef, useState } from 'react';
import { BookOpen, CheckCircle2, FileArchive, KeyRound, Loader2, Pencil, Plug, Plus, Radar, RefreshCw, Trash2, Upload, Wrench } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { AdvancedSection, Badge, Btn, CardSkeletonGrid, Checkbox, CLS, EmptyState, Field, GatewaySelect, Modal, PageHeader, SearchInput, Select, Tabs } from '../components/ui';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AXGateway, MCPServerItem, SkillItem } from '../types/api';

const CAP_TAB_KEY = 'apex_capabilities_tab';

export function CapabilitiesPage({ gateways, defaultGateway, initialTab, onTabChange, isAdmin, canManage, onNotify }: {
  gateways: AXGateway[]; defaultGateway: string; initialTab?: 'skills' | 'mcps'; onTabChange?: (tab: 'skills' | 'mcps') => void; isAdmin: boolean;
  canManage: boolean; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [tab, setTab] = useState<'skills' | 'mcps'>(() => initialTab || (localStorage.getItem(CAP_TAB_KEY) === 'mcps' ? 'mcps' : 'skills'));
  const [skills, setSkills] = useState<SkillItem[]>([]), [mcps, setMcps] = useState<MCPServerItem[]>([]);
  const [loading, setLoading] = useState(false), [search, setSearch] = useState(''), [discoveringID, setDiscoveringID] = useState<string | null>(null);
  const initSkill = () => ({
    id: '', name: '', slug: '', desc: '', category: 'general',
    content: t(
      '---\nname: my-skill\ndescription: 简短描述该技能适用场景\n---\n\n在这里编写技能执行步骤与规范...\n',
      '---\nname: my-skill\ndescription: Brief description of when to use this skill\n---\n\nWrite skill instructions and guidelines here...\n',
    ),
    sourceType: 'local' as 'local' | 'skillhub' | 'git', externalID: '', sourceURL: '', bundleURL: '', version: '1.0.0', shared: true,
  });
  const initZip = () => ({ file: null as File | null, name: '', slug: '', category: 'general', version: '1.0.0', shared: true });
  const initMCP = () => ({ id: '', name: '', slug: '', desc: '', transport: 'http' as 'http' | 'sse' | 'stdio', endpoint: '', command: '', argsText: '', apiKey: '', authMode: 'bearer' as 'bearer' | 'x-api-key', gateway: gateways[0]?.metadata.name || defaultGateway, defaultAllowed: '', sourceType: 'local' as 'local' | 'skillhub', externalID: '', shared: true, enabled: true });
  const [skOpen, setSkOpen] = useState(false), [sk, setSk] = useState(initSkill), [skSaving, setSkSaving] = useState(false), [skAdv, setSkAdv] = useState(false), [skDirty, setSkDirty] = useState(false);
  const [zipOpen, setZipOpen] = useState(false), [zf, setZF] = useState(initZip), [zipUploading, setZipUploading] = useState(false), [zipAdv, setZipAdv] = useState(false);
  const [replaceZipUploading, setReplaceZipUploading] = useState(false);
  const zipInputRef = useRef<HTMLInputElement | null>(null), replaceZipRef = useRef<HTMLInputElement | null>(null);
  const [mcpOpen, setMcpOpen] = useState(false), [mf, setMF] = useState(initMCP), [mSaving, setMSaving] = useState(false), [mcpAdv, setMcpAdv] = useState(false), [mcpDirty, setMcpDirty] = useState(false);

  const closeSkillModal = async () => {
    if (skSaving) return;
    if (skDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭弹窗后，当前 Skill 编辑内容不会保存。', 'Your current Skill edits will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setSkDirty(false);
    setSkOpen(false);
  };

  const closeMCPModal = async () => {
    if (mSaving) return;
    if (mcpDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭弹窗后，当前连接器配置不会保存。', 'Your current connector edits will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setMcpDirty(false);
    setMcpOpen(false);
  };

  useEffect(() => { if (initialTab) setTab(initialTab); }, [initialTab]);
  useEffect(() => { localStorage.setItem(CAP_TAB_KEY, tab); onTabChange?.(tab); }, [tab, onTabChange]);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try { const [s, m] = await Promise.all([hubAPI.listSkills(), hubAPI.listMCPServers()]); setSkills(s.skills || []); setMcps(m.mcp_servers || []); }
    catch (err) { onNotify(t('加载能力库失败: {err}', 'Failed to load capabilities: {err}', { err: (err as Error).message }), 'err'); } finally { setLoading(false); }
  }, [onNotify, t]);
  useEffect(() => { void loadAll(); }, [loadAll]);

  const handleSaveSkill = async () => {
    if (!sk.name.trim() || !sk.content.trim()) return onNotify(t('请填写 Skill 名称和正文内容', 'Please enter a Skill name and content'), 'err');
    setSkSaving(true);
    try {
      await hubAPI.upsertSkill({ id: sk.id || undefined, name: sk.name.trim(), slug: sk.slug.trim() || undefined, description: sk.desc.trim(), category: sk.category.trim() || 'general', content: sk.content, source_type: sk.sourceType, external_id: sk.externalID.trim(), source_url: sk.sourceURL.trim(), bundle_url: sk.bundleURL.trim() || undefined, version: sk.version.trim() || '1.0.0', is_shared: sk.shared });
      setSkOpen(false); onNotify(t('Skill「{name}」已保存', 'Skill "{name}" saved', { name: sk.name.trim() }), 'ok'); void loadAll();
    } catch (err) { onNotify(t('保存 Skill 失败: {err}', 'Failed to save Skill: {err}', { err: (err as Error).message }), 'err'); } finally { setSkSaving(false); }
  };

  const handleUploadSkillZip = async () => {
    if (!zf.file) return onNotify(t('请先选择一个 .zip 压缩包', 'Please select a .zip archive first'), 'err');
    setZipUploading(true);
    try {
      const res = await hubAPI.uploadSkillZip(zf.file, { name: zf.name.trim() || undefined, slug: zf.slug.trim() || undefined, category: zf.category.trim() || undefined, version: zf.version.trim() || undefined, is_shared: zf.shared });
      const totalFiles = Object.values(res.file_counts || {}).reduce((a, b) => a + b, 0);
      setZipOpen(false); setZF(initZip());
      onNotify(
        res.skills.length === 1
          ? t('已上传并导入 Skill「{name}」，共 {files} 个文件，可在创建或编辑 Agent 时勾选挂载', 'Imported Skill "{name}", {files} files, ready to mount on any Agent', { name: res.skills[0].name, files: totalFiles })
          : t('已批量导入 {count} 个 Skill，共 {files} 个文件', 'Batch imported {count} Skills, {files} files total', { count: res.skills.length, files: totalFiles }),
        'ok',
      );
      void loadAll();
    } catch (err) { onNotify(t('上传 Skill ZIP 失败: {err}', 'Skill ZIP upload failed: {err}', { err: (err as Error).message }), 'err'); } finally { setZipUploading(false); }
  };

  const handleReplaceEditZip = async (file: File | null) => {
    if (!file || !sk.id) return;
    setReplaceZipUploading(true);
    try {
      const res = await hubAPI.uploadSkillZip(file, { id: sk.id, name: sk.name.trim() || undefined, slug: sk.slug.trim() || undefined, description: sk.desc.trim() || undefined, category: sk.category.trim() || undefined, version: sk.version.trim() || undefined, is_shared: sk.shared });
      const updated = res.skills[0];
      if (updated) {
        setSk((p) => ({ ...p, name: updated.name, slug: updated.slug, desc: updated.description || p.desc, content: updated.content, bundleURL: updated.bundle_url || '' }));
        onNotify(t('已替换为新 ZIP 包，共 {files} 个文件', 'Replaced with new ZIP bundle, {files} files', { files: res.file_counts?.[updated.id] || 1 }), 'ok');
        void loadAll();
      }
    } catch (err) { onNotify(t('替换 ZIP 失败: {err}', 'Replace ZIP failed: {err}', { err: (err as Error).message }), 'err'); } finally { setReplaceZipUploading(false); }
  };

  const handleSaveMCP = async () => {
    if (!mf.name.trim()) return onNotify(t('请填写连接器名称', 'Please enter a connector name'), 'err');
    setMSaving(true);
    try {
      const saved = await hubAPI.upsertMCPServer({ id: mf.id || undefined, name: mf.name.trim(), slug: mf.slug.trim() || undefined, description: mf.desc.trim(), transport: mf.transport, endpoint: mf.transport !== 'stdio' ? mf.endpoint.trim() : '', command: mf.transport === 'stdio' ? mf.command.trim() : '', args: mf.transport === 'stdio' ? mf.argsText.split('\n').map((x) => x.trim()).filter(Boolean) : [], api_key: mf.apiKey.trim(), auth_header_mode: mf.authMode, gateway_name: mf.gateway, default_allowed_tools: mf.defaultAllowed.split(/[,，\n]/).map((x) => x.trim()).filter(Boolean), source_type: mf.sourceType, external_id: mf.externalID.trim(), is_shared: mf.shared, enabled: mf.enabled });
      setMcpOpen(false); onNotify(t('连接器「{name}」已保存', 'Connector "{name}" saved', { name: saved.name }), 'ok'); void loadAll();
    } catch (err) { onNotify(t('保存连接器失败: {err}', 'Failed to save connector: {err}', { err: (err as Error).message }), 'err'); } finally { setMSaving(false); }
  };

  const handleDiscover = async (m: MCPServerItem) => {
    setDiscoveringID(m.id);
    try { const r = await hubAPI.discoverMCPTools(m.id); onNotify(t('已从「{name}」探测到 {count} 个工具', 'Discovered {count} tools from "{name}"', { name: m.name, count: r.tools.length }), 'ok'); void loadAll(); }
    catch (err) { onNotify(t('探测工具失败: {err}', 'Failed to discover tools: {err}', { err: (err as Error).message }), 'err'); } finally { setDiscoveringID(null); }
  };

  const confirmDel = async (title: string, target: string, description: string, fn: () => Promise<unknown>, okMsg: string) => {
    if (!(await confirm({ title, target, description }))) return;
    try { await fn(); onNotify(okMsg, 'ok'); void loadAll(); } catch (err) { onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  };

  const q = search.trim().toLowerCase();
  const match = (x: { name: string; slug: string; description?: string }) => !q || `${x.name} ${x.slug} ${x.description || ''}`.toLowerCase().includes(q);
  const fSkills = skills.filter(match), fMCPs = mcps.filter(match);
  const isZeroEmpty = !loading && !q && (tab === 'skills' ? skills.length === 0 : mcps.length === 0);

  return (
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        title={t('连接器与技能', 'Connectors & Skills')}
        icon={<Wrench className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
        actions={(
          <>
            <Btn onClick={() => void loadAll()}><RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}</Btn>
            {canManage && !isZeroEmpty && tab === 'skills' && <Btn variant="soft" onClick={() => { setZF(initZip()); setZipAdv(false); setZipOpen(true); }}><Upload className="h-3.5 w-3.5" />{t('上传 Skill ZIP', 'Upload Skill ZIP')}</Btn>}
            {canManage && !isZeroEmpty && <Btn variant="primary" onClick={() => { if (tab === 'skills') { setSk(initSkill()); setSkAdv(false); setSkDirty(false); setSkOpen(true); } else { setMF(initMCP()); setMcpAdv(false); setMcpDirty(false); setMcpOpen(true); } }}><Plus className="h-3.5 w-3.5" />{tab === 'skills' ? t('新建 Skill', 'New Skill') : t('新建连接器', 'New Connector')}</Btn>}
          </>
        )}
        tabs={(
          <Tabs
            variant="underline"
            value={tab}
            onChange={setTab}
            items={[
              { id: 'skills', label: t('Skill 技能库', 'Skills'), badge: skills.length, icon: BookOpen },
              { id: 'mcps', label: t('连接器', 'Connectors'), badge: mcps.length, icon: Plug },
            ]}
          />
        )}
      />

      <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        <div className="mx-auto w-full max-w-[1440px]">
          <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
            <SearchInput value={search} onChange={setSearch} placeholder={tab === 'skills' ? t('搜索 Skill 名称、描述...', 'Search Skills by name or description...') : t('搜索连接器名称、工具...', 'Search Connectors by name or tool...')} className="w-72 max-w-full" />
            <span className="font-mono text-[12px] text-zinc-500 dark:text-zinc-400">
              {tab === 'skills'
                ? t('共 {n} 个 Skill', '{n} Skills', { n: fSkills.length })
                : t('共 {n} 个连接器', '{n} Connectors', { n: fMCPs.length })}
            </span>
          </div>

          {tab === 'skills' && (
            loading && !skills.length ? (
              <CardSkeletonGrid count={4} cols="md:grid-cols-2" />
            ) : !fSkills.length ? (
              <EmptyState
                icon={<BookOpen className="h-5 w-5" />}
                title={q ? t('未找到匹配的 Skill', 'No matching Skills') : t('暂无 Skill', 'No Skills yet')}
                desc={q
                  ? t('请尝试调整搜索关键词。', 'Try adjusting your search query.')
                  : t('创建 Markdown 技能或上传 ZIP 技能包，在智能体运行时按需挂载。', 'Create a Markdown skill or upload a ZIP bundle to mount onto agent runtimes.')}
                action={canManage && !q ? (
                  <>
                    <Btn variant="soft" onClick={() => { setZF(initZip()); setZipAdv(false); setZipOpen(true); }}><Upload className="h-3.5 w-3.5" />{t('上传 Skill ZIP', 'Upload Skill ZIP')}</Btn>
                    <Btn variant="primary" onClick={() => { setSk(initSkill()); setSkAdv(false); setSkDirty(false); setSkOpen(true); }}><Plus className="h-3.5 w-3.5" />{t('新建 Skill', 'New Skill')}</Btn>
                  </>
                ) : undefined}
              />
            ) : (
              <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
                {fSkills.map((s) => (
                  <div key={s.id} className="flex flex-col justify-between rounded-xl border border-zinc-200/85 bg-white p-4 transition-colors hover:border-indigo-300/80 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                    <div>
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <h3 className="truncate text-[14px] font-semibold text-zinc-950 dark:text-zinc-50">{s.name}</h3>
                          <code className="mt-0.5 block truncate font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{s.slug} · v{s.version || '1.0.0'}</code>
                        </div>
                        {canManage && (
                          <div className="flex shrink-0 gap-1">
                            <Btn variant="ghost" size="icon" aria-label={t('编辑 Skill {name}', 'Edit Skill {name}', { name: s.name })} title={t('编辑', 'Edit')} onClick={() => { setSk({ id: s.id, name: s.name, slug: s.slug, desc: s.description || '', category: s.category || 'general', content: s.content, sourceType: (s.source_type as 'local' | 'skillhub' | 'git') || 'local', externalID: s.external_id || '', sourceURL: s.source_url || '', bundleURL: s.bundle_url || '', version: s.version || '1.0.0', shared: Boolean(s.is_shared) }); setSkAdv(false); setSkDirty(false); setSkOpen(true); }}><Pencil className="h-3.5 w-3.5" /></Btn>
                            <Btn variant="ghost" size="icon" aria-label={t('删除 Skill {name}', 'Delete Skill {name}', { name: s.name })} title={t('删除', 'Delete')} className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" onClick={() => void confirmDel(t('删除 Skill', 'Delete Skill'), s.name, t('确认从能力库删除该 Skill？相关配置将在下次刷新时解除对该 Skill 的绑定。', 'Delete this Skill from Capabilities? Related configs will unbind it on next refresh.'), () => hubAPI.deleteSkill(s.id), t('已删除 Skill「{name}」', 'Deleted Skill "{name}"', { name: s.name }))}><Trash2 className="h-3.5 w-3.5" /></Btn>
                          </div>
                        )}
                      </div>
                      <p className="mt-2 line-clamp-2 text-[12.5px] leading-relaxed text-zinc-600 dark:text-zinc-400">{s.description || s.content.slice(0, 140)}</p>
                    </div>
                    <div className="mt-3.5 flex flex-wrap items-center justify-between gap-2 border-t border-zinc-100 pt-2.5 dark:border-zinc-800/80">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone="indigo">{s.source_type === 'skillhub' ? 'SkillHub' : s.source_type === 'git' ? 'Git' : t('本地', 'Local')}</Badge>
                        {s.bundle_url && <Badge tone="violet"><FileArchive className="h-2.5 w-2.5" />{t('ZIP 包', 'ZIP')}</Badge>}
                        {s.is_shared && <Badge tone="emerald">{t('共享', 'Shared')}</Badge>}
                        <Badge>{s.category || 'general'}</Badge>
                      </div>
                      <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{s.owner_username || t('平台', 'Platform')}</span>
                    </div>
                  </div>
                ))}
              </div>
            )
          )}

          {tab === 'mcps' && (
            loading && !mcps.length ? (
              <CardSkeletonGrid count={4} cols="xl:grid-cols-2" />
            ) : !fMCPs.length ? (
              <EmptyState
                icon={<Plug className="h-5 w-5" />}
                title={q ? t('未找到匹配的连接器', 'No matching Connectors') : t('暂无连接器', 'No Connectors yet')}
                desc={q
                  ? t('请尝试调整搜索关键词。', 'Try adjusting your search query.')
                  : t('接入 HTTP、SSE 或 Stdio 连接器，并探测可用工具列表。', 'Connect HTTP, SSE, or Stdio connectors and discover available tools.')}
                action={canManage && !q ? (
                  <Btn variant="primary" onClick={() => { setMF(initMCP()); setMcpAdv(false); setMcpDirty(false); setMcpOpen(true); }}><Plus className="h-3.5 w-3.5" />{t('新建连接器', 'New Connector')}</Btn>
                ) : undefined}
              />
            ) : (
              <div className="grid grid-cols-1 gap-3.5 xl:grid-cols-2">
                {fMCPs.map((m) => (
                  <div key={m.id} className="flex flex-col justify-between rounded-xl border border-zinc-200/85 bg-white p-4 transition-colors hover:border-indigo-300/80 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                    <div>
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <h3 className="text-[14px] font-semibold text-zinc-950 dark:text-zinc-50">{m.name}</h3>
                            <Badge tone="indigo" mono className="uppercase">{m.transport}</Badge>
                            {m.has_secret && <Badge tone="emerald"><KeyRound className="h-2.5 w-2.5" /> {t('密钥已托管', 'Secret Managed')}</Badge>}
                            {!m.enabled && <Badge tone="amber">{t('已停用', 'Disabled')}</Badge>}
                          </div>
                          <div className="truncate font-mono text-[11.5px] text-zinc-500 dark:text-zinc-400" title={m.transport === 'stdio' ? `${m.command} ${(m.args || []).join(' ')}` : m.endpoint}>
                            {m.slug} · {m.transport === 'stdio' ? `${m.command} ${(m.args || []).join(' ')}` : m.endpoint}
                          </div>
                        </div>
                        {canManage && (
                          <div className="flex shrink-0 items-center gap-1">
                            {m.transport !== 'stdio' && <Btn variant="soft" size="xs" disabled={discoveringID === m.id} onClick={() => void handleDiscover(m)}>{discoveringID === m.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Radar className="h-3.5 w-3.5" />}{t('探测', 'Discover')}</Btn>}
                            <Btn variant="ghost" size="icon" aria-label={t('编辑连接器 {name}', 'Edit connector {name}', { name: m.name })} title={t('编辑', 'Edit')} onClick={() => { setMF({ id: m.id, name: m.name, slug: m.slug, desc: m.description || '', transport: (m.transport as 'http' | 'sse' | 'stdio') || 'http', endpoint: m.endpoint || '', command: m.command || '', argsText: (m.args || []).join('\n'), apiKey: '', authMode: m.auth_header_name?.toLowerCase() === 'x-api-key' ? 'x-api-key' : 'bearer', gateway: m.gateway_name || defaultGateway, defaultAllowed: (m.default_allowed_tools || []).join(', '), sourceType: (m.source_type as 'local' | 'skillhub') || 'local', externalID: m.external_id || '', shared: Boolean(m.is_shared), enabled: m.enabled }); setMcpAdv(false); setMcpDirty(false); setMcpOpen(true); }}><Pencil className="h-3.5 w-3.5" /></Btn>
                            <Btn variant="ghost" size="icon" aria-label={t('删除连接器 {name}', 'Delete connector {name}', { name: m.name })} title={t('删除', 'Delete')} className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" onClick={() => void confirmDel(t('删除连接器', 'Delete Connector'), m.name, t('确认移除该连接器？', 'Remove this connector?'), () => hubAPI.deleteMCPServer(m.id), t('已删除连接器「{name}」', 'Deleted connector "{name}"', { name: m.name }))}><Trash2 className="h-3.5 w-3.5" /></Btn>
                          </div>
                        )}
                      </div>
                      {m.description && <p className="mt-2 line-clamp-2 text-[12.5px] leading-relaxed text-zinc-600 dark:text-zinc-400">{m.description}</p>}
                    </div>
                    <div className="mt-3.5 border-t border-zinc-100 pt-2.5 dark:border-zinc-800/80">
                      {m.cached_tools?.length ? (
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="inline-flex items-center gap-1 text-[11px] font-medium text-zinc-500 dark:text-zinc-400"><Wrench className="h-3 w-3" /> {t('{count} 个工具', '{count} tools', { count: m.cached_tools.length })}</span>
                          {m.cached_tools.slice(0, 8).map((tl) => { const restricted = (m.default_allowed_tools || []).length > 0 && !(m.default_allowed_tools || []).includes(tl.name); return <Badge key={tl.name} mono title={tl.description || tl.name} tone={restricted ? 'slate' : 'emerald'} className={restricted ? 'line-through opacity-60' : ''}>{!restricted && <CheckCircle2 className="h-2.5 w-2.5" />}{tl.name}</Badge>; })}
                          {m.cached_tools.length > 8 && <Badge tone="slate" mono>+{m.cached_tools.length - 8}</Badge>}
                        </div>
                      ) : <div className="text-[11.5px] text-zinc-500 dark:text-zinc-400">{m.transport !== 'stdio' ? t('尚未探测工具列表，点击「探测」查看可用工具', 'Tools not discovered yet. Click "Discover" to inspect available tools.') : t('Stdio 连接器可在编辑中配置默认允许工具白名单', 'Configure default allowed tools whitelist in Edit for Stdio connectors')}</div>}
                    </div>
                  </div>
                ))}
              </div>
            )
          )}
        </div>
      </div>

      <Modal open={skOpen} size="2xl" title={sk.id ? t('编辑 Skill', 'Edit Skill') : t('新建 Skill', 'New Skill')} onClose={() => void closeSkillModal()} footer={<><Btn onClick={() => void closeSkillModal()}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={skSaving} onClick={() => void handleSaveSkill()}>{skSaving ? t('保存中...', 'Saving...') : t('保存 Skill', 'Save Skill')}</Btn></>}>
        <div className="space-y-3 text-xs">
          <Field label={t('名称 *', 'Name *')}><input value={sk.name} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, name: e.target.value })); }} placeholder={t('例如：周报自动生成', 'e.g. Weekly Report Generator')} className={CLS.input} /></Field>
          <Field label={t('简介', 'Description')}><input value={sk.desc} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, desc: e.target.value })); }} placeholder={t('一句话介绍该技能的用途', 'One-line summary of what this skill does')} className={CLS.input} /></Field>
          <Field label={t('SKILL.md 正文 *', 'SKILL.md Content *')}><textarea rows={10} value={sk.content} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, content: e.target.value })); }} className={`${CLS.textarea} font-mono`} /></Field>
          {sk.id && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-zinc-200/85 bg-[#F7F8FB] px-3 py-2 dark:border-zinc-800 dark:bg-[#12151E]">
              <div className="flex items-center gap-2 text-[11.5px] text-zinc-600 dark:text-zinc-300">
                <FileArchive className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                <span>{sk.bundleURL ? t('已挂载完整 Skill ZIP 文件包', 'Complete Skill ZIP bundle attached') : t('当前为纯文本 SKILL.md，可上传 .zip 包附加脚本与资源文件', 'Text-only SKILL.md; upload a .zip bundle to attach scripts and assets')}</span>
              </div>
              <input ref={replaceZipRef} type="file" accept=".zip,application/zip" className="hidden" onChange={(e) => { void handleReplaceEditZip(e.target.files?.[0] ?? null); e.target.value = ''; }} />
              <Btn size="xs" variant="soft" disabled={replaceZipUploading} onClick={() => replaceZipRef.current?.click()}>
                {replaceZipUploading ? <Loader2 className="h-3 w-3 animate-spin" /> : <Upload className="h-3 w-3" />}
                {sk.bundleURL ? t('替换 ZIP 包', 'Replace ZIP') : t('附加 ZIP 包', 'Attach ZIP')}
              </Btn>
            </div>
          )}
          <Checkbox checked={sk.shared} onChange={(shared) => { setSkDirty(true); setSk((p) => ({ ...p, shared })); }} label={isAdmin ? t('平台或租户共享', 'Platform / tenant shared') : t('租户内共享', 'Share within tenant')} />
          <AdvancedSection open={skAdv} onToggle={() => setSkAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('目录标识', 'Slug')}><input value={sk.slug} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, slug: e.target.value })); }} placeholder={t('留空自动生成', 'Auto-generated if blank')} className={`${CLS.input} font-mono`} /></Field>
              <Field label={t('分类', 'Category')}><input value={sk.category} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, category: e.target.value })); }} placeholder="ops / coding / office" className={CLS.input} /></Field>
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('来源', 'Source')}>
                <Select
                  value={sk.sourceType}
                  onChange={(sourceType) => { setSkDirty(true); setSk((p) => ({ ...p, sourceType })); }}
                  searchable={false}
                  options={[
                    { value: 'local', label: t('站内自建', 'Built in Hub') },
                    { value: 'skillhub', label: t('内部 SkillHub', 'Internal SkillHub') },
                    { value: 'git', label: t('Git 仓库', 'Git Repository') },
                  ]}
                />
              </Field>
              <Field label={t('版本号', 'Version')}><input value={sk.version} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, version: e.target.value })); }} className={`${CLS.input} font-mono`} /></Field>
            </div>
            {sk.sourceType !== 'local' && (
              <div className="grid grid-cols-2 gap-3 rounded-lg border border-violet-200/75 bg-violet-50/40 p-3 dark:border-violet-500/25 dark:bg-violet-500/8">
                <Field label="SkillHub ID"><input value={sk.externalID} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, externalID: e.target.value })); }} placeholder={t('例如：sre/loki-triage', 'e.g. sre/loki-triage')} className={`${CLS.input} font-mono`} /></Field>
                <Field label={t('来源地址', 'Source URL')}><input value={sk.sourceURL} onChange={(e) => { setSkDirty(true); setSk((p) => ({ ...p, sourceURL: e.target.value })); }} placeholder="https://skillhub.internal/..." className={`${CLS.input} font-mono`} /></Field>
              </div>
            )}
          </AdvancedSection>
        </div>
      </Modal>

      <Modal open={zipOpen} size="lg" title={t('上传 Skill 压缩包', 'Upload Skill Archive')} onClose={() => { if (!zipUploading) setZipOpen(false); }} footer={<><Btn disabled={zipUploading} onClick={() => setZipOpen(false)}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={zipUploading || !zf.file} onClick={() => void handleUploadSkillZip()}>{zipUploading ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> {t('上传解析中...', 'Uploading...')}</> : <><Upload className="h-3.5 w-3.5" /> {t('上传并导入', 'Upload & Import')}</>}</Btn></>}>
        <div className="space-y-3 text-xs">
          <input ref={zipInputRef} type="file" accept=".zip,application/zip" className="hidden" onChange={(e) => { const file = e.target.files?.[0] ?? null; if (file) setZF((p) => ({ ...p, file })); e.target.value = ''; }} />
          <button
            type="button"
            onClick={() => zipInputRef.current?.click()}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => { e.preventDefault(); const file = e.dataTransfer.files?.[0]; if (file) setZF((p) => ({ ...p, file })); }}
            className="flex w-full cursor-pointer flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed border-zinc-300 bg-[#F7F8FB] px-4 py-7 text-center transition hover:border-indigo-400 hover:bg-indigo-50/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/45 dark:border-zinc-700 dark:bg-[#12151E] dark:hover:border-indigo-500/60"
          >
            <FileArchive className="h-7 w-7 text-indigo-600 dark:text-indigo-400" />
            {zf.file ? (
              <div>
                <div className="font-mono text-xs font-semibold text-zinc-900 dark:text-zinc-100">{zf.file.name}</div>
                <div className="mt-0.5 text-[11px] text-zinc-600 dark:text-zinc-400">{(zf.file.size / 1024).toFixed(1)} KiB · {t('点击可重新选择', 'Click to choose another file')}</div>
              </div>
            ) : (
              <div>
                <div className="font-medium text-zinc-800 dark:text-zinc-200">{t('点击或拖拽 .zip 文件到此处上传，最大 50 MiB', 'Click or drop a .zip file here, up to 50 MiB')}</div>
                <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">{t('支持单个 Skill 或多 Skill 合集压缩包，挂载到 Agent 后自动解压到技能目录。', 'Supports single Skill or multi-Skill ZIP packs and extracts them into the environment skills directory.')}</div>
              </div>
            )}
          </button>
          <Checkbox checked={zf.shared} onChange={(shared) => setZF((p) => ({ ...p, shared }))} label={isAdmin ? t('平台或租户共享', 'Platform / tenant shared') : t('租户内共享', 'Share within tenant')} />
          <AdvancedSection open={zipAdv} onToggle={() => setZipAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
            <div className="grid grid-cols-2 gap-3">
              <Field label={t('覆盖名称', 'Override Name')}><input value={zf.name} onChange={(e) => setZF((p) => ({ ...p, name: e.target.value }))} placeholder={t('留空自动提取', 'Auto from SKILL.md')} className={CLS.input} /></Field>
              <Field label={t('覆盖标识', 'Override Slug')}><input value={zf.slug} onChange={(e) => setZF((p) => ({ ...p, slug: e.target.value }))} placeholder={t('留空自动生成', 'Auto-generated')} className={`${CLS.input} font-mono`} /></Field>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <Field label={t('分类', 'Category')}><input value={zf.category} onChange={(e) => setZF((p) => ({ ...p, category: e.target.value }))} placeholder="general / coding / ops" className={CLS.input} /></Field>
              <Field label={t('版本号', 'Version')}><input value={zf.version} onChange={(e) => setZF((p) => ({ ...p, version: e.target.value }))} className={`${CLS.input} font-mono`} /></Field>
            </div>
          </AdvancedSection>
        </div>
      </Modal>

      <Modal open={mcpOpen} size="2xl" title={mf.id ? t('编辑连接器', 'Edit Connector') : t('新建连接器', 'New Connector')} onClose={() => void closeMCPModal()} footer={<><Btn onClick={() => void closeMCPModal()}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={mSaving} onClick={() => void handleSaveMCP()}>{mSaving ? t('保存中...', 'Saving...') : t('保存连接器', 'Save Connector')}</Btn></>}>
        <div className="space-y-3 text-xs">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label={t('名称 *', 'Name *')}><input value={mf.name} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, name: e.target.value })); }} placeholder={t('例如：Loki 日志查询', 'e.g. Loki Log Query')} className={CLS.input} /></Field>
            <Field label={t('传输协议', 'Transport')}>
              <Select
                value={mf.transport}
                onChange={(transport) => { setMcpDirty(true); setMF((p) => ({ ...p, transport })); }}
                searchable={false}
                options={[
                  { value: 'http', label: 'Streamable HTTP' },
                  { value: 'sse', label: 'SSE' },
                  { value: 'stdio', label: t('Stdio 本地命令', 'Stdio Local Command') },
                ]}
              />
            </Field>
          </div>
          {mf.transport !== 'stdio' ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('连接器地址 *', 'Connector Endpoint URL *')}><input value={mf.endpoint} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, endpoint: e.target.value })); }} placeholder="https://mcp.internal.example.com/mcp" className={`${CLS.input} font-mono`} /></Field>
              <Field label="API Token / Secret"><input type="password" value={mf.apiKey} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, apiKey: e.target.value })); }} placeholder={mf.id ? t('留空沿用已有密钥', 'Leave blank to keep existing key') : t('可选，留空表示无需鉴权', 'Optional, leave blank if unauthenticated')} className={`${CLS.input} font-mono`} /></Field>
            </div>
          ) : (
            <div className="grid grid-cols-2 gap-3">
              <Field label={t('启动命令 *', 'Command *')}><input value={mf.command} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, command: e.target.value })); }} placeholder={t('例如：npx', 'e.g. npx')} className={`${CLS.input} font-mono`} /></Field>
              <Field label={t('启动参数', 'Arguments')}><textarea rows={2} value={mf.argsText} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, argsText: e.target.value })); }} placeholder={'-y\n@modelcontextprotocol/server-memory'} className={`${CLS.textarea} font-mono`} /></Field>
            </div>
          )}
          <Field label={t('简介', 'Description')}><input value={mf.desc} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, desc: e.target.value })); }} placeholder={t('介绍该连接器提供的业务能力', 'Describe the capabilities this connector provides')} className={CLS.input} /></Field>
          <div className="flex items-center gap-5 pt-1">
            <Checkbox checked={mf.shared} onChange={(shared) => { setMcpDirty(true); setMF((p) => ({ ...p, shared })); }} label={t('允许租户内共享', 'Share within tenant')} />
            <Checkbox checked={mf.enabled} onChange={(enabled) => { setMcpDirty(true); setMF((p) => ({ ...p, enabled })); }} label={t('启用服务', 'Enabled')} />
          </div>
          <AdvancedSection open={mcpAdv} onToggle={() => setMcpAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Field label={t('服务标识', 'Slug')}><input value={mf.slug} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, slug: e.target.value })); }} placeholder={t('留空自动生成', 'Auto-generated')} className={`${CLS.input} font-mono`} /></Field>
              {mf.transport !== 'stdio' && (
                <Field label={t('鉴权头模式', 'Auth Header Mode')}>
                  <Select
                    value={mf.authMode}
                    onChange={(authMode) => { setMcpDirty(true); setMF((p) => ({ ...p, authMode })); }}
                    searchable={false}
                    options={[
                      { value: 'bearer', label: 'Authorization: Bearer' },
                      { value: 'x-api-key', label: 'x-api-key' },
                    ]}
                  />
                </Field>
              )}
              <Field label={t('关联网关', 'Gateway')}><GatewaySelect value={mf.gateway} onChange={(gateway) => { setMcpDirty(true); setMF((p) => ({ ...p, gateway })); }} gateways={gateways} fallback={defaultGateway} className="font-mono" /></Field>
            </div>
            <Field label={t('默认允许工具白名单', 'Default Allowed Tools')} extra={<span className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('多个用逗号分隔，留空允许全部', 'Comma-separated; leave blank to allow all')}</span>}><input value={mf.defaultAllowed} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, defaultAllowed: e.target.value })); }} placeholder={t('例如：loki_query, loki_labels', 'e.g. loki_query, loki_labels')} className={`${CLS.input} font-mono`} /></Field>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field label={t('来源', 'Source')}>
                <Select
                  value={mf.sourceType}
                  onChange={(sourceType) => { setMcpDirty(true); setMF((p) => ({ ...p, sourceType })); }}
                  searchable={false}
                  options={[
                    { value: 'local', label: t('站内自建', 'Built in Hub') },
                    { value: 'skillhub', label: t('内部 SkillHub', 'Internal SkillHub') },
                  ]}
                />
              </Field>
              {mf.sourceType === 'skillhub' && <Field label="SkillHub ID"><input value={mf.externalID} onChange={(e) => { setMcpDirty(true); setMF((p) => ({ ...p, externalID: e.target.value })); }} placeholder={t('例如：mcp/loki-readonly', 'e.g. mcp/loki-readonly')} className={`${CLS.input} font-mono`} /></Field>}
            </div>
          </AdvancedSection>
        </div>
      </Modal>
    </div>
  );
}
