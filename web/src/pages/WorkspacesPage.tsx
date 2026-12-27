import { useMemo, useRef, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { CheckCircle2, Eye, FolderGit2, FolderUp, GitBranch, Loader2, Pencil, Play, Plus, RefreshCw, Terminal, Trash2, Upload, X } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { AdvancedSection, Badge, Btn, Checkbox, CLS, EmptyState, Field, GatewaySelect, Modal, PageHeader, SearchInput, SectionCard, Select } from '../components/ui';
import { hubAPI } from '../lib/api';
import { formatBytes } from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { AXGateway, AXWorkspace, TemplateFile, WorkspaceGitRepo, WorkspaceMount, WorkspaceUploadBundle } from '../types/api';

const IGNORED = new Set(['.git', 'node_modules', '__pycache__', '.venv', 'venv', '.DS_Store']);
const EMPTY_GIT: WorkspaceGitRepo = { repo: '', dir: '', ref: '', depth: 1, username: '', token: '' };
const formatDest = (raw?: string) => { const s = (raw || '').trim(); return !s || s === '.' || s === '/workspace' || s === '/workspace/' ? '/workspace' : s.startsWith('/') ? s : `/workspace/${s.replace(/^\/+/, '')}`; };
type ProgressState = { status: 'running' | 'done' | 'error'; percent: number; stage: string; detail?: string; stepIndex: number; steps: string[]; elapsedSec: number; error?: string };

export function WorkspacesPage({ gateways, workspaces, defaultGateway = 'platform-ai-gw', embedded = false, onRefresh, onDeployWorkspace, onNotify }: {
  gateways: AXGateway[]; workspaces: AXWorkspace[]; defaultGateway?: string; isAdmin?: boolean; embedded?: boolean;
  onRefresh: () => void; onDeployWorkspace: (wsName: string) => void; onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [formOpen, setFormOpen] = useState(false), [wsDirty, setWsDirty] = useState(false), [wsAdv, setWsAdv] = useState(false), [search, setSearch] = useState(''), [inspectWS, setInspectWS] = useState<AXWorkspace | null>(null);
  const [staging, setStaging] = useState(false), [creating, setCreating] = useState(false), [progress, setProgress] = useState<ProgressState | null>(null);
  const fileRef = useRef<HTMLInputElement | null>(null), dirRef = useRef<HTMLInputElement | null>(null);

  const makeInit = () => ({
    editing: null as string | null, name: '', gw: gateways[0]?.metadata.name || defaultGateway,
    baseRunner: 'builtin-react' as 'builtin-react' | 'omp' | 'pi' | 'custom', image: '', cpu: '1', mem: '2Gi',
    gitRepos: [{ ...EMPTY_GIT }] as WorkspaceGitRepo[], setupScript: '', startupScript: '', mounts: [] as WorkspaceMount[], agentsMD: '', files: [] as TemplateFile[],
    bundles: [] as WorkspaceUploadBundle[], entries: [] as Array<{ file: File; relPath: string }>, targetDir: '', extractZip: true,
  });
  const [f, setF] = useState(makeInit);
  const patch = (p: Partial<typeof f> | ((prev: typeof f) => Partial<typeof f>)) => { setWsDirty(true); setF((prev) => ({ ...prev, ...(typeof p === 'function' ? p(prev) : p) })); };
  const updateGit = (i: number, p: Partial<WorkspaceGitRepo>) => patch((prev) => ({ gitRepos: prev.gitRepos.map((g, idx) => (idx === i ? { ...g, ...p } : g)) }));

  const closeFormModal = async () => {
    if (creating) return;
    if (wsDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭弹窗后，当前工作环境配置不会保存。', 'Your current environment configuration will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setWsDirty(false);
    setF(makeInit());
    setFormOpen(false);
  };

  const openEdit = (w: AXWorkspace) => {
    const img = w.spec?.profile?.image || '';
    const br = (['omp', 'pi', 'builtin-react'] as const).find((r) => w.base_runner === r) || (img.includes('ax-omp-runner') ? 'omp' : img.includes('ax-pi-runner') ? 'pi' : img.includes('ax-runner@sha256') ? 'builtin-react' : 'custom');
    const gits = w.user_git_repos?.length ? w.user_git_repos : (w.spec?.setup?.git ?? []);
    setF({
      editing: w.metadata.name, name: w.metadata.name, gw: w.spec?.setup?.gateway?.name || defaultGateway,
      baseRunner: br, image: br === 'custom' ? img : '', cpu: w.spec?.profile?.resources?.limits?.cpu || '1', mem: w.spec?.profile?.resources?.limits?.memory || '2Gi',
      gitRepos: gits.length ? gits.map((g) => ({ repo: g.repo || '', dir: g.dir || '', ref: g.ref || '', depth: g.depth || 1, username: g.username || '', token: '' })) : [{ ...EMPTY_GIT }],
      setupScript: (w.user_setup_commands ?? []).join('\n'), startupScript: w.startup_script || '', mounts: w.mounts ? w.mounts.map((m) => ({ ...m })) : [], agentsMD: w.agents_md || '',
      files: w.user_files ? w.user_files.map((x) => ({ path: x.path, content: x.content })) : [],
      bundles: w.upload_bundles ? [...w.upload_bundles] : [], entries: [], targetDir: '', extractZip: true,
    });
    setWsAdv(br !== 'builtin-react' || Boolean(w.startup_script) || Boolean(w.mounts?.length));
    setWsDirty(false); setProgress(null); setFormOpen(true);
  };

  const appendFiles = (list: FileList | null) => {
    if (!list?.length) return;
    const next: Array<{ file: File; relPath: string }> = [];
    let skipped = 0;
    for (const file of Array.from(list)) {
      const rel = ((file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name).replace(/^\/+/, '');
      if (rel.split('/').some((s) => IGNORED.has(s))) skipped++; else next.push({ file, relPath: rel });
    }
    patch((p) => { const m = new Map(p.entries.map((x) => [x.relPath, x])); next.forEach((x) => m.set(x.relPath, x)); return { entries: [...m.values()] }; });
    if (skipped > 0) onNotify(t('已添加 {added} 个文件，已跳过 {skipped} 个冗余文件', 'Added {added} files, skipped {skipped} ignored files', { added: next.length, skipped }), 'ok');
  };

  const stageBatch = async () => {
    if (!f.entries.length) return;
    setStaging(true);
    try {
      const up = await hubAPI.uploadWorkspaceBundle(f.entries, f.extractZip), td = f.targetDir.trim();
      patch((p) => ({ bundles: [...p.bundles, { ...up, target_dir: td }], entries: [], targetDir: '' }));
      onNotify(t('已打包 {count} 个文件，目标位置：{dest}', 'Staged {count} files, destination: {dest}', { count: up.file_count ?? f.entries.length, dest: formatDest(td) }), 'ok');
    } catch (e) { onNotify(t('上传打包失败: {err}', 'Upload failed: {err}', { err: e instanceof Error ? e.message : String(e) }), 'err'); } finally { setStaging(false); }
  };

  const handleSave = async () => {
    if (!f.name.trim()) return onNotify(t('请输入工作环境名称，仅支持小写字母、数字和连字符', 'Please enter an environment name using lowercase letters, numbers, or hyphens'), 'err');
    if (f.baseRunner === 'custom' && !f.image.trim()) return onNotify(t('请填写自定义镜像地址', 'Please enter a custom image reference'), 'err');
    const cleanGit = f.gitRepos.map((g) => ({ repo: g.repo.trim(), dir: g.dir?.trim() || '', ref: g.ref?.trim() || '', depth: g.depth || 1, username: g.username?.trim() || '', token: g.token?.trim() || '' })).filter((g) => g.repo);
    const cleanCmds = f.setupScript.split('\n').map((l) => l.trim()).filter((l) => l && !l.startsWith('#'));
    const cleanFiles = f.files.map((x) => ({ path: x.path.trim(), content: x.content })).filter((x) => x.path);
    const isEdit = Boolean(f.editing), hasUp = f.entries.length > 0, startTs = Date.now();
    const steps = [...(hasUp ? [t('上传本地文件', 'Upload local files')] : []), ...(cleanGit.length ? [t('拉取 Git 仓库', 'Clone Git repositories')] : []), ...(cleanCmds.length ? [t('执行初始化脚本', 'Run setup scripts')] : []), isEdit ? t('重建工作环境', 'Rebuild environment') : t('工作环境就绪', 'Environment ready')];
    setCreating(true);
    setProgress({ status: 'running', percent: hasUp ? 2 : 8, stage: hasUp ? t('正在上传本地文件...', 'Uploading local files...') : isEdit ? t('正在重建工作环境...', 'Rebuilding environment...') : t('提交配置与凭证...', 'Submitting config and credentials...'), stepIndex: 0, steps, elapsedSec: 0 });
    let timer: number | null = null;
    const stopTimer = () => { if (timer !== null) { window.clearInterval(timer); timer = null; } };
    try {
      const uploadBundles = [...f.bundles];
      if (hasUp) {
        const up = await hubAPI.uploadWorkspaceBundle(f.entries, f.extractZip, (loaded, total, pct) => setProgress((p) => p ? { ...p, percent: Math.max(2, Math.round(pct * 0.45)), stage: pct < 100 ? t('正在上传本地文件...', 'Uploading local files...') : t('服务端打包并写入 MinIO...', 'Packaging and writing to MinIO...'), detail: `${formatBytes(loaded)} / ${formatBytes(total)} · ${pct}%`, elapsedSec: Math.floor((Date.now() - startTs) / 1000) } : p));
        uploadBundles.push({ ...up, target_dir: f.targetDir.trim() });
        setProgress((p) => p ? { ...p, percent: 50, stage: t('文件包已入库，正在构建工作环境...', 'Bundle stored, building environment...'), detail: t('{count} 个文件 · {size}', '{count} files · {size}', { count: up.file_count ?? f.entries.length, size: formatBytes(up.total_bytes ?? 0) }), stepIndex: Math.min(1, steps.length - 1), elapsedSec: Math.floor((Date.now() - startTs) / 1000) } : p);
      }
      const basePct = hasUp ? 52 : 14, buildStartIdx = hasUp ? 1 : 0, buildTs = Date.now();
      timer = window.setInterval(() => {
        const ratio = 1 - Math.exp(-((Date.now() - buildTs) / 1000) / 14);
        const pct = Math.min(92, Math.round(basePct + (92 - basePct) * ratio));
        const sub = Math.min(steps.length - 1, buildStartIdx + Math.floor(ratio * Math.max(1, steps.length - buildStartIdx)));
        setProgress((p) => p?.status === 'running' ? { ...p, percent: Math.max(p.percent, pct), stage: sub === steps.length - 1 ? t('正在保存工作环境...', 'Saving environment...') : t('正在{step}...', '{step}...', { step: steps[sub] }), detail: cleanGit.length && sub === buildStartIdx ? cleanGit[0].repo : p.detail, stepIndex: sub, elapsedSec: Math.floor((Date.now() - startTs) / 1000) } : p);
      }, 350);
      const cleanMounts = f.mounts.map((m) => ({ name: m.name.trim(), provider: m.provider || 'minio', bucket: m.bucket?.trim() || '', prefix: m.prefix?.trim() || '', mount_path: m.mount_path?.trim() || '', mode: m.mode || 'ro' })).filter((m) => m.name);
      await hubAPI.createWorkspace({ name: f.name.trim(), overwrite: isEdit, gateway_name: f.gw.trim() || defaultGateway, base_runner: f.baseRunner === 'custom' ? '' : f.baseRunner, image: f.baseRunner === 'custom' ? f.image.trim() : '', cpu_limit: f.cpu, memory_limit: f.mem, agents_md: f.agentsMD, git_repos: cleanGit, upload_bundles: uploadBundles, setup_commands: cleanCmds, startup_script: f.startupScript.trim(), mounts: cleanMounts, files: cleanFiles });
      stopTimer();
      const target = f.name.trim();
      setProgress({ status: 'done', percent: 100, stage: isEdit ? t('工作环境 {target} 已更新完成', 'Environment {target} updated', { target }) : t('工作环境 {target} 创建完成', 'Environment {target} created', { target }), stepIndex: steps.length, steps, elapsedSec: Math.max(1, Math.floor((Date.now() - startTs) / 1000)) });
      onNotify(isEdit ? t('工作环境 {target} 已保存并重建', 'Environment {target} saved and rebuilt', { target }) : t('工作环境 {target} 已创建完成', 'Environment {target} created', { target }), 'ok');
      setF(makeInit()); setFormOpen(false); onRefresh();
      window.setTimeout(() => setProgress((c) => (c?.status === 'done' ? null : c)), 4000);
    } catch (err) {
      stopTimer();
      const msg = (err as Error).message;
      setProgress((p) => ({ status: 'error', percent: p?.percent ?? 100, stage: isEdit ? t('更新失败', 'Update failed') : t('创建失败', 'Creation failed'), stepIndex: p?.stepIndex ?? 0, steps: p?.steps ?? steps, elapsedSec: Math.floor((Date.now() - startTs) / 1000), error: msg }));
      onNotify(isEdit ? t('更新失败: {msg}', 'Update failed: {msg}', { msg }) : t('创建失败: {msg}', 'Creation failed: {msg}', { msg }), 'err');
    } finally { stopTimer(); setCreating(false); }
  };

  const handleDelete = async (name: string) => {
    if (!(await confirm({ title: t('删除工作环境', 'Delete Environment'), target: name, description: t('删除后不影响运行中的 Agent。', 'Running agents will not be affected.') }))) return;
    try { await hubAPI.deleteWorkspace(name); if (f.editing === name) setF(makeInit()); onNotify(t('已删除工作环境 {name}', 'Deleted environment {name}', { name }), 'ok'); onRefresh(); }
    catch (err) { onNotify(t('删除失败: {err}', 'Delete failed: {err}', { err: (err as Error).message }), 'err'); }
  };

  const cols = useMemo<ColumnDef<AXWorkspace, unknown>[]>(() => [
    {
      id: 'name', header: t('工作环境', 'Environment'), accessorFn: (r) => r.metadata.name,
      cell: ({ row: { original: w } }) => <span className="font-semibold text-zinc-900 dark:text-zinc-100">{w.metadata.name}</span>,
    },
    {
      id: 'phase', header: t('状态', 'Status'), meta: { align: 'center' }, accessorFn: (r) => (r.status?.phase || '').replace('WORKSPACE_PHASE_', ''),
      cell: ({ row }) => {
        const ph = (row.original.status?.phase || 'Unknown').replace('WORKSPACE_PHASE_', '');
        return (
          <span className="inline-flex items-center justify-center gap-1.5 text-xs font-medium text-zinc-700 dark:text-zinc-200">
            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${ph === 'Ready' ? 'bg-emerald-500' : 'bg-amber-500'}`} />
            <span>{ph}</span>
          </span>
        );
      },
    },
    {
      id: 'resources', header: t('规格', 'Resources'), meta: { align: 'center' }, enableSorting: false,
      cell: ({ row: { original: w } }) => {
        const lim = w.spec?.profile?.resources?.limits;
        return <span className="whitespace-nowrap font-mono text-xs text-zinc-600 dark:text-zinc-300">{lim?.cpu || '2'}C / {lim?.memory || '2Gi'}</span>;
      },
    },
    {
      id: 'setup', header: t('内容', 'Contents'), enableSorting: false,
      cell: ({ row: { original: w } }) => {
        const s = w.spec?.setup, gitCnt = s?.git?.length ?? 0, upCnt = (w.upload_bundles ?? []).reduce((a, b) => a + (b.file_count || 0), 0);
        const cmdCnt = Math.max(0, (s?.commands?.length ?? 0) - 1 - (w.upload_bundles?.length ?? 0));
        return (
          <div className="flex flex-wrap gap-1.5">
            {gitCnt > 0 && <Badge tone="indigo"><GitBranch className="h-3 w-3" /> Git: {gitCnt}</Badge>}
            {upCnt > 0 && <Badge tone="emerald"><FolderUp className="h-3 w-3" /> {t('上传', 'Uploads')}: {upCnt}</Badge>}
            {cmdCnt > 0 && <Badge tone="violet"><Terminal className="h-3 w-3" /> {t('脚本', 'Scripts')}: {cmdCnt}</Badge>}
            <Badge tone="slate">{t('文件', 'Files')}: {s?.files?.length ?? 0}</Badge>
          </div>
        );
      },
    },
    { id: 'image', header: t('镜像', 'Image'), accessorFn: (r) => r.spec?.profile?.image || '-', cell: ({ row }) => <span className="block max-w-[200px] xl:max-w-[280px] 2xl:max-w-[380px] truncate font-mono text-xs text-zinc-500 dark:text-zinc-400" title={row.original.spec?.profile?.image}>{row.original.spec?.profile?.image || '-'}</span> },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: w } }) => (
        <div className="flex flex-nowrap items-center gap-1">
          <Btn variant="soft" size="xs" title={t('使用此工作环境创建 Agent', 'Create an Agent with this environment')} onClick={() => onDeployWorkspace(w.metadata.name)}><Play className="h-3 w-3" /> {t('创建 Agent', 'Create Agent')}</Btn>
          <Btn variant="ghost" size="xs" title={t('编辑并重建工作环境', 'Edit and rebuild environment')} onClick={() => openEdit(w)}><Pencil className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('编辑', 'Edit')}</Btn>
          <Btn variant="ghost" size="xs" title={t('查看工作环境详情', 'Inspect environment details')} onClick={() => setInspectWS(w)}><Eye className="h-3.5 w-3.5 text-zinc-500 dark:text-zinc-400" /> {t('详情', 'Details')}</Btn>
          <Btn variant="ghost" size="icon" className="text-zinc-500 hover:bg-red-500/10 hover:text-red-600 dark:text-zinc-400 dark:hover:text-red-400" aria-label={t('删除工作环境 {name}', 'Delete environment {name}', { name: w.metadata.name })} title={t('删除工作环境', 'Delete environment')} onClick={() => void handleDelete(w.metadata.name)}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [onDeployWorkspace, t]);

  const openNewWS = () => { setF(makeInit()); setWsAdv(false); setWsDirty(false); setProgress(null); setFormOpen(true); };

  return (
    <div className={embedded ? 'flex-1 overflow-y-auto bg-[#F7F8FB] dark:bg-[#0D1017]' : 'flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]'}>
      {!embedded && (
        <PageHeader
          title={t('工作环境', 'Environments')}
          badge={<Badge mono>{workspaces.length}</Badge>}
          actions={(
            <>
              <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
              {workspaces.length > 0 && <Btn variant="primary" onClick={openNewWS}><Plus className="h-3.5 w-3.5" /> {t('新建工作环境', 'New Environment')}</Btn>}
            </>
          )}
        />
      )}

      <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        <div className="mx-auto w-full max-w-[1440px]">
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-3">
            <SearchInput value={search} onChange={setSearch} placeholder={t('搜索名称、网关或镜像', 'Search by name, gateway, or image')} className="w-64 max-w-full" />
            <span className="font-mono text-[12px] text-zinc-500 dark:text-zinc-400">{t('共 {count} 个工作环境', '{count} environments total', { count: workspaces.length })}</span>
          </div>
          {embedded && (
            <div className="flex items-center gap-2">
              <Btn onClick={onRefresh}><RefreshCw className="h-3.5 w-3.5" /> {t('刷新', 'Refresh')}</Btn>
              {workspaces.length > 0 && <Btn variant="primary" onClick={openNewWS}><Plus className="h-3.5 w-3.5" /> {t('新建工作环境', 'New Environment')}</Btn>}
            </div>
          )}
        </div>
        <DataTable
          data={workspaces}
          columns={cols}
          globalFilter={search}
          emptyNode={(
            <EmptyState
              compact
              icon={<FolderGit2 className="h-5 w-5" />}
              title={search ? t('未找到匹配的工作环境', 'No matching environments') : t('暂无工作环境', 'No environments yet')}
              desc={t('预装 Git 仓库、本地文件包与初始化脚本，供 Agent 实例快速复用。', 'Preload Git repositories, local bundles, and setup scripts for Agent instances.')}
              action={!search ? (
                <Btn variant="primary" onClick={openNewWS}><Plus className="h-3.5 w-3.5" /> {t('新建工作环境', 'New Environment')}</Btn>
              ) : undefined}
            />
          )}
        />

        <Modal open={formOpen} wide title={f.editing ? t('编辑工作环境 · {name}', 'Edit Environment · {name}', { name: f.editing }) : t('新建工作环境', 'New Environment')} headerExtra={f.editing ? <Badge tone="amber">{t('保存后重建', 'Rebuilds on save')}</Badge> : undefined}
          onClose={() => void closeFormModal()}
          footer={<><Btn disabled={creating} onClick={() => void closeFormModal()}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={creating} onClick={() => void handleSave()}>{creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{creating ? (f.editing ? t('重建中 {pct}%...', 'Rebuilding {pct}%...', { pct: progress?.percent ?? 0 }) : t('构建中 {pct}%...', 'Building {pct}%...', { pct: progress?.percent ?? 0 })) : f.editing ? t('保存并重建', 'Save & Rebuild') : t('创建工作环境', 'Create Environment')}</Btn></>}>
          <div className="space-y-4">
            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              <Field label={t('名称', 'Name')}><input value={f.name} disabled={Boolean(f.editing)} onChange={(e) => patch({ name: e.target.value })} placeholder="ws-backend-repo" className={CLS.input} /></Field>
              <Field label="CPU">
                <Select
                  value={f.cpu}
                  searchable={false}
                  menuMinWidth={110}
                  onChange={(cpu) => patch({ cpu })}
                  options={[['500m', '0.5'], ['1', '1'], ['2', '2'], ['4', '4']].map(([val, label]) => ({ value: val, label: t('{c} 核', '{c} vCPU', { c: label }) }))}
                />
              </Field>
              <Field label={t('内存', 'Memory')}>
                <Select
                  value={f.mem}
                  searchable={false}
                  menuMinWidth={110}
                  onChange={(mem) => patch({ mem })}
                  options={['1Gi', '2Gi', '4Gi', '8Gi'].map((m) => ({ value: m, label: m.replace('Gi', ' GiB') }))}
                />
              </Field>
            </div>

            <SectionCard title={t('Git 仓库', 'Git Repositories')} icon={<GitBranch className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />} extra={<Btn size="xs" onClick={() => patch((p) => ({ gitRepos: [...p.gitRepos, { ...EMPTY_GIT }] }))}>{t('+ 添加仓库', '+ Add Repo')}</Btn>}>
              {f.gitRepos.map((g, idx) => (
                <div key={idx} className="space-y-2 rounded-lg border border-zinc-200/80 bg-white p-2.5 dark:border-zinc-800 dark:bg-[#151822]">
                  <div className="grid grid-cols-1 gap-2 md:grid-cols-[1fr_130px_110px_68px_auto]">
                    <input value={g.repo} onChange={(e) => updateGit(idx, { repo: e.target.value })} placeholder={t('仓库地址', 'Repository URL')} className={`${CLS.input} font-mono`} />
                    <input value={g.dir || ''} onChange={(e) => updateGit(idx, { dir: e.target.value })} placeholder={t('目录', 'Directory')} className={`${CLS.input} font-mono`} />
                    <input value={g.ref || ''} onChange={(e) => updateGit(idx, { ref: e.target.value })} placeholder={t('分支/Tag', 'Branch / Tag')} className={`${CLS.input} font-mono`} />
                    <input type="number" min={1} value={g.depth ?? ''} placeholder="1" onChange={(e) => updateGit(idx, { depth: e.target.value === '' ? undefined : Math.max(1, Number.parseInt(e.target.value, 10) || 1) })} title={t('浅克隆深度', 'Shallow clone depth')} className={`${CLS.input} font-mono`} />
                    {f.gitRepos.length > 1 && <button type="button" onClick={() => patch((p) => ({ gitRepos: p.gitRepos.filter((_, i) => i !== idx) }))} className="px-1.5 text-xs text-red-600 hover:underline dark:text-red-400">{t('移除', 'Remove')}</button>}
                  </div>
                  <div className="grid grid-cols-1 gap-2 md:grid-cols-[180px_1fr]">
                    <input value={g.username || ''} onChange={(e) => updateGit(idx, { username: e.target.value })} placeholder={t('用户名', 'Username')} className={`${CLS.input} font-mono`} />
                    <input type="password" value={g.token || ''} onChange={(e) => updateGit(idx, { token: e.target.value })} placeholder={t('Token / 密码，可选', 'Token / Password, optional')} className={CLS.input} />
                  </div>
                </div>
              ))}
            </SectionCard>

            <SectionCard title={t('上传文件或目录 · 最大 100 MiB', 'Upload Files or Folder · Max 100 MiB')} icon={<FolderUp className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />} extra={
              <div className="flex items-center gap-2">
                <input ref={fileRef} type="file" multiple className="hidden" onChange={(e) => { appendFiles(e.target.files); e.target.value = ''; }} />
                <input ref={dirRef} type="file" multiple {...({ webkitdirectory: '', directory: '' } as Record<string, string>)} className="hidden" onChange={(e) => { appendFiles(e.target.files); e.target.value = ''; }} />
                <Btn size="xs" onClick={() => fileRef.current?.click()}><Upload className="h-3 w-3" /> {t('选择文件', 'Select Files')}</Btn>
                <Btn variant="emeraldSoft" size="xs" onClick={() => dirRef.current?.click()}><FolderUp className="h-3 w-3" /> {t('选择目录', 'Select Folder')}</Btn>
              </div>
            }>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_auto] sm:items-center">
                <div className="space-y-1">
                  <input value={f.targetDir} onChange={(e) => patch({ targetDir: e.target.value })} placeholder={t('目标路径，默认 /workspace', 'Target path, default /workspace')} className={`${CLS.input} font-mono`} />
                  {f.targetDir.trim() && <div className="font-mono text-[11px] text-zinc-500">→ <span className="font-semibold text-indigo-600 dark:text-indigo-400">{formatDest(f.targetDir)}</span></div>}
                </div>
                <Checkbox checked={f.extractZip} onChange={(extractZip) => patch({ extractZip })} label={t('自动解压 .zip', 'Auto-extract .zip')} className="text-zinc-600 dark:text-zinc-400" />
              </div>
              {f.bundles.length > 0 && (
                <div className="space-y-1.5 rounded-lg border border-indigo-200/80 bg-white p-2.5 text-xs dark:border-indigo-500/30 dark:bg-[#151822]">
                  <div className="font-medium text-indigo-700 dark:text-indigo-300">{t('已添加文件包', 'Staged Bundles')}</div>
                  {f.bundles.map((b, idx) => (
                    <div key={b.bundle_id} className="flex flex-wrap items-center justify-between gap-2 rounded bg-[#F7F8FB] px-2.5 py-1.5 font-mono text-[11px] dark:bg-[#12151E]">
                      <span className="truncate">{b.bundle_id} · {t('{count} 文件', '{count} files', { count: b.file_count ?? 0 })} · {formatBytes(b.total_bytes ?? 0)}</span>
                      <div className="flex items-center gap-2">
                        <span className="text-zinc-500 dark:text-zinc-400">→</span>
                        <input value={b.target_dir || ''} onChange={(e) => patch((p) => ({ bundles: p.bundles.map((x, i) => (i === idx ? { ...x, target_dir: e.target.value } : x)) }))} placeholder="/workspace" className={`${CLS.input} w-44 py-0.5 font-mono text-[11px]`} />
                        <button type="button" onClick={() => patch((p) => ({ bundles: p.bundles.filter((x) => x.bundle_id !== b.bundle_id) }))} className="font-sans text-red-600 hover:underline dark:text-red-400">{t('移除', 'Remove')}</button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
              {f.entries.length > 0 && (
                <div className="rounded-lg border border-emerald-200/80 bg-white p-2.5 text-xs dark:border-emerald-500/30 dark:bg-[#151822]">
                  <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                    <span className="font-medium text-emerald-700 dark:text-emerald-300">{t('待上传 {count} 个文件 · {size}', '{count} files pending · {size}', { count: f.entries.length, size: formatBytes(f.entries.reduce((s, x) => s + x.file.size, 0)) })} → <span className="font-mono">{formatDest(f.targetDir)}</span></span>
                    <div className="flex items-center gap-2">
                      <Btn variant="soft" size="xs" disabled={staging} onClick={() => void stageBatch()}>{staging ? <Loader2 className="h-3 w-3 animate-spin" /> : <Upload className="h-3 w-3" />}{staging ? t('上传中...', 'Uploading...') : t('暂存此批', 'Stage Batch')}</Btn>
                      <button type="button" onClick={() => patch({ entries: [] })} className="text-[11px] text-red-600 hover:underline dark:text-red-400">{t('清空', 'Clear')}</button>
                    </div>
                  </div>
                  <div className="flex flex-wrap gap-1.5 font-mono text-[11px]">{f.entries.slice(0, 10).map((x) => <Badge key={x.relPath} mono title={x.relPath}>{x.relPath}</Badge>)}{f.entries.length > 10 && <Badge>{t('+{count} 更多...', '+{count} more...', { count: f.entries.length - 10 })}</Badge>}</div>
                </div>
              )}
            </SectionCard>

            <Field label={<span className="inline-flex items-center gap-1.5"><Terminal className="h-3.5 w-3.5 text-violet-600 dark:text-violet-400" />{t('初始化脚本', 'Setup Script')}</span>}>
              <textarea rows={3} value={f.setupScript} onChange={(e) => patch({ setupScript: e.target.value })} placeholder={t('构建环境时执行一次，每行一条命令', 'Runs once when building the environment, one command per line')} className={`${CLS.textarea} font-mono`} />
            </Field>

            <AdvancedSection open={wsAdv} onToggle={() => setWsAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label={t('运行时镜像', 'Runtime Image')}>
                  <Select
                    value={f.baseRunner}
                    searchable={false}
                    onChange={(baseRunner) => patch({ baseRunner })}
                    options={[
                      { value: 'builtin-react' as const, label: t('默认运行时', 'Default Runtime') },
                      { value: 'omp' as const, label: 'OMP' },
                      { value: 'pi' as const, label: 'Pi' },
                      { value: 'custom' as const, label: t('自定义镜像', 'Custom Image') },
                    ]}
                  />
                </Field>
                <Field label={t('出网网关', 'Egress Gateway')}><GatewaySelect value={f.gw} onChange={(gw) => patch({ gw })} gateways={gateways} fallback={defaultGateway} /></Field>
              </div>
              {f.baseRunner === 'custom' && <Field label={t('镜像地址', 'Image Reference')}><input value={f.image} onChange={(e) => patch({ image: e.target.value })} placeholder="registry.example.com:5000/my-runner:v1" className={`${CLS.input} font-mono`} /></Field>}
              <Field label={<span className="inline-flex items-center gap-1.5"><Play className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />{t('启动脚本', 'Startup Script')}</span>}>
                <textarea rows={3} value={f.startupScript} onChange={(e) => patch({ startupScript: e.target.value })} placeholder={t('每次环境启动后执行，例如 git fetch 或启动依赖服务', 'Runs on every environment start, e.g. git fetch or local service start')} className={`${CLS.textarea} font-mono`} />
              </Field>
              <SectionCard title={t('数据卷挂载', 'Storage Mounts')} extra={<Btn size="xs" onClick={() => patch((p) => ({ mounts: [...p.mounts, { name: '', provider: 'minio', prefix: '', mount_path: '', mode: 'ro' }] }))}>{t('+ 添加挂载', '+ Add Mount')}</Btn>}>
                {f.mounts.length === 0 ? <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('可选：将对象存储目录同步至 /workspace/mounts/', 'Optional: sync object-store prefixes into /workspace/mounts/')}</div> : f.mounts.map((m, idx) => (
                  <div key={idx} className="grid grid-cols-1 gap-2 rounded-lg border border-zinc-200 bg-white p-2 sm:grid-cols-[110px_1fr_1fr_80px_auto] dark:border-zinc-800 dark:bg-[#151822]">
                    <input value={m.name} onChange={(e) => patch((p) => ({ mounts: p.mounts.map((x, i) => (i === idx ? { ...x, name: e.target.value } : x)) }))} placeholder={t('名称', 'Name')} className={`${CLS.input} font-mono`} />
                    <input value={m.prefix || ''} onChange={(e) => patch((p) => ({ mounts: p.mounts.map((x, i) => (i === idx ? { ...x, prefix: e.target.value } : x)) }))} placeholder={t('对象前缀', 'Object prefix')} className={`${CLS.input} font-mono`} />
                    <input value={m.mount_path || ''} onChange={(e) => patch((p) => ({ mounts: p.mounts.map((x, i) => (i === idx ? { ...x, mount_path: e.target.value } : x)) }))} placeholder="mounts/data" className={`${CLS.input} font-mono`} />
                    <Select value={m.mode || 'ro'} searchable={false} onChange={(mode) => patch((p) => ({ mounts: p.mounts.map((x, i) => (i === idx ? { ...x, mode } : x)) }))} options={[{ value: 'ro', label: 'RO' }, { value: 'rw', label: 'RW' }]} />
                    <button type="button" onClick={() => patch((p) => ({ mounts: p.mounts.filter((_, i) => i !== idx) }))} className="px-1 text-xs text-red-600 hover:underline dark:text-red-400">{t('移除', 'Remove')}</button>
                  </div>
                ))}
              </SectionCard>
              <Field label="AGENTS.md"><textarea rows={3} value={f.agentsMD} onChange={(e) => patch({ agentsMD: e.target.value })} placeholder={t('可选', 'Optional')} className={`${CLS.textarea} font-mono`} /></Field>
              <div className="space-y-2">
                <div className="flex items-center justify-between text-xs"><span className="text-zinc-500 dark:text-zinc-400">{t('预置文件', 'Preset Files')}</span><Btn size="xs" onClick={() => patch((p) => ({ files: [...p.files, { path: '', content: '' }] }))}>{t('+ 添加文件', '+ Add File')}</Btn></div>
                {f.files.map((item, idx) => (
                  <div key={idx} className="space-y-1.5 rounded-lg border border-zinc-200 bg-white p-2.5 dark:border-zinc-800 dark:bg-[#151822]">
                    <div className="flex items-center gap-2"><input value={item.path} onChange={(e) => patch((p) => ({ files: p.files.map((x, i) => (i === idx ? { ...x, path: e.target.value } : x)) }))} placeholder={t('相对路径', 'Relative path')} className={`${CLS.input} font-mono`} /><button type="button" onClick={() => patch((p) => ({ files: p.files.filter((_, i) => i !== idx) }))} className="text-xs text-red-600 hover:underline dark:text-red-400">{t('移除', 'Remove')}</button></div>
                    <textarea rows={3} value={item.content} onChange={(e) => patch((p) => ({ files: p.files.map((x, i) => (i === idx ? { ...x, content: e.target.value } : x)) }))} placeholder={t('文件内容...', 'File content...')} className={`${CLS.textarea} font-mono`} />
                  </div>
                ))}
              </div>
            </AdvancedSection>

            {progress && (
              <div className={`rounded-xl border p-3.5 text-xs ${progress.status === 'error' ? 'border-red-200 bg-red-50/70 dark:border-red-500/30 dark:bg-red-950/30' : progress.status === 'done' ? 'border-emerald-200 bg-emerald-50/70 dark:border-emerald-500/30 dark:bg-emerald-950/30' : 'border-indigo-200 bg-indigo-50/60 dark:border-indigo-500/30 dark:bg-indigo-500/10'}`}>
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2 font-medium">{progress.status === 'running' && <Loader2 className="h-3.5 w-3.5 animate-spin text-indigo-600 dark:text-indigo-400" />}{progress.status === 'done' && <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600" />}<span className="truncate">{progress.stage}</span>{progress.detail && <span className="hidden truncate font-mono text-[11px] text-zinc-500 sm:inline dark:text-zinc-400">· {progress.detail}</span>}</div>
                  <div className="flex shrink-0 items-center gap-2 font-mono text-[11px]"><span>{progress.elapsedSec}s</span><span className="font-semibold">{progress.percent}%</span>{progress.status !== 'running' && <button type="button" onClick={() => setProgress(null)}><X className="h-3.5 w-3.5" /></button>}</div>
                </div>
                <div className="mt-2 h-2 overflow-hidden rounded-full bg-zinc-200/80 dark:bg-zinc-800"><div className={`h-full rounded-full transition-all duration-300 ${progress.status === 'error' ? 'bg-red-500' : progress.status === 'done' ? 'bg-emerald-500' : 'bg-indigo-600 dark:bg-indigo-400'}`} style={{ width: `${Math.max(2, Math.min(100, progress.percent))}%` }} /></div>
                <div className="mt-2.5 flex flex-wrap gap-1.5 text-[11px]">{progress.steps.map((label, i) => <Badge key={label} tone={progress.status === 'done' || i < progress.stepIndex ? 'emerald' : progress.status === 'running' && i === progress.stepIndex ? 'indigo' : 'slate'}>{i + 1}. {label}</Badge>)}</div>
                {progress.error && <div className="mt-2 rounded-lg border border-red-200 bg-white/80 px-2.5 py-1.5 font-mono text-[11px] break-all text-red-700 dark:border-red-500/30 dark:bg-[#12151E] dark:text-red-300">{progress.error}</div>}
              </div>
            )}
          </div>
        </Modal>

        <Modal open={Boolean(inspectWS)} size="2xl" title={t('工作环境详情 · {name}', 'Environment Details · {name}', { name: inspectWS?.metadata.name || '' })} onClose={() => setInspectWS(null)}>
          {inspectWS && (
            <div className="space-y-4 text-xs">
              <div className="font-mono text-[11px] text-zinc-500 dark:text-zinc-400">{inspectWS.spec?.profile?.image || '-'}</div>
              <div>
                <div className="mb-1.5 font-semibold">{t('Git 代码仓库 · {count}', 'Git Repositories · {count}', { count: inspectWS.spec?.setup?.git?.length ?? 0 })}</div>
                {!(inspectWS.spec?.setup?.git?.length) ? <div className="text-zinc-500 dark:text-zinc-400">{t('未配置 Git 拉取', 'No Git repositories configured')}</div> : <div className="space-y-1.5">{inspectWS.spec?.setup?.git?.map((g, i) => <div key={i} className="rounded-lg border border-zinc-200 bg-[#F7F8FB] px-3 py-2 font-mono text-[11.5px] dark:border-zinc-800 dark:bg-[#12151E]">{g.repo} {g.ref ? `@ ${g.ref}` : ''} → /workspace/{g.dir || g.name || '.'}</div>)}</div>}
              </div>
              {(inspectWS.upload_bundles?.length ?? 0) > 0 && (
                <div>
                  <div className="mb-1.5 font-semibold">{t('本地上传文件包 · {count}', 'Uploaded Bundles · {count}', { count: inspectWS.upload_bundles?.length ?? 0 })}</div>
                  <div className="space-y-1.5">{inspectWS.upload_bundles?.map((b) => <div key={b.bundle_id} className="rounded-lg border border-zinc-200 bg-[#F7F8FB] px-3 py-2 font-mono text-[11.5px] dark:border-zinc-800 dark:bg-[#12151E]"><div>{b.bundle_id} · {t('{count} 个文件', '{count} files', { count: b.file_count ?? 0 })} · {formatBytes(b.total_bytes ?? 0)} → {formatDest(b.target_dir)}</div>{b.sample_files?.length ? <div className="mt-1 text-[11px] text-zinc-500 dark:text-zinc-400">{b.sample_files.join(', ')}</div> : null}</div>)}</div>
                </div>
              )}
              <div><div className="mb-1.5 font-semibold">{t('初始化脚本 · {count}', 'Setup Script · {count}', { count: inspectWS.spec?.setup?.commands?.length ?? 0 })}</div><pre className="overflow-x-auto rounded-lg border border-zinc-200 bg-[#F7F8FB] p-3 font-mono text-[11.5px] dark:border-zinc-800 dark:bg-[#12151E]">{(inspectWS.spec?.setup?.commands ?? []).join('\n') || t('无', 'None')}</pre></div>
              <div>
                <div className="mb-1.5 font-semibold">{t('预置文件 · {count}', 'Preset Files · {count}', { count: inspectWS.spec?.setup?.files?.length ?? 0 })}</div>
                <div className="space-y-2">{(inspectWS.spec?.setup?.files ?? []).map((x, i) => <div key={i} className="rounded-lg border border-zinc-200 dark:border-zinc-800"><div className="border-b border-zinc-200 bg-[#F7F8FB] px-3 py-1 font-mono text-[11px] font-medium dark:border-zinc-800 dark:bg-[#12151E]">/workspace/{x.path}</div><pre className="max-h-40 overflow-auto p-2.5 font-mono text-[11px] text-zinc-700 dark:text-zinc-300">{x.content}</pre></div>)}</div>
              </div>
            </div>
          )}
        </Modal>
        </div>
      </div>
    </div>
  );
}
