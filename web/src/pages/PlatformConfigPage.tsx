import { useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { GitBranch, Globe, KeyRound, Pencil, Plus, Server, Trash2 } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { Badge, Btn, Checkbox, CLS, Field, GatewaySelect, Modal, SearchInput, Select, Tabs } from '../components/ui';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AXGateway, ModelConfig, SystemInfo, User } from '../types/api';

type ModelProto = 'openai-completions' | 'anthropic-messages' | 'openai-responses';
type GitMode = 'basic' | 'bearer' | 'private-token';
type HostSource = 'custom' | 'platform' | 'dev';

interface PreservedAuthRule {
  proto: 'https' | 'http';
  host: string;
  port?: number;
  header: string;
  prefix: string;
  secret: string;
}

interface GWFormState {
  editing: string | null;
  name: string;
  host: string;
  secret: string;
  key: string;
  extra: string;
  gitHost: string;
  gitUser: string;
  gitToken: string;
  gitSecret: string;
  gitMode: GitMode;
  allowPlatform: boolean;
  hadPlatformRule: boolean;
  platformRuleURL: string;
  allowDevNet: boolean;
  preservedAuth: PreservedAuthRule[];
  rawEgress: NonNullable<AXGateway['spec']>['egress'];
}

const DEV_HTTPS = ['pypi.org', 'files.pythonhosted.org', 'pypi.tuna.tsinghua.edu.cn', 'mirrors.aliyun.com', 'registry.npmjs.org', 'registry.npmmirror.com', 'github.com', 'api.github.com', '*.githubusercontent.com', 'deb.debian.org', 'security.debian.org', 'archive.ubuntu.com', 'security.ubuntu.com'];
const DEV_HTTP = ['deb.debian.org', 'security.debian.org', 'archive.ubuntu.com', 'security.ubuntu.com', 'mirrors.aliyun.com', 'pypi.tuna.tsinghua.edu.cn'];
const MODEL_PRESETS = [
  { label: 'Anthropic', cls: 'border-violet-200 bg-violet-50 text-violet-700 hover:bg-violet-100 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300', patch: { id: 'claude-messages', name: 'Claude Sonnet (Messages)', protocol: 'anthropic-messages' as ModelProto, modelID: 'claude-sonnet-4-5', authMode: 'x-api-key' as const, ctxWin: '200000', maxTok: '16384', reasoning: true } },
  { label: 'OpenAI Responses', cls: 'border-sky-200 bg-sky-50 text-sky-700 hover:bg-sky-100 dark:border-sky-500/30 dark:bg-sky-500/15 dark:text-sky-300', patch: { id: 'openai-responses', name: 'OpenAI Responses', protocol: 'openai-responses' as ModelProto, modelID: 'gpt-5', authMode: 'bearer' as const, ctxWin: '200000', maxTok: '16384', reasoning: true } },
  { label: 'OpenAI Completions', cls: 'border-slate-200 bg-slate-50 text-slate-700 hover:bg-slate-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200', patch: { id: 'openai-custom', name: 'OpenAI', protocol: 'openai-completions' as ModelProto, modelID: 'gpt-4o-mini', authMode: 'bearer' as const, ctxWin: '131072', maxTok: '16384', reasoning: true } },
] as const;

function decodeIPAlias(host: string, aliasDomain: string): string | undefined {
  const m = /^ip-(\d+)-(\d+)-(\d+)-(\d+)\.(.+)$/i.exec(host);
  if (!m) return undefined;
  const zone = m[5].toLowerCase();
  return zone === aliasDomain.toLowerCase() || zone === 'egress.apex.local' ? `${m[1]}.${m[2]}.${m[3]}.${m[4]}` : undefined;
}

function isPlatformBridgeHost(host: string, platformHost: string): boolean {
  const hl = host.toLowerCase();
  return hl === platformHost.toLowerCase() || hl === 'ax-platform' || hl.startsWith('ax-platform.');
}

function parsePlatformEndpoint(bridgeURL?: string): { host: string; port: number; url: string } {
  try {
    if (bridgeURL) {
      const u = new URL(bridgeURL);
      const host = u.hostname || 'ax-platform.ax-system.svc.cluster.local';
      const port = Number(u.port) || (u.protocol === 'https:' ? 443 : 80);
      return { host, port, url: `http://${host}:${port}` };
    }
  } catch { /* fallback below */ }
  return { host: 'ax-platform.ax-system.svc.cluster.local', port: 8080, url: 'http://ax-platform.ax-system.svc.cluster.local:8080' };
}

