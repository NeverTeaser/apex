import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Brain, Clock, Eye, FileText, Globe, History, Loader2, Pencil, Plus,
  RefreshCw, RotateCcw, Sparkles, Trash2, Upload,
} from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DreamModal } from '../components/DreamModal';
import { MarkdownView } from '../components/MarkdownView';
import { AdvancedSection, Badge, Btn, CardSkeletonGrid, CLS, EmptyState, Field, HelpTip, Modal, PageHeader, SearchInput, Select, Spinner, Tabs, type Tone } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatTime } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXTask, MemoryDreamJob, MemoryItem, MemoryVersion, ModelConfig } from '../types/api';

const INIT_FORM = {
  id: '', version: 0, name: '', slug: '', description: '', summary: '', content: '',
  category: 'general', injectMode: 'auto', changeNote: '', isShared: false,
};

export function MemoriesPage({ tasks = [], models, isAdmin, canManage, onNotify }: {
  tasks?: AXTask[];
  models: ModelConfig[];
  isAdmin: boolean;
  canManage: boolean;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const fileInputRef = useRef<HTMLInputElement>(null);

  const [tab, setTab] = useState<'docs' | 'jobs'>('docs');
  const [memories, setMemories] = useState<MemoryItem[]>([]);
  const [jobs, setJobs] = useState<MemoryDreamJob[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [catFilter, setCatFilter] = useState('all');
  const [uploading, setUploading] = useState(false);
  const [dragActive, setDragActive] = useState(false);

  // Create / Edit modal
  const [editOpen, setEditOpen] = useState(false);
  const [editDirty, setEditDirty] = useState(false);
  const [editTab, setEditTab] = useState<'write' | 'preview'>('write');
  const [showAdv, setShowAdv] = useState(false);
  const [f, setF] = useState(INIT_FORM);
  const [saving, setSaving] = useState(false);

  // Preview & Versions modal
  const [previewMem, setPreviewMem] = useState<MemoryItem | null>(null);
  const [versionsMem, setVersionsMem] = useState<MemoryItem | null>(null);
  const [versions, setVersions] = useState<MemoryVersion[]>([]);
  const [loadingVersions, setLoadingVersions] = useState(false);

  // Dream modal
  const [dreamOpen, setDreamOpen] = useState(false);
  const [inspectJob, setInspectJob] = useState<MemoryDreamJob | null>(null);

  const patch = (p: Partial<typeof f>) => { setEditDirty(true); setF((prev) => ({ ...prev, ...p })); };

  const closeEditModal = async () => {
    if (saving) return;
    if (editDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭后当前记忆文档编辑内容不会保存。', 'Your current memory document edits will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setEditDirty(false);
    setEditOpen(false);
  };

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [mRes, jRes] = await Promise.all([
        hubAPI.listMemories(),
        hubAPI.listDreamJobs(30).catch(() => ({ jobs: [] })),
      ]);
      setMemories(mRes.memories || []);
      setJobs(jRes.jobs || []);
    } catch (err) {
      onNotify(t('加载记忆失败: {err}', 'Failed to load memories: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setLoading(false);
    }
  }, [onNotify, t]);

  useEffect(() => { void loadAll(); }, [loadAll]);

  // Auto-poll jobs list if any Dreaming job is pending or running.
  const hasActiveJobs = useMemo(() => jobs.some((j) => j.status === 'pending' || j.status === 'running'), [jobs]);
  useEffect(() => {
    if (!hasActiveJobs) return;
    const timer = window.setInterval(() => { void loadAll(); }, 2500);
    return () => window.clearInterval(timer);
  }, [hasActiveJobs, loadAll]);

  const catLabel = useCallback((c: string): [string, Tone] => {
    switch (String(c || '')) {
      case 'preferences': return [t('偏好约束', 'Preferences'), 'violet'];
      case 'project': return [t('项目规范', 'Project'), 'blue'];
      case 'sop': return [t('排障 SOP', 'SOP'), 'amber'];
      case 'uploaded': return [t('上传 MD', 'Uploaded'), 'emerald'];
      default: return [t('通用记忆', 'General'), 'slate'];
    }
  }, [t]);

  const injectLabel = useCallback((m: string) => {
    switch (String(m || '')) {
      case 'inline': return t('常驻注入', 'Inline');
      case 'on_demand': return t('按需读取', 'On-demand');
      default: return t('智能挂载', 'Auto');
    }
  }, [t]);

  const filteredMemories = useMemo(() => {
    const q = search.trim().toLowerCase();
    return memories.filter((m) => {
      if (catFilter !== 'all' && m.category !== catFilter) return false;
      if (!q) return true;
      return `${m.name} ${m.slug} ${m.description || ''} ${m.summary || ''} ${m.content}`.toLowerCase().includes(q);
    });
  }, [memories, search, catFilter]);

  const openEdit = (m?: MemoryItem) => {
    setF(m ? {
      id: m.id, version: m.version, name: m.name, slug: m.slug, description: m.description || '', summary: m.summary || '',
      content: m.content, category: m.category || 'general', injectMode: m.inject_mode || 'auto',
      changeNote: '', isShared: Boolean(m.is_shared),
    } : INIT_FORM);
    setEditTab('write');
    setShowAdv(false);
    setEditDirty(false);
    setEditOpen(true);
  };

  const handleSave = async (copy = false) => {
    if (!f.name.trim()) return onNotify(t('请填写记忆名称', 'Please enter a memory name'), 'err');
    if (!f.content.trim()) return onNotify(t('请填写 Markdown 内容', 'Please enter Markdown content'), 'err');
    setSaving(true);
    try {
      const saved = await hubAPI.upsertMemory({
        id: copy ? undefined : f.id || undefined,
        expected_version: f.id && !copy ? f.version : undefined,
        slug: f.slug.trim() || undefined,
        name: f.name.trim(),
        description: f.description.trim(),
        summary: f.summary.trim(),
        content: f.content.trim(),
        category: f.category,
        inject_mode: f.injectMode,
        change_note: f.changeNote.trim() || undefined,
        is_shared: !copy && isAdmin && f.isShared,
      });
      setEditOpen(false);
      onNotify(t('记忆「{name}」已保存 · v{v}', 'Memory "{name}" saved · v{v}', { name: saved.name, v: saved.version }), 'ok');
      void loadAll();
    } catch (err) {
      onNotify(t('保存失败: {err}', 'Save failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setSaving(false);
    }
  };

  const handleUploadFiles = async (files: FileList | null) => {
    if (!files?.length || uploading) return;
    setUploading(true);
    let okCnt = 0;
    try {
      for (const file of Array.from(files)) {
        if (!/\.(md|markdown|txt)$/i.test(file.name)) {
          onNotify(t('跳过不支持的文件：{name}，仅支持 .md、.markdown 或 .txt', 'Skipped unsupported file: {name}. Supported: .md, .markdown, .txt', { name: file.name }), 'err');
          continue;
        }
        await hubAPI.uploadMemoryFile(file, { category: 'uploaded', inject_mode: 'auto' });
        okCnt++;
      }
      if (okCnt > 0) {
        onNotify(t('成功上传 {n} 份 Markdown 记忆', 'Uploaded {n} Markdown memory file(s)', { n: okCnt }), 'ok');
        void loadAll();
      }
    } catch (err) {
      onNotify(t('上传失败: {err}', 'Upload failed: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = '';
    }
  };

  const handleDelete = async (m: MemoryItem) => {
    if (!(await confirm({
      title: t('删除记忆文档', 'Delete Memory'),
      target: m.name,
      description: t('删除后已挂载该记忆的会话在后续对话中将不再注入此文档。', 'Sessions referencing this memory will no longer receive it on subsequent turns.'),
      confirmText: t('确认删除', 'Delete'),
    }))) return;
    try {
      await hubAPI.deleteMemory(m.id);
      onNotify(t('已删除记忆「{name}」', 'Deleted memory "{name}"', { name: m.name }), 'ok');
      void loadAll();
    } catch (err) {
      onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const openVersions = async (m: MemoryItem) => {
    setVersionsMem(m);
    setVersions([]);
    setLoadingVersions(true);
    try {
      setVersions((await hubAPI.listMemoryVersions(m.id)).versions || []);
    } catch (err) {
      onNotify(t('加载版本历史失败: {err}', 'Failed to load versions: {err}', { err: (err as Error).message }), 'err');
    } finally {
      setLoadingVersions(false);
    }
  };

  const handleRollback = async (m: MemoryItem, ver: number) => {
    if (!(await confirm({
      title: t('回滚记忆版本', 'Rollback Memory'),
      target: `${m.name} → v${ver}`,
      description: t('将基于 v{v} 的内容生成新版本。', 'Creates a new version with the content from v{v}.', { v: ver }),
      confirmText: t('确认回滚', 'Rollback'),
    }))) return;
    try {
      const restored = await hubAPI.rollbackMemory(m.id, ver, m.version);
      onNotify(t('已回滚至 v{v}，当前版本 v{cur}', 'Rolled back to v{v}, current v{cur}', { v: ver, cur: restored.version }), 'ok');
      setVersionsMem(null);
      void loadAll();
    } catch (err) {
      onNotify(t('回滚失败: {err}', 'Rollback failed: {err}', { err: (err as Error).message }), 'err');
    }
  };

  const isZeroEmpty = !loading && !search && catFilter === 'all' && (tab === 'docs' ? memories.length === 0 : jobs.length === 0);

  return (
    <div
      className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]"
      onDragOver={(e) => { if (canManage) { e.preventDefault(); setDragActive(true); } }}
      onDragLeave={() => setDragActive(false)}
      onDrop={(e) => { e.preventDefault(); setDragActive(false); if (canManage) void handleUploadFiles(e.dataTransfer.files); }}
    >
      <PageHeader
        title={t('记忆', 'Memories')}
        icon={<Brain className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
        actions={(
          <>
            <Btn disabled={loading} onClick={() => void loadAll()}>
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} /> {t('刷新', 'Refresh')}
            </Btn>
            {canManage && !isZeroEmpty && (
              <>
                <input ref={fileInputRef} type="file" accept=".md,.markdown,.txt" multiple className="hidden" onChange={(e) => void handleUploadFiles(e.target.files)} />
                <Btn disabled={uploading} onClick={() => fileInputRef.current?.click()}>
                  {uploading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Upload className="h-3.5 w-3.5" />}
                  {t('上传 .md', 'Upload .md')}
                </Btn>
                <span className="inline-flex items-center gap-1">
                  <Btn onClick={() => { setInspectJob(null); setDreamOpen(true); }}>
                    <Sparkles className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" /> {t('记忆提炼', 'Dreaming')}
                  </Btn>
                  <HelpTip content={t('记忆提炼会分析所选历史会话，自动总结经验规范并沉淀为 Markdown 记忆文档。', 'Dreaming analyzes selected past sessions and distills reusable norms into Markdown memory docs.')} />
                </span>
                <Btn variant="primary" onClick={() => openEdit()}>
                  <Plus className="h-3.5 w-3.5" /> {t('新建记忆', 'New Memory')}
                </Btn>
              </>
            )}
            {canManage && isZeroEmpty && (
              <input ref={fileInputRef} type="file" accept=".md,.markdown,.txt" multiple className="hidden" onChange={(e) => void handleUploadFiles(e.target.files)} />
            )}
          </>
        )}
        tabs={(
          <Tabs
            variant="underline"
            value={tab}
            onChange={setTab}
            items={[
              { id: 'docs', label: t('记忆文档', 'Memory Docs'), badge: memories.length },
              { id: 'jobs', label: t('提炼任务记录', 'Dreaming Jobs'), badge: jobs.length || '' },
            ]}
          />
        )}
      />

      <div className="relative flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        {dragActive && (
          <div className="pointer-events-none fixed inset-4 z-50 flex items-center justify-center rounded-xl border-2 border-dashed border-indigo-400 bg-indigo-50/90 backdrop-blur-xs dark:border-indigo-500 dark:bg-[#12151E]/95">
            <div className="flex flex-col items-center gap-2 text-indigo-700 dark:text-indigo-300">
              <Upload className="h-8 w-8" />
              <span className="text-sm font-semibold">{t('松手即可上传 Markdown 记忆文件', 'Drop Markdown memory files to upload')}</span>
            </div>
          </div>
        )}

        <div className="mx-auto w-full max-w-[1440px]">
        {tab === 'docs' && (
          <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称、摘要或正文…', 'Search name, summary, or content...')} className="w-64 max-w-full" />
              <Select
                value={catFilter}
                onChange={setCatFilter}
                searchable={false}
                className="w-36"
                options={[
                  { value: 'all', label: t('全部分类', 'All Categories') },
                  { value: 'general', label: t('通用记忆', 'General') },
                  { value: 'preferences', label: t('偏好约束', 'Preferences') },
                  { value: 'project', label: t('项目规范', 'Project') },
                  { value: 'sop', label: t('排障 SOP', 'SOP') },
                  { value: 'uploaded', label: t('上传 MD', 'Uploaded') },
                ]}
              />
            </div>
            <span className="font-mono text-[12px] text-zinc-500 dark:text-zinc-400">
              {t('共 {n} 份记忆文档', '{n} memory docs', { n: filteredMemories.length })}
            </span>
          </div>
        )}

        {tab === 'docs' ? (
          loading && !memories.length ? (
            <CardSkeletonGrid count={4} cols="md:grid-cols-2" />
          ) : !filteredMemories.length ? (
            <EmptyState
              icon={<Brain className="h-5 w-5" />}
              title={search || catFilter !== 'all' ? t('未找到匹配的记忆文档', 'No matching memories') : t('还没有记忆文档', 'No memories yet')}
              desc={t('可直接拖入或上传本地 .md 文件，或从历史会话发起记忆提炼。', 'Drag & drop .md files here, upload manually, or run Dreaming on historical sessions.')}
              action={canManage ? (
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <Btn onClick={() => fileInputRef.current?.click()}><Upload className="h-3.5 w-3.5" /> {t('上传 .md', 'Upload .md')}</Btn>
                  <Btn onClick={() => { setInspectJob(null); setDreamOpen(true); }}><Sparkles className="h-3.5 w-3.5" /> {t('记忆提炼', 'Dreaming')}</Btn>
                  <Btn variant="primary" onClick={() => openEdit()}><Plus className="h-3.5 w-3.5" /> {t('新建记忆', 'New Memory')}</Btn>
                </div>
              ) : undefined}
            />
          ) : (
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
              {filteredMemories.map((m) => {
                const [cText, cTone] = catLabel(m.category);
                const editable = canManage && (isAdmin || !m.is_shared);
                return (
                  <div key={m.id} className="flex flex-col justify-between rounded-xl border border-zinc-200/85 bg-white p-4 transition-colors hover:border-indigo-300/80 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                    <div>
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <FileText className="h-3.5 w-3.5 shrink-0 text-indigo-600 dark:text-indigo-400" />
                            <h3 className="truncate text-[14px] font-semibold text-zinc-950 dark:text-zinc-50">{m.name}</h3>
                          </div>
                          <code className="mt-0.5 block truncate pl-5.5 font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{m.slug}.md · v{m.version}</code>
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          <Btn variant="ghost" size="icon" onClick={() => setPreviewMem(m)} title={t('预览', 'Preview')} aria-label={t('预览', 'Preview')}><Eye className="h-3.5 w-3.5" /></Btn>
                          <Btn variant="ghost" size="icon" onClick={() => void openVersions(m)} title={t('版本历史', 'Versions')} aria-label={t('版本历史', 'Versions')}><History className="h-3.5 w-3.5" /></Btn>
                          {editable && (
                            <>
                              <Btn variant="ghost" size="icon" onClick={() => openEdit(m)} title={t('编辑', 'Edit')} aria-label={t('编辑', 'Edit')}><Pencil className="h-3.5 w-3.5" /></Btn>
                              <Btn variant="ghost" size="icon" className="hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/15 dark:hover:text-red-400" onClick={() => void handleDelete(m)} title={t('删除', 'Delete')} aria-label={t('删除', 'Delete')}><Trash2 className="h-3.5 w-3.5" /></Btn>
                            </>
                          )}
                        </div>
                      </div>
                      <p className="mt-2 line-clamp-2 text-[12.5px] leading-relaxed text-zinc-600 dark:text-zinc-400">
                        {m.summary || m.description || m.content.slice(0, 140)}
                      </p>
                    </div>

                    <div className="mt-3.5 flex flex-wrap items-center justify-between gap-2 border-t border-zinc-100 pt-2.5 dark:border-zinc-800/80">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone={cTone}>{cText}</Badge>
                        <Badge>{injectLabel(m.inject_mode)}</Badge>
                        {m.end_user_id && <Badge tone="slate">{t('个人', 'Personal')}</Badge>}
                        {m.is_shared && <Badge tone="emerald"><Globe className="mr-0.5 inline h-2.5 w-2.5" /> {t('共享', 'Shared')}</Badge>}
                        {(m.source_sessions?.length || 0) > 0 && (
                          <Badge tone="indigo">{t('{n} 会话提炼', '{n} sessions', { n: m.source_sessions?.length || 0 })}</Badge>
                        )}
                      </div>
                      <span className="flex items-center gap-1 font-mono text-[11px] text-zinc-500 dark:text-zinc-400"><Clock className="h-3 w-3" /> {formatTime(m.updated_at)}</span>
                    </div>
                  </div>
                );
              })}
            </div>
          )
        ) : (
          !jobs.length ? (
            <EmptyState
              icon={<Sparkles className="h-5 w-5" />}
              title={t('暂无提炼任务记录', 'No Dreaming jobs yet')}
              desc={t('从历史对话中自动总结经验并沉淀为 Markdown 记忆文档。', 'Consolidate historical conversations into Markdown memory documents.')}
              action={canManage ? (
                <Btn variant="primary" onClick={() => { setInspectJob(null); setDreamOpen(true); }}><Sparkles className="h-3.5 w-3.5" /> {t('发起提炼', 'Start Dreaming')}</Btn>
              ) : undefined}
            />
          ) : (
            <div className="space-y-2.5">
              {jobs.map((j) => {
                const statusTone: Tone = j.status === 'completed' ? 'emerald' : j.status === 'failed' ? 'red' : 'indigo';
                const statusText = j.status === 'completed' ? t('已完成', 'Completed') : j.status === 'failed' ? t('失败', 'Failed') : j.status === 'running' ? t('提炼中…', 'Running...') : t('排队中', 'Pending');
                return (
                  <div key={j.id} className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-200/85 bg-white px-4 py-3.5 transition-colors hover:border-indigo-300/70 dark:border-zinc-800/90 dark:bg-[#151822] dark:hover:border-indigo-500/40">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge tone={statusTone}>
                          {(j.status === 'pending' || j.status === 'running') && <Loader2 className="mr-1 inline h-2.5 w-2.5 animate-spin" />}
                          {statusText}
                        </Badge>
                        <span className="text-[13px] font-semibold text-zinc-950 dark:text-zinc-50">{j.result_name || j.memory_name || j.id}</span>
                        <code className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{j.id}</code>
                        <span className="text-[11.5px] text-zinc-500 dark:text-zinc-400">{t('{n} 个会话', '{n} sessions', { n: j.sessions?.length || 0 })}</span>
                        {j.saved_memory_id && <Badge tone="emerald">{t('已入库', 'Saved')}</Badge>}
                      </div>
                      <div className="text-xs text-zinc-500 dark:text-zinc-400">
                        {j.error_message || j.result_summary || t('提交于 {time}', 'Submitted at {time}', { time: formatTime(j.created_at) })}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      {(j.input_tokens || j.output_tokens) ? (
                        <span className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{(j.input_tokens || 0) + (j.output_tokens || 0)} tok</span>
                      ) : null}
                      <Btn size="xs" variant={j.status === 'completed' && !j.saved_memory_id ? 'accent' : 'secondary'} onClick={() => { setInspectJob(j); setDreamOpen(true); }}>
                        {j.status === 'completed' && !j.saved_memory_id ? t('预览并保存', 'Preview & Save') : t('查看详情', 'Inspect')}
                      </Btn>
                    </div>
                  </div>
                );
              })}
            </div>
          )
        )}
        </div>
      </div>

      {/* Create / Edit Memory Modal */}
      <Modal
        open={editOpen}
        size="2xl"
        title={f.id ? t('编辑记忆文档', 'Edit Memory') : t('新建记忆文档', 'New Memory')}
        onClose={() => void closeEditModal()}
        footer={(
          <>
            <Btn disabled={saving} onClick={() => void closeEditModal()}>{t('取消', 'Cancel')}</Btn>
            {f.id && <Btn disabled={saving} onClick={() => void handleSave(true)}>{t('另存副本', 'Save a copy')}</Btn>}
            <Btn variant="primary" disabled={saving} onClick={() => void handleSave()}>
              {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
              {t('保存', 'Save')}
            </Btn>
          </>
        )}
      >
        <div className="space-y-3.5">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Field label={t('记忆名称', 'Name')} className="sm:col-span-2">
              <input value={f.name} onChange={(e) => patch({ name: e.target.value })} placeholder={t('例如：Go 后端工程规范', 'e.g. Go Backend Guidelines')} className={CLS.input} />
            </Field>
            <Field label={t('分类', 'Category')}>
              <Select
                value={f.category}
                onChange={(category) => patch({ category })}
                searchable={false}
                options={[
                  { value: 'general', label: t('通用记忆', 'General') },
                  { value: 'preferences', label: t('偏好约束', 'Preferences') },
                  { value: 'project', label: t('项目规范', 'Project') },
                  { value: 'sop', label: t('排障 SOP', 'SOP') },
                  { value: 'uploaded', label: t('上传 MD', 'Uploaded') },
                ]}
              />
            </Field>
          </div>
          <div>
            <div className="mb-1.5 flex items-center justify-between">
              <span className="text-[12.5px] font-medium text-zinc-700 dark:text-zinc-300">{t('Markdown 正文', 'Markdown Content')}</span>
              <Tabs value={editTab} onChange={setEditTab} items={[{ id: 'write', label: t('编辑', 'Write') }, { id: 'preview', label: t('预览', 'Preview') }]} />
            </div>
            {editTab === 'write' ? (
              <textarea rows={13} value={f.content} onChange={(e) => patch({ content: e.target.value })} placeholder="# Title&#10;&#10;- Key fact 1" className={`${CLS.textarea} font-mono text-xs`} />
            ) : (
              <div className="min-h-[260px] max-h-96 overflow-y-auto rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#12151E]">
                <MarkdownView content={f.content} />
              </div>
            )}
          </div>
          {isAdmin && (
            <label className="flex cursor-pointer items-center gap-2 text-xs text-zinc-700 dark:text-zinc-300">
              <input type="checkbox" checked={f.isShared} onChange={(e) => patch({ isShared: e.target.checked })} className={CLS.checkbox} />
              {t('全平台共享记忆', 'Share globally across all tenants')}
            </label>
          )}
          <AdvancedSection open={showAdv} onToggle={() => setShowAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Field label={t('文件标识', 'Filename Slug')}>
                <input value={f.slug} onChange={(e) => patch({ slug: e.target.value })} placeholder={t('留空自动生成', 'Auto-generated')} className={`${CLS.input} font-mono`} />
              </Field>
              <Field
                label={t('注入方式', 'Inject Mode')}
                extra={<HelpTip content={t('智能挂载：短文档内联、长文档按需读取；优先内联：每轮直接注入提示词；按需读取：仅在沙箱目录提供文件。', 'Auto: inline short docs, file-mount long ones; Prefer inline: always in prompt; On-demand: exposed as files only.')} />}
              >
                <Select
                  value={f.injectMode}
                  onChange={(injectMode) => patch({ injectMode })}
                  searchable={false}
                  options={[
                    { value: 'auto', label: t('智能挂载', 'Auto') },
                    { value: 'inline', label: t('优先内联', 'Prefer inline') },
                    { value: 'on_demand', label: t('按需读取', 'On-demand') },
                  ]}
                />
              </Field>
              <Field label={t('变更说明', 'Change Note')}>
                <input value={f.changeNote} onChange={(e) => patch({ changeNote: e.target.value })} placeholder={t('记录本次修改原因', 'Why this changed')} className={CLS.input} />
              </Field>
            </div>
            <Field label={t('摘要描述', 'Summary')}>
              <input value={f.summary} onChange={(e) => patch({ summary: e.target.value })} placeholder={t('留空自动提取首段', 'Auto-extracted if empty')} className={CLS.input} />
            </Field>
          </AdvancedSection>
        </div>
      </Modal>

      {/* Preview Modal */}
      <Modal
        open={Boolean(previewMem)}
        size="xl"
        title={previewMem ? `${previewMem.name} · ${previewMem.slug}.md · v${previewMem.version}` : ''}
        onClose={() => setPreviewMem(null)}
        footer={<Btn onClick={() => setPreviewMem(null)}>{t('关闭', 'Close')}</Btn>}
      >
        {previewMem && (
          <div className="space-y-3">
            {(previewMem.source_sessions?.length || 0) > 0 && (
              <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">
                <span>{t('来源会话：', 'Source sessions:')}</span>
                {previewMem.source_sessions?.map((s) => (
                  <Badge key={`${s.task_name}:${s.session_id}`} mono>{s.title || `${s.task_name}/${s.session_id}`}</Badge>
                ))}
              </div>
            )}
            <div className="max-h-[60vh] overflow-y-auto rounded-xl border border-zinc-200 bg-white p-4 dark:border-zinc-800 dark:bg-[#12151E]">
              <MarkdownView content={previewMem.content} />
            </div>
          </div>
        )}
      </Modal>

      {/* Versions & Rollback Modal */}
      <Modal
        open={Boolean(versionsMem)}
        size="xl"
        title={versionsMem ? t('版本历史 · {name}', 'Version History · {name}', { name: versionsMem.name }) : ''}
        onClose={() => setVersionsMem(null)}
        footer={<Btn onClick={() => setVersionsMem(null)}>{t('关闭', 'Close')}</Btn>}
      >
        {loadingVersions ? (
          <Spinner label={t('加载版本历史…', 'Loading versions...')} />
        ) : !versions.length ? (
          <p className="py-8 text-center text-xs text-zinc-500 dark:text-zinc-400">{t('暂无历史版本', 'No version history')}</p>
        ) : (
          <div className="max-h-[60vh] space-y-2.5 overflow-y-auto">
            {versions.map((v) => (
              <div key={v.version} className="rounded-xl border border-zinc-200/85 bg-[#F7F8FB] p-3 dark:border-zinc-800 dark:bg-[#12151E]">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Badge mono tone="indigo">v{v.version}</Badge>
                    <span className="text-xs font-medium text-zinc-900 dark:text-zinc-100">{v.change_note || t('更新', 'Update')}</span>
                    <span className="text-[11px] text-zinc-500 dark:text-zinc-400">{v.updated_by || '-'} · {formatTime(v.created_at)}</span>
                  </div>
                  {versionsMem && canManage && v.version !== versionsMem.version && (
                    <Btn size="xs" onClick={() => void handleRollback(versionsMem, v.version)}>
                      <RotateCcw className="h-3 w-3" /> {t('回滚到此版', 'Rollback')}
                    </Btn>
                  )}
                </div>
                <pre className="mt-2 max-h-40 overflow-y-auto rounded-lg border border-zinc-200/70 bg-white p-2.5 font-mono text-[11px] whitespace-pre-wrap text-zinc-700 dark:border-zinc-800 dark:bg-[#151822] dark:text-zinc-300">{v.content}</pre>
              </div>
            ))}
          </div>
        )}
      </Modal>

      {/* Dream Modal */}
      <DreamModal
        open={dreamOpen}
        tasks={tasks}
        models={models}
        memories={memories}
        initialJob={inspectJob}
        onClose={() => { setDreamOpen(false); setInspectJob(null); void loadAll(); }}
        onSaved={() => { void loadAll(); }}
        onNotify={onNotify}
      />
    </div>
  );
}