function parseGWForm(gw: AXGateway, extraDefaults: string[], defAIHost: string, defSecret: string, platformHost: string, platformURL: string): GWFormState {
  const rules = gw.spec?.egress ?? [];
  const lowExtra = extraDefaults.map((h) => h.toLowerCase());
  const bHttps = new Set([...lowExtra, ...DEV_HTTPS]);
  const bHttp = new Set([...lowExtra, ...DEV_HTTP]);
  const devSet = new Set(DEV_HTTPS);
  const secFrom = (u?: string) => { const p = (u || '').split('/').filter(Boolean); return p.length >= 2 ? p[p.length - 2] : ''; };

  let hadPlatformRule = false, platformRuleURL = platformURL, devMatchCount = 0;
  for (const rule of rules) {
    if (rule.https && !(rule.https.effects?.replaceHeaders?.length) && !(rule.https.ports?.numbers?.length)) {
      for (const h of rule.https.hostnames ?? []) if (devSet.has(h.toLowerCase())) devMatchCount++;
    }
    if (rule.http && !(rule.http.effects?.replaceHeaders?.length)) {
      const ports = rule.http.ports?.numbers ?? [];
      for (const h of rule.http.hostnames ?? []) {
        if (isPlatformBridgeHost(h, platformHost)) {
          hadPlatformRule = true;
          platformRuleURL = ports.length ? `http://${h}:${ports[0]}` : `http://${h}`;
        }
      }
    }
  }
  const allowDevNet = devMatchCount >= 3;

  let aiHost = '', aiSecret = '', gitHost = '', gitSecret = '', gitMode: GitMode = 'basic';
  const extra: string[] = [], seenExtra = new Set<string>(), preservedAuth: PreservedAuthRule[] = [];
  const pushExtra = (entry: string) => {
    const k = entry.toLowerCase();
    if (!seenExtra.has(k)) { seenExtra.add(k); extra.push(entry); }
  };

  for (const rule of rules) {
    if (rule.https) {
      const hosts = rule.https.hostnames ?? [], ports = rule.https.ports?.numbers ?? [], hdrs = rule.https.effects?.replaceHeaders ?? [];
      if (hdrs.length && hosts.length) {
        const h = hdrs[0], sec = secFrom(h.credentialUri), port = ports.length && ports[0] !== 443 ? ports[0] : undefined;
        const hp = port ? `https://${hosts[0]}:${port}` : hosts[0];
        const isGit = (h.credentialUri || '').endsWith('/git-auth') || sec.includes('git') || (h.prefix || '').toLowerCase().startsWith('basic') || (h.header || '').toUpperCase() === 'PRIVATE-TOKEN';
        if (isGit && !gitHost) {
          gitHost = hp; gitSecret = sec;
          gitMode = (h.header || '').toUpperCase() === 'PRIVATE-TOKEN' ? 'private-token' : (h.prefix || '').toLowerCase().startsWith('bearer') ? 'bearer' : 'basic';
          hosts.slice(1).forEach((eh) => preservedAuth.push({ proto: 'https', host: eh, port, header: h.header || 'Authorization', prefix: h.prefix || '', secret: sec }));
        } else if (!isGit && !aiHost) {
          aiHost = hp; aiSecret = sec;
          hosts.slice(1).forEach((eh) => preservedAuth.push({ proto: 'https', host: eh, port, header: h.header || 'Authorization', prefix: h.prefix || '', secret: sec }));
        } else {
          hosts.forEach((eh) => preservedAuth.push({ proto: 'https', host: eh, port, header: h.header || 'Authorization', prefix: h.prefix || '', secret: sec }));
        }
      } else {
        hosts.forEach((h) => {
          if (ports.length) ports.forEach((p) => pushExtra(p === 443 ? h : `https://${h}:${p}`));
          else if (!allowDevNet || !bHttps.has(h.toLowerCase())) pushExtra(h);
        });
      }
    }
    if (rule.http) {
      const hosts = rule.http.hostnames ?? [], ports = rule.http.ports?.numbers ?? [], hdrs = rule.http.effects?.replaceHeaders ?? [];
      if (hdrs.length && hosts.length) {
        const h = hdrs[0], sec = secFrom(h.credentialUri), port = ports.length && ports[0] !== 80 ? ports[0] : undefined;
        hosts.forEach((eh) => preservedAuth.push({ proto: 'http', host: eh, port, header: h.header || 'Authorization', prefix: h.prefix || '', secret: sec }));
      } else {
        hosts.forEach((h) => {
          const hl = h.toLowerCase();
          if (isPlatformBridgeHost(h, platformHost)) return;
          if (ports.length) ports.forEach((p) => pushExtra(p === 80 ? `http://${h}` : `http://${h}:${p}`));
          else if (!allowDevNet || !bHttp.has(hl)) pushExtra(`http://${h}`);
        });
      }
    }
  }

  return {
    editing: gw.metadata.name, name: gw.metadata.name, host: aiHost || defAIHost, secret: aiSecret || defSecret, key: '',
    extra: extra.join('\n'), gitHost, gitUser: 'oauth2', gitToken: '', gitSecret, gitMode,
    allowPlatform: true, hadPlatformRule, platformRuleURL, allowDevNet, preservedAuth, rawEgress: rules,
  };
}

function parseExtraPreviewTarget(raw: string, aliasDomain: string): Array<{ proto: 'https' | 'http'; host: string; port?: number; ip?: string }> {
  let s = raw.trim();
  if (!s) return [];
  let explicitIP: string | undefined;
  const eq = s.indexOf('=');
  if (eq > 0) {
    const right = s.slice(eq + 1).trim().replace(/^\[|\]$/g, '');
    if (/^\d{1,3}(\.\d{1,3}){3}$/.test(right)) { explicitIP = right; s = s.slice(0, eq).trim(); }
  }
  let explicitScheme: 'https' | 'http' | '' = '';
  const low = s.toLowerCase();
  if (low.startsWith('https://')) { explicitScheme = 'https'; s = s.slice(8); }
  else if (low.startsWith('http://')) { explicitScheme = 'http'; s = s.slice(7); }
  s = s.split(/[/?#]/)[0].trim();
  if (!s) return [];
  let host = s, port = 0;
  const colonIdx = s.lastIndexOf(':');
  if (colonIdx > 0 && s.indexOf(':') === colonIdx) {
    const p = Number(s.slice(colonIdx + 1));
    if (Number.isInteger(p) && p >= 1 && p <= 65535) { host = s.slice(0, colonIdx); port = p; }
  }
  host = host.toLowerCase().trim();
  if (!host) return [];
  let isLiteralIP = false, ip = explicitIP;
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(host)) {
    isLiteralIP = true; ip = host; host = `ip-${host.replace(/\./g, '-')}.${aliasDomain}`;
  } else if (explicitIP && !host.endsWith(`.${aliasDomain.toLowerCase()}`)) {
    host = `${host.replace(/\.$/, '')}.${aliasDomain}`;
  } else if (!ip) {
    ip = decodeIPAlias(host, aliasDomain);
  }
  if (explicitScheme) {
    const cleanPort = (explicitScheme === 'https' && port === 443) || (explicitScheme === 'http' && port === 80) ? undefined : (port || undefined);
    return [{ proto: explicitScheme, host, port: cleanPort, ip }];
  }
  if (!port && isLiteralIP) return [{ proto: 'https', host, ip }, { proto: 'http', host, ip }];
  if (port === 443 || port === 80) return [{ proto: port === 443 ? 'https' : 'http', host, ip }];
  if (port > 0) return [{ proto: port === 8443 ? 'https' : 'http', host, port, ip }];
  return [{ proto: 'https', host, ip }];
}

export function PlatformConfigPage({
  models, gateways, sysInfo, currentUser, tenantRole = 'developer',
  onRefresh, onNotify,
}: {
  models: ModelConfig[]; gateways: AXGateway[];
  sysInfo: SystemInfo | null; currentUser: User | null; tenantRole?: string; onRefresh: () => void;
  onNotify: (msg: string, kind?: 'ok' | 'err') => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const isAdmin = currentUser?.role === 'admin', canManageGW = isAdmin || tenantRole === 'admin' || tenantRole === 'developer';
  const defGW = sysInfo?.default_gateway_name || 'platform-ai-gw', defBaseURL = sysInfo?.default_ai_base_url || 'https://api.openai.com/v1';
  const defSecret = sysInfo?.default_secret || 'platform-ai-creds', aliasDomain = sysInfo?.egress_alias_domain || 'egress.apex.local';
  const extraDefaults = useMemo(() => sysInfo?.extra_default_egress_hosts || [], [sysInfo?.extra_default_egress_hosts]);
  const defAIHost = useMemo(() => { try { return new URL(defBaseURL).hostname || 'api.openai.com'; } catch { return 'api.openai.com'; } }, [defBaseURL]);
  const platformEp = useMemo(() => parsePlatformEndpoint(sysInfo?.platform_bridge_url), [sysInfo?.platform_bridge_url]);

  const [tab, setTab] = useState<'models' | 'gw'>(() => {
    const s = localStorage.getItem('apex_platform_tab');
    return s === 'models' || s === 'gw' ? s : 'models';
  });
  const [modelSearch, setModelSearch] = useState(''), [gwSearch, setGwSearch] = useState('');
  const [modelModal, setModelModal] = useState(false), [gwModal, setGwModal] = useState(false), [mSaving, setMSaving] = useState(false);

  const initModel = () => ({ id: '', name: '', protocol: 'anthropic-messages' as ModelProto, baseURL: defBaseURL, modelID: '', authMode: 'x-api-key' as 'bearer' | 'x-api-key', apiKey: '', gateway: gateways[0]?.metadata.name || defGW, ctxWin: '200000', maxTok: '16384', reasoning: true, webSearch: false, inputPrice: '', outputPrice: '', currency: 'CNY' as 'CNY' | 'USD', isDefault: false, isShared: isAdmin });
  const initGW = (): GWFormState => ({
    editing: null, name: '', host: defAIHost, secret: defSecret, key: '', extra: '',
    gitHost: '', gitUser: 'oauth2', gitToken: '', gitSecret: '', gitMode: 'basic',
    allowPlatform: true, hadPlatformRule: false, platformRuleURL: platformEp.url, allowDevNet: true, preservedAuth: [], rawEgress: undefined,
  });
  const [mf, setMF] = useState(initModel), [gf, setGF] = useState<GWFormState>(initGW);
  const patchM = (p: Partial<typeof mf>) => setMF((prev) => ({ ...prev, ...p }));
  const patchG = (p: Partial<GWFormState>) => setGF((prev) => ({ ...prev, ...p }));

  useEffect(() => { localStorage.setItem('apex_platform_tab', tab); }, [tab]);

  const handleSaveGW = async () => {
    try {
      const resp = await hubAPI.upsertGateway({
        name: gf.name.trim(), ai_hostname: gf.host.trim(), secret_name: gf.secret.trim(), api_key: gf.key.trim(),
        extra_https: gf.extra.split(/[\n,]+/).map((s) => s.trim()).filter(Boolean),
        allow_platform: gf.allowPlatform, allow_dev_net: gf.allowDevNet,
        ...(gf.gitHost.trim() ? { git_hostname: gf.gitHost.trim(), git_username: gf.gitUser.trim() || 'oauth2', git_token: gf.gitToken.trim(), git_secret_name: gf.gitSecret.trim(), git_header_mode: gf.gitMode } : {}),
      });
      setGwModal(false);
      const aliases = Object.entries(resp?.ip_aliases || {}).map(([ip, a]) => `${ip} → ${a}`).join(t('；', '; '));
      onNotify(aliases ? t('网关 {name} 已保存，IP 映射：{aliases}', 'Gateway {name} saved. IP mappings: {aliases}', { name: gf.name.trim(), aliases }) : t('网关 {name} 已保存', 'Gateway {name} saved', { name: gf.name.trim() }), 'ok');
      onRefresh();
    } catch (err) { onNotify(t('保存网关失败: {err}', 'Failed to save gateway: {err}', { err: (err as Error).message }), 'err'); }
  };

  const handleSaveModel = async () => {
    if (!mf.id.trim() || !mf.baseURL.trim() || !mf.modelID.trim()) return onNotify(t('请填写配置 ID、Base URL 和模型 ID', 'Please fill in Config ID, Base URL, and Model ID'), 'err');
    setMSaving(true);
    try {
      await hubAPI.upsertModel({
        id: mf.id.trim(), name: mf.name.trim() || mf.modelID.trim(), api_protocol: mf.protocol, base_url: mf.baseURL.trim(),
        model_id: mf.modelID.trim(), gateway_name: mf.gateway.trim() || defGW, auth_header_mode: mf.authMode, api_key: mf.apiKey.trim(),
        context_window: Math.max(1024, Number.parseInt(mf.ctxWin, 10) || 131072), max_tokens: Math.max(256, Number.parseInt(mf.maxTok, 10) || 16384), reasoning: mf.reasoning, web_search: mf.webSearch,
        input_price_per_1m: Number(mf.inputPrice) || 0, output_price_per_1m: Number(mf.outputPrice) || 0,
        price_currency: mf.currency, is_default: mf.isDefault, is_shared: isAdmin ? mf.isShared : false,
      });
      setModelModal(false); onNotify(t('模型配置 {id} 已保存', 'Model config {id} saved', { id: mf.id.trim() }), 'ok'); onRefresh();
    } catch (err) { onNotify(t('保存模型配置失败: {err}', 'Failed to save model config: {err}', { err: (err as Error).message }), 'err'); } finally { setMSaving(false); }
  };

  const confirmDel = async (title: string, target: string, description: string, fn: () => Promise<unknown>, okMsg: string, confirmText?: string) => {
    if (!(await confirm({ title, target, description, confirmText }))) return;
    try { await fn(); onNotify(okMsg, 'ok'); onRefresh(); } catch (err) { onNotify(t('操作失败: {err}', 'Operation failed: {err}', { err: (err as Error).message }), 'err'); }
  };

  const modelCols = useMemo<ColumnDef<ModelConfig, unknown>[]>(() => [
    {
      id: 'name', header: t('模型配置', 'Model Config'), accessorFn: (r) => `${r.name} ${r.id}`,
      cell: ({ row: { original: m } }) => {
        const scopeLabel = m.is_shared
          ? t('平台共享', 'Shared')
          : m.tenant_id
            ? t('空间 · {tenant}', 'Space · {tenant}', { tenant: m.tenant_id })
            : m.owner_username
              ? t('私有 · {owner}', 'Private · {owner}', { owner: m.owner_username })
              : t('空间专属', 'Space');
        return (
          <div className="min-w-0">
            <div className="flex items-center gap-1.5 font-semibold text-slate-900 dark:text-zinc-100">
              <span className="truncate">{m.name}</span>
              {m.is_default && <Badge tone="blue">{t('默认', 'Default')}</Badge>}
            </div>
            <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-slate-500 dark:text-zinc-400">
              <span className="font-mono">{m.id}</span>
              <span className="text-slate-300 dark:text-zinc-700">·</span>
              <span>{scopeLabel}</span>
              {m.web_search && (
                <>
                  <span className="text-slate-300 dark:text-zinc-700">·</span>
                  <span className="inline-flex items-center gap-0.5 text-blue-600 dark:text-blue-400">
                    <Globe className="h-3 w-3" />
                    {t('联网', 'Web')}
                  </span>
                </>
              )}
            </div>
          </div>
        );
      },
    },
    {
      id: 'protocol', header: t('接口协议', 'Protocol'), accessorFn: (r) => r.api_protocol,
      cell: ({ row: { original: m } }) => {
        const dotCls = m.api_protocol === 'anthropic-messages'
          ? 'bg-violet-500'
          : m.api_protocol === 'openai-responses'
            ? 'bg-blue-500'
            : 'bg-emerald-500';
        return (
          <span className="inline-flex items-center gap-1.5 whitespace-nowrap font-mono text-xs text-slate-700 dark:text-zinc-300">
            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotCls}`} />
            {m.api_protocol}
          </span>
        );
      },
    },
    { id: 'endpoint', header: 'Model ID / Base URL', accessorFn: (r) => `${r.model_id} ${r.base_url}`, cell: ({ row: { original: m } }) => <div className="max-w-xs font-mono text-xs"><div className="truncate" title={m.model_id}>{m.model_id}</div><div className="mt-0.5 truncate text-[11px] text-slate-500" title={m.base_url}>{m.base_url}</div></div> },
    { id: 'auth', header: t('认证头 / 网关', 'Auth Header / Gateway'), accessorFn: (r) => `${r.header_name} ${r.gateway_name}`, cell: ({ row: { original: m } }) => <div className="whitespace-nowrap font-mono text-[11px] text-slate-600 dark:text-zinc-300"><div>{m.header_name}{m.header_prefix ? ` (${m.header_prefix.trim()})` : ''}</div><div className="text-slate-400">{m.gateway_name}</div></div> },
    {
      id: 'limits', header: t('规格 / 单价', 'Limits / Price'), accessorFn: (r) => r.context_window,
      cell: ({ row: { original: m } }) => {
        const hasPrice = (m.input_price_per_1m ?? 0) > 0 || (m.output_price_per_1m ?? 0) > 0;
        const cur = m.price_currency === 'USD' ? '$' : '¥';
        return (
          <div className="whitespace-nowrap font-mono text-[11px]">
            <div className="text-slate-700 dark:text-zinc-300">{Math.round(m.context_window / 1000)}k / {Math.round(m.max_tokens / 1000)}k</div>
            {hasPrice && <div className="mt-0.5 text-slate-400">{cur}{m.input_price_per_1m ?? 0} / {m.output_price_per_1m ?? 0} · 1M</div>}
          </div>
        );
      },
    },
    {
      id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
      cell: ({ row: { original: m } }) => !isAdmin && (!currentUser?.id || m.owner_id !== currentUser.id) ? <span className="text-[11px] text-slate-400">{t('平台只读', 'Read-only')}</span> : (
        <div className="flex flex-nowrap items-center gap-1.5">
          <Btn size="xs" onClick={() => { setMF({ id: m.id, name: m.name, protocol: (m.api_protocol as ModelProto) || 'openai-completions', baseURL: m.base_url, modelID: m.model_id, authMode: m.header_name?.toLowerCase() === 'x-api-key' ? 'x-api-key' : 'bearer', apiKey: '', gateway: m.gateway_name || defGW, ctxWin: String(m.context_window || 131072), maxTok: String(m.max_tokens || 16384), reasoning: m.reasoning, webSearch: Boolean(m.web_search), inputPrice: m.input_price_per_1m ? String(m.input_price_per_1m) : '', outputPrice: m.output_price_per_1m ? String(m.output_price_per_1m) : '', currency: m.price_currency === 'USD' ? 'USD' : 'CNY', isDefault: m.is_default, isShared: Boolean(m.is_shared) }); setModelModal(true); }}><Pencil className="h-3 w-3" /> {t('编辑', 'Edit')}</Btn>
          <Btn variant="danger" size="icon" title={t('删除', 'Delete')} onClick={() => void confirmDel(t('删除模型配置', 'Delete Model Config'), m.id, t('确认删除该模型配置？', 'Delete this model configuration?'), () => hubAPI.deleteModel(m.id), t('已删除模型配置 {id}', 'Deleted model config {id}', { id: m.id }))}><Trash2 className="h-3.5 w-3.5" /></Btn>
        </div>
      ),
    },
  ], [currentUser?.id, isAdmin, defGW, t]);

  const gwCols = useMemo<ColumnDef<AXGateway, unknown>[]>(() => {
    const parseRules = (g: AXGateway) => {
      const authHosts: Array<{ host: string; header: string }> = [], customEps: Array<{ url: string; ip?: string }> = [];
      let plainHttps = 0, plainHttp = 0, platformURL = '';
      for (const r of g.spec?.egress ?? []) {
        for (const [proto, rule] of [['https', r.https], ['http', r.http]] as const) {
          if (!rule) continue;
          const hdrs = rule.effects?.replaceHeaders ?? [], ports = rule.ports?.numbers ?? [], hosts = rule.hostnames ?? [];
          if (hdrs.length) hosts.forEach((h) => authHosts.push({ host: proto === 'http' ? `http://${h}` : `${h}${ports.length && ports[0] !== 443 ? `:${ports[0]}` : ''}`, header: `${hdrs[0].header || 'Auth'} (${(hdrs[0].prefix || '').trim() || 'Header'})` }));
          else if (ports.length) hosts.forEach((h) => {
            if (proto === 'http' && isPlatformBridgeHost(h, platformEp.host)) { platformURL = `http://${h}:${ports[0]}`; return; }
            ports.forEach((p) => customEps.push({ url: `${proto}://${h}:${p}`, ip: decodeIPAlias(h, aliasDomain) }));
          });
          else {
            hosts.forEach((h) => {
              if (proto === 'http' && isPlatformBridgeHost(h, platformEp.host)) { platformURL = `http://${h}`; return; }
              const ip = decodeIPAlias(h, aliasDomain);
              if (ip) customEps.push({ url: `${proto}://${h}`, ip });
            });
            if (proto === 'https') plainHttps += hosts.length;
            else plainHttp += hosts.filter((h) => !isPlatformBridgeHost(h, platformEp.host)).length;
          }
        }
      }
      return { authHosts, customEps, plainHttps, plainHttp, platformURL };
    };
    return [
      {
        id: 'name', header: t('网关名称', 'Gateway'), accessorFn: (r) => `${r.metadata.name} ${r.metadata.atespace || 'default'}`,
        cell: ({ row: { original: g } }) => (
          <div className="whitespace-nowrap">
            <div className="font-semibold text-slate-900 dark:text-zinc-100">{g.metadata.name}</div>
            <div className="mt-0.5 font-mono text-[11px] text-slate-400">{g.metadata.atespace || 'default'}</div>
          </div>
        ),
      },
      {
        id: 'auth', header: t('鉴权域名', 'Auth Hosts'), enableSorting: false,
        cell: ({ row: { original: g } }) => {
          const { authHosts } = parseRules(g);
          if (!authHosts.length) return <span className="text-xs text-slate-400">—</span>;
          return (
            <div className="space-y-0.5 font-mono text-xs text-slate-700 dark:text-zinc-200">
              {authHosts.slice(0, 2).map((a, i) => (
                <div key={`a${i}`} title={a.header} className="inline-flex items-center gap-1.5 whitespace-nowrap">
                  <KeyRound className="h-3 w-3 shrink-0 text-emerald-600 dark:text-emerald-400" />
                  <span>{a.host}</span>
                </div>
              ))}
              {authHosts.length > 2 && <div className="text-[11px] text-slate-400" title={authHosts.map((a) => a.host).join('\n')}>+{authHosts.length - 2}</div>}
            </div>
          );
        },
      },
      {
        id: 'rules', header: t('放行规则', 'Egress Rules'), enableSorting: false,
        cell: ({ row: { original: g } }) => {
          const { customEps, plainHttps, plainHttp, platformURL } = parseRules(g);
          return (
            <div className="min-w-0 space-y-1 text-[11px]">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-slate-600 dark:text-zinc-300">
                {platformURL ? (
                  <span title={platformURL} className="inline-flex items-center gap-1.5 font-medium text-slate-700 dark:text-zinc-200">
                    <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                    {t('控制面', 'Control Plane')}
                  </span>
                ) : (
                  <Badge tone="amber" title={t('缺少控制面地址，保存或创建实例时会自动补全', 'Missing control-plane egress; auto-added on save')}>
                    {t('待补全控制面', 'Control Plane Pending')}
                  </Badge>
                )}
                {plainHttps > 0 && (
                  <>
                    <span className="text-slate-300 dark:text-zinc-700">·</span>
                    <span className="font-mono text-slate-500 dark:text-zinc-400">HTTPS {plainHttps}</span>
                  </>
                )}
                {plainHttp > 0 && (
                  <>
                    <span className="text-slate-300 dark:text-zinc-700">·</span>
                    <span className="font-mono text-slate-500 dark:text-zinc-400">HTTP {plainHttp}</span>
                  </>
                )}
                {customEps.length > 0 && (
                  <>
                    <span className="text-slate-300 dark:text-zinc-700">·</span>
                    <span className="text-slate-500 dark:text-zinc-400">{t('自定义端点 {n}', '{n} custom', { n: customEps.length })}</span>
                  </>
                )}
              </div>
              {customEps.length > 0 && (
                <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[11px]">
                  {customEps.slice(0, 2).map((ep, i) => (
                    <button
                      key={`c${i}`}
                      type="button"
                      title={ep.ip ? t('点击复制：{url} -> {ip}', 'Click to copy: {url} -> {ip}', { url: ep.url, ip: ep.ip }) : t('点击复制：{url}', 'Click to copy: {url}', { url: ep.url })}
                      onClick={() => { navigator.clipboard?.writeText(ep.url).catch(() => {}); onNotify(t('已复制 {url}', 'Copied {url}', { url: ep.url }), 'ok'); }}
                      className="max-w-[260px] truncate text-left text-blue-600 hover:underline dark:text-blue-400"
                    >
                      {ep.url}
                    </button>
                  ))}
                  {customEps.length > 2 && (
                    <span className="text-slate-400" title={customEps.map((e) => e.ip ? `${e.url} (${e.ip})` : e.url).join('\n')}>
                      +{customEps.length - 2}
                    </span>
                  )}
                </div>
              )}
            </div>
          );
        },
      },
      ...(canManageGW ? [{
        id: 'actions', header: t('操作', 'Actions'), enableSorting: false,
        cell: ({ row: { original: g } }) => (
          <div className="flex flex-nowrap items-center gap-1.5">
            <Btn size="xs" onClick={() => { setGF(parseGWForm(g, extraDefaults, defAIHost, defSecret, platformEp.host, platformEp.url)); setGwModal(true); }}><Pencil className="h-3 w-3" /> {t('编辑', 'Edit')}</Btn>
            <Btn variant="danger" size="icon" title={t('删除网关', 'Delete gateway')} onClick={() => void confirmDel(t('删除出网网关', 'Delete Egress Gateway'), g.metadata.name, t('删除后依赖该网关的新建实例将无法出网。', 'New instances relying on this gateway will lose egress access.'), () => hubAPI.deleteGateway(g.metadata.name), t('已删除网关 {name}', 'Deleted gateway {name}', { name: g.metadata.name }))}><Trash2 className="h-3.5 w-3.5" /></Btn>
          </div>
        ),
      } as ColumnDef<AXGateway, unknown>] : []),
    ];
  }, [canManageGW, aliasDomain, extraDefaults, defAIHost, defSecret, platformEp, onNotify, t]);

  const effectiveGWRules = useMemo(() => {
    const authRules: Array<{ tag: string; target: string; detail: string }> = [];
    const authHostSet = new Set<string>();
    const addAuthHost = (raw: string) => {
      const parsed = parseExtraPreviewTarget(raw, aliasDomain);
      if (parsed.length) authHostSet.add(parsed[0].host.toLowerCase());
    };
    if (gf.host.trim()) {
      addAuthHost(gf.host);
      authRules.push({ tag: 'AI', target: gf.host.trim(), detail: gf.secret.trim() || (gf.key.trim() ? `${gf.name.trim() || defGW}-creds` : defSecret) });
    }
    if (gf.gitHost.trim()) {
      addAuthHost(gf.gitHost);
      authRules.push({ tag: 'Git', target: gf.gitHost.trim(), detail: `${gf.gitMode} · ${gf.gitSecret.trim() || `${gf.name.trim() || defGW}-git-creds`}` });
    }
    for (const p of gf.preservedAuth) {
      authHostSet.add(p.host.toLowerCase());
      const hp = p.proto === 'http' ? `http://${p.host}${p.port ? `:${p.port}` : ''}` : `${p.host}${p.port ? `:${p.port}` : ''}`;
      authRules.push({ tag: 'Model/MCP', target: hp, detail: `${p.header}${p.prefix.trim() ? ` (${p.prefix.trim()})` : ''}${p.secret ? ` · ${p.secret}` : ''}` });
    }

    const customEps: Array<{ url: string; ip?: string }> = [];
    const seenCustomEp = new Set<string>();
    const httpsHosts: Array<{ host: string; source: HostSource }> = [];
    const httpHosts: Array<{ host: string; source: HostSource }> = [];
    const seenHttps = new Set<string>(), seenHttp = new Set<string>();

    const pushCustomEp = (url: string, ip?: string) => {
      const k = url.toLowerCase();
      if (!seenCustomEp.has(k)) { seenCustomEp.add(k); customEps.push({ url, ip }); }
    };
    const pushHttps = (host: string, source: HostSource) => {
      const k = host.toLowerCase();
      if (!k || authHostSet.has(k) || seenHttps.has(k)) return;
      seenHttps.add(k); httpsHosts.push({ host, source });
    };
    const pushHttp = (host: string, source: HostSource) => {
      const k = host.toLowerCase();
      if (!k || seenHttp.has(k)) return;
      seenHttp.add(k); httpHosts.push({ host, source });
    };

    for (const raw of gf.extra.split(/[\n,]+/).map((s) => s.trim()).filter(Boolean)) {
      for (const item of parseExtraPreviewTarget(raw, aliasDomain)) {
        if (item.port) {
          pushCustomEp(`${item.proto}://${item.host}:${item.port}`, item.ip);
        } else {
          if (item.ip) pushCustomEp(`${item.proto}://${item.host}`, item.ip);
          if (item.proto === 'https') pushHttps(item.host, 'custom');
          else pushHttp(item.host, 'custom');
        }
      }
    }
    if (gf.allowDevNet) {
      for (const h of extraDefaults) { pushHttps(h, 'platform'); pushHttp(h, 'platform'); }
      for (const h of DEV_HTTPS) pushHttps(h, 'dev');
      for (const h of DEV_HTTP) pushHttp(h, 'dev');
    }
    const totalCount = authRules.length + (gf.allowPlatform ? 1 : 0) + customEps.length + httpsHosts.length + httpHosts.length;
    return { authRules, customEps, httpsHosts, httpHosts, totalCount };
  }, [gf, extraDefaults, aliasDomain, defGW, defSecret]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <header className="shrink-0 border-b border-slate-200 bg-white px-7 pt-4 dark:border-zinc-800 dark:bg-zinc-950">
        <h1 className="text-[17px] font-semibold tracking-tight">{t('模型与出网网关', 'Models & Gateways')}</h1>
        <Tabs variant="underline" value={tab} onChange={setTab} items={[
          { id: 'models', label: t('模型', 'Models'), badge: models.length },
          { id: 'gw', label: t('出网网关', 'Egress Gateways'), badge: gateways.length },
        ]} />
      </header>

      <div className="flex-1 overflow-y-auto px-7 py-6">

        {tab === 'models' && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SearchInput value={modelSearch} onChange={setModelSearch} placeholder={t('搜索模型', 'Search models')} className="w-full max-w-xs" />
              <Btn variant="primary" onClick={() => { setMF(initModel()); setModelModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增模型', 'Add Model')}</Btn>
            </div>
            <DataTable data={models} columns={modelCols} globalFilter={modelSearch} emptyText={t('暂无模型配置', 'No model configs yet')} />
            <Modal open={modelModal} wide title={mf.id ? t('编辑模型配置 · {id}', 'Edit Model Config · {id}', { id: mf.id }) : t('新增模型配置', 'Add Model Config')} onClose={() => setModelModal(false)} footer={<><Btn onClick={() => setModelModal(false)}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" disabled={mSaving} onClick={() => void handleSaveModel()}>{mSaving ? t('保存中...', 'Saving...') : t('保存模型配置', 'Save Model')}</Btn></>}>
              <div className="space-y-4">
                <div className="flex flex-wrap justify-end gap-2">{MODEL_PRESETS.map((p) => <button key={p.label} type="button" onClick={() => patchM({ ...p.patch, baseURL: defBaseURL })} className={`rounded-lg border px-2.5 py-1 text-xs font-medium ${p.cls}`}>{p.label}</button>)}</div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                  <Field label={t('配置 ID', 'Config ID')}><input value={mf.id} onChange={(e) => patchM({ id: e.target.value })} placeholder="claude-sonnet" className={`${CLS.input} font-mono`} /></Field>
                  <Field label={t('名称', 'Name')}><input value={mf.name} onChange={(e) => patchM({ name: e.target.value })} placeholder="Claude Sonnet 4.5" className={CLS.input} /></Field>
                  <Field label={t('协议', 'Protocol')}>
                    <Select
                      value={mf.protocol}
                      searchable={false}
                      onChange={(next) => { patchM({ protocol: next, authMode: next === 'anthropic-messages' ? 'x-api-key' : 'bearer', ...(next === 'anthropic-messages' ? { ctxWin: '200000' } : {}) }); }}
                      options={[
                        { value: 'anthropic-messages' as ModelProto, label: 'Anthropic Messages' },
                        { value: 'openai-completions' as ModelProto, label: 'OpenAI Completions' },
                        { value: 'openai-responses' as ModelProto, label: 'OpenAI Responses' },
                      ]}
                    />
                  </Field>
                </div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  <Field label="Base URL"><input value={mf.baseURL} onChange={(e) => patchM({ baseURL: e.target.value })} placeholder={defBaseURL} className={`${CLS.input} font-mono`} /></Field>
                  <Field label="Model ID"><input value={mf.modelID} onChange={(e) => patchM({ modelID: e.target.value })} placeholder={mf.protocol === 'anthropic-messages' ? 'claude-sonnet-4-5' : 'gpt-4o-mini'} className={`${CLS.input} font-mono`} /></Field>
                </div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                  <Field label={t('认证方式', 'Auth Mode')}>
                    <Select
                      value={mf.authMode}
                      searchable={false}
                      onChange={(authMode) => patchM({ authMode })}
                      options={[
                        { value: 'x-api-key' as const, label: 'x-api-key' },
                        { value: 'bearer' as const, label: 'Bearer Token' },
                      ]}
                    />
                  </Field>
                  <Field label="API Key"><input type="password" value={mf.apiKey} onChange={(e) => patchM({ apiKey: e.target.value })} placeholder={t('留空沿用已有密钥', 'Leave blank to keep existing key')} className={CLS.input} /></Field>
                  <Field label={t('关联网关', 'Gateway')}><GatewaySelect value={mf.gateway} onChange={(gateway) => patchM({ gateway })} gateways={gateways} fallback={defGW} /></Field>
                </div>
                <div className="flex flex-wrap items-end justify-between gap-3 border-t border-slate-100 pt-3 dark:border-zinc-800">
                  <div className="flex flex-wrap items-center gap-4">
                    <Field label="Context Window" className="w-28"><input type="number" min={1024} value={mf.ctxWin} placeholder="131072" onChange={(e) => patchM({ ctxWin: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                    <Field label="Max Tokens" className="w-28"><input type="number" min={256} value={mf.maxTok} placeholder="16384" onChange={(e) => patchM({ maxTok: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                    <Checkbox checked={mf.reasoning} onChange={(reasoning) => patchM({ reasoning })} label="Reasoning" className="pt-4" />
                    <Checkbox checked={mf.webSearch} onChange={(webSearch) => patchM({ webSearch })} label={t('支持联网搜索', 'Supports Web Search')} title={t('标识该模型 / AI 网关渠道支持原生联网搜索；具体是否开启由各 Agent 实例单独控制', 'Marks this model / AI gateway as supporting native web search; individual Agent instances control whether to enable it')} className="pt-4" />
                    <Checkbox checked={mf.isDefault} onChange={(isDefault) => patchM({ isDefault })} label={t('设为默认', 'Set as Default')} className="pt-4" />
                    {isAdmin && <Checkbox checked={mf.isShared} onChange={(isShared) => patchM({ isShared })} label={t('平台共享', 'Platform Shared')} className="pt-4" />}
                  </div>
                  <div className="grid grid-cols-3 gap-2.5 rounded-lg border border-slate-200 bg-slate-50/70 p-2.5 dark:border-zinc-800 dark:bg-zinc-950/60">
                    <Field label={t('输入单价（每 1M Tokens）', 'Input Price (per 1M Tokens)')}><input type="number" min="0" step="0.01" value={mf.inputPrice} onChange={(e) => patchM({ inputPrice: e.target.value })} placeholder={t('例如 2.0', 'e.g. 2.0')} className={`${CLS.input} font-mono`} /></Field>
                    <Field label={t('输出单价（每 1M Tokens）', 'Output Price (per 1M Tokens)')}><input type="number" min="0" step="0.01" value={mf.outputPrice} onChange={(e) => patchM({ outputPrice: e.target.value })} placeholder={t('例如 8.0', 'e.g. 8.0')} className={`${CLS.input} font-mono`} /></Field>
                    <Field label={t('计价币种', 'Currency')}>
                      <Select
                        value={mf.currency}
                        searchable={false}
                        onChange={(currency) => patchM({ currency })}
                        options={[
                          { value: 'CNY' as const, label: t('CNY (¥ 人民币)', 'CNY (¥)') },
                          { value: 'USD' as const, label: t('USD ($ 美元)', 'USD ($)') },
                        ]}
                      />
                    </Field>
                  </div>
                </div>
              </div>
            </Modal>
          </div>
        )}

        {tab === 'gw' && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SearchInput value={gwSearch} onChange={setGwSearch} placeholder={t('搜索网关', 'Search gateways')} className="w-full max-w-xs" />
              {canManageGW ? <Btn variant="primary" onClick={() => { setGF(initGW()); setGwModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增网关', 'Add Gateway')}</Btn> : <span className="text-xs text-slate-400">{t('只读', 'Read-only')}</span>}
            </div>
            <DataTable data={gateways} columns={gwCols} globalFilter={gwSearch} emptyText={t('暂无网关', 'No gateways yet')} />
            <Modal open={canManageGW && gwModal} wide title={gf.editing ? t('编辑出网网关 · {name}', 'Edit Egress Gateway · {name}', { name: gf.editing }) : t('新增出网网关', 'Add Egress Gateway')} onClose={() => setGwModal(false)} footer={<><Btn onClick={() => setGwModal(false)}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" onClick={() => void handleSaveGW()}>{t('保存配置', 'Save Config')}</Btn></>}>
              <div className="space-y-5">
                <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
                  <div className="space-y-3">
                    <h3 className="text-sm font-semibold">{t('AI 出网', 'AI Egress')}</h3>
                    <div className="grid grid-cols-2 gap-3">
                      <Field label={t('网关名称', 'Gateway Name')}><input value={gf.name} disabled={Boolean(gf.editing)} onChange={(e) => patchG({ name: e.target.value })} placeholder={t('例如: {gw}', 'e.g. {gw}', { gw: defGW })} className={CLS.input} /></Field>
                      <Field label={t('AI 目标域名', 'AI Target Host')}><input value={gf.host} onChange={(e) => patchG({ host: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                      <Field label="AI K8s Secret"><input value={gf.secret} onChange={(e) => patchG({ secret: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                      <Field label={t('更新 API Key（可选）', 'Update API Key (optional)')}><input type="password" value={gf.key} onChange={(e) => patchG({ key: e.target.value })} placeholder={t('留空沿用当前密钥', 'Leave blank to keep current key')} className={CLS.input} /></Field>
                    </div>
                  </div>
                  <div className="space-y-3 border-t border-slate-100 pt-4 lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6 dark:border-zinc-800">
                    <h3 className="flex items-center gap-1.5 text-sm font-semibold"><GitBranch className="h-4 w-4 text-blue-600" /> {t('Git 凭证（可选）', 'Git Credentials (optional)')}</h3>
                    <div className="grid grid-cols-2 gap-3">
                      <Field label={t('Git 域名', 'Git Host')}><input value={gf.gitHost} onChange={(e) => patchG({ gitHost: e.target.value })} placeholder="gitlab.company.com" className={`${CLS.input} font-mono`} /></Field>
                      <Field label={t('认证方式', 'Auth Mode')}>
                        <Select
                          value={gf.gitMode}
                          searchable={false}
                          onChange={(gitMode) => patchG({ gitMode })}
                          options={[
                            { value: 'basic' as GitMode, label: 'HTTP Basic' },
                            { value: 'bearer' as GitMode, label: 'Bearer Token' },
                            { value: 'private-token' as GitMode, label: 'PRIVATE-TOKEN' },
                          ]}
                        />
                      </Field>
                      <Field label={t('用户名', 'Username')}><input value={gf.gitUser} onChange={(e) => patchG({ gitUser: e.target.value })} placeholder="oauth2" className={`${CLS.input} font-mono`} /></Field>
                      <Field label="Access Token"><input type="password" value={gf.gitToken} onChange={(e) => patchG({ gitToken: e.target.value })} placeholder={t('留空沿用已有 Secret', 'Leave blank to keep existing Secret')} className={CLS.input} /></Field>
                    </div>
                    <Field label={t('Git Secret（可选）', 'Git Secret (optional)')}><input value={gf.gitSecret} onChange={(e) => patchG({ gitSecret: e.target.value })} placeholder={`${gf.name || defGW}-git-creds`} className={`${CLS.input} font-mono`} /></Field>
                  </div>
                </div>

                <div className="space-y-3 border-t border-slate-100 pt-4 dark:border-zinc-800">
                  <Field
                    label={t('自定义额外放行地址', 'Custom Extra Allowed Hosts')}
                    hint={t('每行一个（也支持逗号分隔）：支持域名、http://域名、host:port、IPv4 或 alias=IPv4', 'One per line (or comma-separated): domain, http://domain, host:port, IPv4, or alias=IPv4')}
                  >
                    <textarea rows={3} value={gf.extra} onChange={(e) => patchG({ extra: e.target.value })} placeholder={t('例如:\ninternal.example.com\nhttp://10.0.0.10:8080', 'e.g.\ninternal.example.com\nhttp://10.0.0.10:8080')} className={`${CLS.textarea} font-mono`} />
                  </Field>
                  <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
                    <Checkbox
                      checked={gf.allowPlatform}
                      onChange={(allowPlatform) => patchG({ allowPlatform })}
                      label={
                        <span className="inline-flex flex-wrap items-center gap-1.5">
                          <span>{t('放行平台控制面', 'Allow Control Plane')}</span>
                          <span className="font-mono text-[11px] text-slate-500 dark:text-zinc-400">({gf.platformRuleURL})</span>
                          {gf.editing && !gf.hadPlatformRule && gf.allowPlatform && <Badge tone="amber">{t('保存时自动补全', 'Auto-add on save')}</Badge>}
                        </span>
                      }
                    />
                    <Checkbox
                      checked={gf.allowDevNet}
                      onChange={(allowDevNet) => patchG({ allowDevNet })}
                      label={t('默认开发网络放行（PyPI / npm / GitHub / Debian / 平台默认域名）', 'Default Dev Network (PyPI / npm / GitHub / Debian / Platform defaults)')}
                    />
                  </div>
                </div>

                <div className={`${CLS.subcard} space-y-3`}>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-zinc-100">
                      <Globe className="h-3.5 w-3.5 text-blue-600 dark:text-blue-400" />
                      <span>{t('全部生效放行规则', 'All Effective Egress Rules')}</span>
                      <Badge tone="blue" mono>{effectiveGWRules.totalCount}</Badge>
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-[10.5px] text-slate-500 dark:text-zinc-400">
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-blue-500" />{t('自定义', 'Custom')}</span>
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-indigo-500" />{t('平台默认', 'Platform')}</span>
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-slate-400" />{t('开发默认', 'Dev Default')}</span>
                    </div>
                  </div>

                  {effectiveGWRules.authRules.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                        {t('凭证注入规则（{count}）', 'Auth Header Injection ({count})', { count: effectiveGWRules.authRules.length })}
                        {gf.preservedAuth.length > 0 && <span className="ml-1.5 text-[10.5px] text-slate-400 dark:text-zinc-500">{t('· 模型 / MCP 规则保存时自动保留', '· Model / MCP rules auto-preserved on save')}</span>}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.authRules.map((a, i) => (
                          <Badge key={`ar-${i}`} tone="emerald" mono title={a.detail}>
                            <KeyRound className="h-3 w-3" />
                            <span>{a.tag}: {a.target}</span>
                            {a.detail && <span className="opacity-70">({a.detail})</span>}
                          </Badge>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">{t('平台控制面通信', 'Control Plane Bridge')}</div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      {gf.allowPlatform ? (
                        <Badge tone="indigo" mono><Server className="h-3 w-3" /> {gf.platformRuleURL}</Badge>
                      ) : (
                        <Badge tone="amber">{t('已关闭（沙箱将无法回连控制面）', 'Disabled (sandboxes cannot connect back to control plane)')}</Badge>
                      )}
                    </div>
                  </div>

                  {effectiveGWRules.customEps.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                        {t('自定义端口 / IP 映射（{count}）', 'Custom Ports & IP Aliases ({count})', { count: effectiveGWRules.customEps.length })}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.customEps.map((ep, i) => (
                          <button
                            key={`ep-${i}`}
                            type="button"
                            onClick={() => { navigator.clipboard?.writeText(ep.url).catch(() => {}); onNotify(t('已复制沙箱访问地址 {url}', 'Copied sandbox URL {url}', { url: ep.url }), 'ok'); }}
                            className="inline-flex items-center gap-1 rounded-md border border-sky-200 bg-sky-50 px-2 py-0.5 font-mono text-[11px] text-sky-700 hover:bg-sky-100 dark:border-sky-500/30 dark:bg-sky-500/15 dark:text-sky-300"
                          >
                            {ep.url}{ep.ip && <span className="text-[10px] opacity-75">({ep.ip})</span>}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                      {t('HTTPS 放行域名（{count}）', 'Allowed HTTPS Hosts ({count})', { count: effectiveGWRules.httpsHosts.length })}
                    </div>
                    {effectiveGWRules.httpsHosts.length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.httpsHosts.map((item) => (
                          <span
                            key={`https-${item.host}`}
                            className={`rounded-md border px-2 py-0.5 font-mono text-[11px] ${
                              item.source === 'custom'
                                ? 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300'
                                : item.source === 'platform'
                                  ? 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300'
                                  : 'border-slate-200 bg-white text-slate-600 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300'
                            }`}
                          >
                            {item.host}
                          </span>
                        ))}
                      </div>
                    ) : (
                      <div className="text-[11px] text-slate-400 dark:text-zinc-500">{t('无额外 HTTPS 域名', 'No plain HTTPS hosts')}</div>
                    )}
                  </div>

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-slate-500 dark:text-zinc-400">
                      {t('HTTP 放行域名（{count}）', 'Allowed HTTP Hosts ({count})', { count: effectiveGWRules.httpHosts.length })}
                    </div>
                    {effectiveGWRules.httpHosts.length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.httpHosts.map((item) => (
                          <span
                            key={`http-${item.host}`}
                            className={`rounded-md border px-2 py-0.5 font-mono text-[11px] ${
                              item.source === 'custom'
                                ? 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-500/30 dark:bg-blue-500/15 dark:text-blue-300'
                                : item.source === 'platform'
                                  ? 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300'
                                  : 'border-slate-200 bg-white text-slate-600 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-300'
                            }`}
                          >
                            {item.host}
                          </span>
                        ))}
                      </div>
                    ) : (
                      <div className="text-[11px] text-slate-400 dark:text-zinc-500">{t('无额外 HTTP 域名', 'No plain HTTP hosts')}</div>
                    )}
                  </div>

                  {gf.editing && gf.rawEgress && gf.rawEgress.length > 0 && (
                    <details className="border-t border-slate-200/80 pt-2 dark:border-zinc-800">
                      <summary className="cursor-pointer select-none text-[11px] font-medium text-slate-500 hover:text-slate-700 dark:text-zinc-400 dark:hover:text-zinc-200">
                        {t('查看网关当前原始 Egress JSON（{count} 条规则）', 'View Current Raw Egress JSON ({count} rules)', { count: gf.rawEgress.length })}
                      </summary>
                      <pre className="mt-2 max-h-56 overflow-auto rounded-lg border border-slate-200 bg-white p-2.5 font-mono text-[11px] leading-relaxed text-slate-700 dark:border-zinc-800 dark:bg-zinc-950 dark:text-zinc-300">
                        {JSON.stringify(gf.rawEgress, null, 2)}
                      </pre>
                    </details>
                  )}
                </div>
              </div>
            </Modal>
          </div>
        )}
      </div>
    </div>
  );
}
