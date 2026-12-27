import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { CheckCircle2, Cpu, GitBranch, Globe, KeyRound, Loader2, Pencil, Plus, Server, Trash2, XCircle, Zap } from 'lucide-react';
import { useConfirm } from '../components/ConfirmDialog';
import { DataTable } from '../components/DataTable';
import { AdvancedSection, Badge, Btn, Checkbox, CLS, EmptyState, Field, GatewaySelect, Modal, PageHeader, SearchInput, Select, Tabs } from '../components/ui';
import { hubAPI } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { AXGateway, ModelConfig, ModelTestResult, SystemInfo, User } from '../types/api';

export type PlatformTab = 'models' | 'gw';

type ModelProto = 'openai-completions' | 'anthropic-messages' | 'openai-responses';
type ReasoningEffort = '' | 'none' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh';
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

const DEV_HTTPS = ['pypi.org', 'files.pythonhosted.org', 'pypi.tuna.tsinghua.edu.cn', 'mirrors.aliyun.com', 'mirrors.cloud.aliyuncs.com', 'registry.npmjs.org', 'registry.npmmirror.com', 'cdn.npmmirror.com', 'npmmirror.com', 'github.com', 'api.github.com', '*.githubusercontent.com', 'deb.debian.org', 'security.debian.org', 'archive.ubuntu.com', 'security.ubuntu.com'];
const DEV_HTTP = ['deb.debian.org', 'security.debian.org', 'archive.ubuntu.com', 'security.ubuntu.com', 'mirrors.aliyun.com', 'mirrors.cloud.aliyuncs.com', 'pypi.tuna.tsinghua.edu.cn', 'registry.npmmirror.com', 'cdn.npmmirror.com'];
const MODEL_PRESETS = [
  { label: 'Anthropic', cls: 'border-violet-200/90 bg-violet-50/80 text-violet-700 hover:bg-violet-100/80 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300', patch: { name: 'Claude Sonnet', protocol: 'anthropic-messages' as ModelProto, modelID: 'claude-sonnet-4-5', authMode: 'x-api-key' as const, ctxWin: '200000', maxTok: '16384', reasoning: true } },
  { label: 'OpenAI Responses', cls: 'border-indigo-200/90 bg-indigo-50/80 text-indigo-700 hover:bg-indigo-100/80 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300', patch: { name: 'OpenAI Responses', protocol: 'openai-responses' as ModelProto, modelID: 'gpt-5', authMode: 'bearer' as const, ctxWin: '200000', maxTok: '16384', reasoning: true } },
  { label: 'OpenAI Chat', cls: 'border-zinc-200/90 bg-zinc-50 text-zinc-700 hover:bg-zinc-100 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200', patch: { name: 'OpenAI', protocol: 'openai-completions' as ModelProto, modelID: 'gpt-4o-mini', authMode: 'bearer' as const, ctxWin: '131072', maxTok: '16384', reasoning: true } },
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
  tab: controlledTab, onTabChange,
  onRefresh, onNotify,
}: {
  models: ModelConfig[]; gateways: AXGateway[];
  sysInfo: SystemInfo | null; currentUser: User | null; tenantRole?: string;
  tab?: PlatformTab; onTabChange?: (next: PlatformTab) => void;
  onRefresh: () => void;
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

  const [innerTab, setInnerTab] = useState<PlatformTab>(() => {
    const s = localStorage.getItem('apex_platform_tab');
    return s === 'models' || s === 'gw' ? s : 'models';
  });
  const tab = controlledTab ?? innerTab;
  const setTab = (next: PlatformTab) => {
    setInnerTab(next);
    onTabChange?.(next);
  };
  const [modelSearch, setModelSearch] = useState(''), [gwSearch, setGwSearch] = useState('');
  const [modelModal, setModelModal] = useState(false), [modelDirty, setModelDirty] = useState(false);
  const [gwModal, setGwModal] = useState(false), [gwDirty, setGwDirty] = useState(false), [gwModalTab, setGwModalTab] = useState<'config' | 'rules'>('config'), [mSaving, setMSaving] = useState(false);
  const [mEditingID, setMEditingID] = useState<string | null>(null), [mShowAdv, setMShowAdv] = useState(false);
  const [mTesting, setMTesting] = useState(false), [mTestRes, setMTestRes] = useState<ModelTestResult | null>(null);
  const [testingID, setTestingID] = useState<string | null>(null);
  const [rowTestResults, setRowTestResults] = useState<Record<string, ModelTestResult>>({});

  const initModel = () => ({ id: '', name: '', protocol: 'anthropic-messages' as ModelProto, baseURL: defBaseURL, modelID: '', authMode: 'x-api-key' as 'bearer' | 'x-api-key', apiKey: '', gateway: gateways[0]?.metadata.name || defGW, ctxWin: '200000', maxTok: '16384', reasoning: true, reasoningEffort: '' as ReasoningEffort, webSearch: false, inputPrice: '', outputPrice: '', currency: 'CNY' as 'CNY' | 'USD', isDefault: false, isShared: isAdmin });
  const initGW = (): GWFormState => ({
    editing: null, name: '', host: defAIHost, secret: defSecret, key: '', extra: '',
    gitHost: '', gitUser: 'oauth2', gitToken: '', gitSecret: '', gitMode: 'basic',
    allowPlatform: true, hadPlatformRule: false, platformRuleURL: platformEp.url, allowDevNet: true, preservedAuth: [], rawEgress: undefined,
  });
  const [mf, setMF] = useState(initModel), [gf, setGF] = useState<GWFormState>(initGW);
  const patchM = (p: Partial<typeof mf>) => {
    setModelDirty(true);
    if ('id' in p || 'protocol' in p || 'baseURL' in p || 'modelID' in p || 'authMode' in p || 'apiKey' in p || 'reasoningEffort' in p) {
      setMTestRes(null);
    }
    setMF((prev) => ({ ...prev, ...p }));
  };
  const patchG = (p: Partial<GWFormState>) => { setGwDirty(true); setGF((prev) => ({ ...prev, ...p })); };

  const closeModelModal = async () => {
    if (mSaving) return;
    if (modelDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭弹窗后，当前模型配置修改不会保存。', 'Your current model configuration edits will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setModelDirty(false);
    setModelModal(false);
  };

  const closeGWModal = async () => {
    if (gwDirty && !(await confirm({
      title: t('放弃未保存的修改？', 'Discard unsaved changes?'),
      description: t('关闭弹窗后，当前出网网关配置修改不会保存。', 'Your current gateway edits will not be saved.'),
      confirmText: t('放弃并关闭', 'Discard'),
    }))) return;
    setGwDirty(false);
    setGwModal(false);
  };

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
    if (!mf.baseURL.trim() || !mf.modelID.trim()) return onNotify(t('请填写 Base URL 和 Model ID', 'Please fill in Base URL and Model ID'), 'err');
    setMSaving(true);
    try {
      const explicitID = (mEditingID || mf.id).trim();
      const saved = await hubAPI.upsertModel({
        ...(explicitID ? { id: explicitID } : {}),
        name: mf.name.trim() || mf.modelID.trim(), api_protocol: mf.protocol, base_url: mf.baseURL.trim(),
        model_id: mf.modelID.trim(), gateway_name: mf.gateway.trim() || defGW, auth_header_mode: mf.authMode, api_key: mf.apiKey.trim(),
        context_window: Math.max(1024, Number.parseInt(mf.ctxWin, 10) || 131072), max_tokens: Math.max(256, Number.parseInt(mf.maxTok, 10) || 16384), reasoning: mf.reasoning, reasoning_effort: mf.reasoningEffort, web_search: mf.webSearch,
        input_price_per_1m: Number(mf.inputPrice) || 0, output_price_per_1m: Number(mf.outputPrice) || 0,
        price_currency: mf.currency, is_default: mf.isDefault, is_shared: isAdmin ? mf.isShared : false,
      });
      const savedID = saved?.id || explicitID;
      if (mTestRes && savedID) {
        setRowTestResults((prev) => ({ ...prev, [savedID]: mTestRes }));
      }
      setModelModal(false); onNotify(t('模型 {name} 已保存', 'Model {name} saved', { name: saved?.name || mf.name.trim() || mf.modelID.trim() }), 'ok'); onRefresh();
    } catch (err) { onNotify(t('保存模型配置失败: {err}', 'Failed to save model config: {err}', { err: (err as Error).message }), 'err'); } finally { setMSaving(false); }
  };

  const handleTestSavedModel = useCallback(async (m: ModelConfig) => {
    setTestingID(m.id);
    try {
      const res = await hubAPI.testModel({ id: m.id });
      setRowTestResults((prev) => ({ ...prev, [m.id]: res }));
      if (res.ok) {
        onNotify(t('模型 {name} 测试通过，耗时 {ms}ms', 'Model {name} passed in {ms}ms', { name: m.name || m.id, ms: res.latency_ms }), 'ok');
      } else {
        onNotify(t('模型 {name} 测试失败: {err}', 'Model {name} test failed: {err}', { name: m.name || m.id, err: res.error || t('未知错误', 'Unknown error') }), 'err');
      }
    } catch (err) {
      const msg = (err as Error).message;
      setRowTestResults((prev) => ({ ...prev, [m.id]: { ok: false, model_id: m.model_id, api_protocol: m.api_protocol, base_url: m.base_url, latency_ms: 0, error: msg } }));
      onNotify(t('模型 {name} 测试失败: {err}', 'Model {name} test failed: {err}', { name: m.name || m.id, err: msg }), 'err');
    } finally {
      setTestingID(null);
    }
  }, [onNotify, t]);

  const handleTestDraftModel = async () => {
    if (!mf.baseURL.trim() || !mf.modelID.trim()) {
      return onNotify(t('请填写 Base URL 和 Model ID 后再测试', 'Please enter Base URL and Model ID before testing'), 'err');
    }
    setMTesting(true);
    setMTestRes(null);
    try {
      const payload: Record<string, unknown> = {
        api_protocol: mf.protocol,
        base_url: mf.baseURL.trim(),
        model_id: mf.modelID.trim(),
        auth_header_mode: mf.authMode,
      };
      if (mf.id.trim()) payload.id = mf.id.trim();
      if (mf.apiKey.trim()) payload.api_key = mf.apiKey.trim();
      if (mf.reasoningEffort) payload.reasoning_effort = mf.reasoningEffort;
      const res = await hubAPI.testModel(payload);
      setMTestRes(res);
      if (mf.id.trim()) {
        const currentID = mf.id.trim();
        setRowTestResults((prev) => ({ ...prev, [currentID]: res }));
      }
      if (res.ok) {
        onNotify(t('模型测试通过，耗时 {ms}ms', 'Model test passed in {ms}ms', { ms: res.latency_ms }), 'ok');
      } else {
        onNotify(t('模型测试失败: {err}', 'Model test failed: {err}', { err: res.error || t('未知错误', 'Unknown error') }), 'err');
      }
    } catch (err) {
      const msg = (err as Error).message;
      setMTestRes({ ok: false, model_id: mf.modelID.trim(), api_protocol: mf.protocol, base_url: mf.baseURL.trim(), latency_ms: 0, error: msg });
      onNotify(t('模型测试失败: {err}', 'Model test failed: {err}', { err: msg }), 'err');
    } finally {
      setMTesting(false);
    }
  };

  const confirmDel = async (title: string, target: string, description: string, fn: () => Promise<unknown>, okMsg: string, confirmText?: string, requireInput?: string) => {
    if (!(await confirm({ title, target, description, confirmText, requireInput }))) return;
    try { await fn(); onNotify(okMsg, 'ok'); onRefresh(); } catch (err) { onNotify(t('操作失败: {err}', 'Operation failed: {err}', { err: (err as Error).message }), 'err'); }
  };

  const modelCols = useMemo<ColumnDef<ModelConfig, unknown>[]>(() => {
    const protoLabel = (p: string) =>
      p === 'anthropic-messages' ? 'Anthropic' : p === 'openai-responses' ? 'OpenAI Responses' : 'OpenAI Chat';
    const openModel = (m: ModelConfig) => {
      setMEditingID(m.id);
      setMShowAdv(false);
      setModelDirty(false);
      setMTestRes(rowTestResults[m.id] ?? null);
      setMF({
        id: m.id, name: m.name, protocol: (m.api_protocol as ModelProto) || 'openai-completions',
        baseURL: m.base_url, modelID: m.model_id,
        authMode: m.header_name?.toLowerCase() === 'x-api-key' ? 'x-api-key' : 'bearer',
        apiKey: '', gateway: m.gateway_name || defGW,
        ctxWin: String(m.context_window || 131072), maxTok: String(m.max_tokens || 16384),
        reasoning: m.reasoning, reasoningEffort: ((m.reasoning_effort || '') as ReasoningEffort), webSearch: Boolean(m.web_search),
        inputPrice: m.input_price_per_1m ? String(m.input_price_per_1m) : '',
        outputPrice: m.output_price_per_1m ? String(m.output_price_per_1m) : '',
        currency: m.price_currency === 'USD' ? 'USD' : 'CNY',
        isDefault: m.is_default, isShared: Boolean(m.is_shared),
      });
      setModelModal(true);
    };
    return [
      {
        id: 'name', header: t('名称', 'Name'), accessorFn: (r) => `${r.name} ${r.id} ${r.model_id}`,
        cell: ({ row: { original: m } }) => {
          const canEdit = isAdmin || (Boolean(currentUser?.id) && m.owner_id === currentUser?.id);
          const testRes = rowTestResults[m.id];
          return (
            <div className="flex min-w-0 items-center gap-1.5">
              {canEdit ? (
                <button type="button" title={m.name} onClick={() => openModel(m)} className="min-w-0 truncate text-left font-medium text-zinc-900 hover:text-indigo-600 dark:text-zinc-100 dark:hover:text-indigo-400">
                  {m.name}
                </button>
              ) : (
                <span title={m.name} className="min-w-0 truncate font-medium text-zinc-900 dark:text-zinc-100">{m.name}</span>
              )}
              {m.is_default && <Badge tone="indigo">{t('默认', 'Default')}</Badge>}
              {testRes && (
                testRes.ok ? (
                  <Badge tone="emerald" mono title={testRes.reply || undefined}>
                    <CheckCircle2 className="h-3 w-3" /> {testRes.latency_ms}ms
                  </Badge>
                ) : (
                  <Badge tone="red" title={testRes.error || undefined}>
                    <XCircle className="h-3 w-3" /> {t('失败', 'Failed')}
                  </Badge>
                )
              )}
            </div>
          );
        },
      },
      {
        id: 'model_id', header: t('模型 ID', 'Model ID'), meta: { className: 'w-[24%]' }, accessorFn: (r) => r.model_id,
        cell: ({ row: { original: m } }) => (
          <span title={m.model_id || undefined} className="block w-full truncate font-mono text-xs text-zinc-600 dark:text-zinc-300">{m.model_id || '—'}</span>
        ),
      },
      {
        id: 'protocol', header: t('协议', 'Protocol'), meta: { className: 'w-[144px]', align: 'center' }, accessorFn: (r) => r.api_protocol,
        cell: ({ row: { original: m } }) => (
          <span title={m.api_protocol} className="block w-full truncate text-xs text-zinc-600 dark:text-zinc-300">
            {protoLabel(m.api_protocol)}
          </span>
        ),
      },
      {
        id: 'gateway', header: t('网关', 'Gateway'), meta: { className: 'w-[144px] 2xl:w-[184px]', align: 'center' }, accessorFn: (r) => r.gateway_name,
        cell: ({ row: { original: m } }) => (
          <span title={m.gateway_name || undefined} className="block w-full truncate font-mono text-xs text-zinc-600 dark:text-zinc-300">{m.gateway_name || '—'}</span>
        ),
      },
      {
        id: 'scope', header: t('范围', 'Scope'), meta: { className: 'w-[86px]', align: 'center' }, accessorFn: (r) => (r.is_shared ? 'shared' : r.tenant_id || r.owner_username || 'space'),
        cell: ({ row: { original: m } }) => (
          <span className="whitespace-nowrap text-xs text-zinc-500 dark:text-zinc-400">
            {m.is_shared
              ? t('平台共享', 'Shared')
              : m.tenant_id
                ? t('空间专属', 'Space')
                : m.owner_username
                  ? t('私有', 'Private')
                  : t('空间专属', 'Space')}
          </span>
        ),
      },
      {
        id: 'actions', header: t('操作', 'Actions'), meta: { className: 'w-[196px]' }, enableSorting: false,
        cell: ({ row: { original: m } }) => {
          const canEdit = isAdmin || (Boolean(currentUser?.id) && m.owner_id === currentUser?.id);
          const isTesting = testingID === m.id;
          return (
            <div className="flex flex-nowrap items-center gap-1 whitespace-nowrap">
              <Btn size="xs" variant="ghost" disabled={testingID !== null} onClick={() => void handleTestSavedModel(m)}>
                {isTesting ? <Loader2 className="h-3 w-3 animate-spin" /> : <Zap className="h-3 w-3 text-zinc-500 dark:text-zinc-400" />}
                {isTesting ? t('测试中', 'Testing') : t('测试', 'Test')}
              </Btn>
              {canEdit ? (
                <>
                  <Btn variant="ghost" size="xs" onClick={() => openModel(m)}><Pencil className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('编辑', 'Edit')}</Btn>
                  <Btn variant="ghost" size="icon" className="text-zinc-500 hover:bg-red-500/10 hover:text-red-600 dark:text-zinc-400 dark:hover:text-red-400" aria-label={t('删除模型 {name}', 'Delete model {name}', { name: m.name })} title={t('删除', 'Delete')} onClick={() => void confirmDel(t('删除模型配置', 'Delete Model Config'), m.id, t('确认删除该模型配置？', 'Delete this model configuration?'), () => hubAPI.deleteModel(m.id), t('已删除模型配置 {id}', 'Deleted model config {id}', { id: m.id }))}><Trash2 className="h-3.5 w-3.5" /></Btn>
                </>
              ) : (
                <span className="text-xs text-zinc-500 dark:text-zinc-400">{t('只读', 'Read-only')}</span>
              )}
            </div>
          );
        },
      },
    ];
  }, [currentUser?.id, isAdmin, defGW, testingID, rowTestResults, handleTestSavedModel, t]);

  const gwCols = useMemo<ColumnDef<AXGateway, unknown>[]>(() => {
    const countRules = (g: AXGateway) => {
      let total = 0;
      let hasPlatform = false;
      for (const r of g.spec?.egress ?? []) {
        for (const [proto, rule] of [['https', r.https], ['http', r.http]] as const) {
          if (!rule) continue;
          const hdrs = rule.effects?.replaceHeaders ?? [], ports = rule.ports?.numbers ?? [], hosts = rule.hostnames ?? [];
          if (hdrs.length) {
            total += hosts.length;
          } else if (ports.length) {
            for (const h of hosts) {
              if (proto === 'http' && isPlatformBridgeHost(h, platformEp.host)) {
                hasPlatform = true;
                total += 1;
              } else {
                total += ports.length;
              }
            }
          } else {
            for (const h of hosts) {
              if (proto === 'http' && isPlatformBridgeHost(h, platformEp.host)) hasPlatform = true;
              total += 1;
            }
          }
        }
      }
      return { total, hasPlatform };
    };
    const openGW = (g: AXGateway) => {
      setGF(parseGWForm(g, extraDefaults, defAIHost, defSecret, platformEp.host, platformEp.url));
      setGwDirty(false);
      setGwModalTab('config');
      setGwModal(true);
    };
    return [
      {
        id: 'name', header: t('网关名称', 'Gateway'), accessorFn: (r) => r.metadata.name,
        cell: ({ row: { original: g } }) => canManageGW ? (
          <button type="button" title={g.metadata.name} onClick={() => openGW(g)} className="block w-full truncate text-left font-mono font-medium text-zinc-900 hover:text-indigo-600 dark:text-zinc-100 dark:hover:text-indigo-400">
            {g.metadata.name}
          </button>
        ) : (
          <span title={g.metadata.name} className="block w-full truncate font-mono font-medium text-zinc-900 dark:text-zinc-100">{g.metadata.name}</span>
        ),
      },
      {
        id: 'atespace', header: t('空间', 'Space'), meta: { className: 'w-[128px]', align: 'center' }, accessorFn: (r) => r.metadata.atespace || 'default',
        cell: ({ row: { original: g } }) => (
          <span title={g.metadata.atespace || 'default'} className="block w-full truncate font-mono text-xs text-zinc-500 dark:text-zinc-400">{g.metadata.atespace || 'default'}</span>
        ),
      },
      {
        id: 'rules', header: t('放行规则', 'Rules'), meta: { className: 'w-[220px]', align: 'center' }, accessorFn: (r) => countRules(r).total,
        cell: ({ row: { original: g } }) => {
          const { total, hasPlatform } = countRules(g);
          return (
            <div className="flex items-center justify-center gap-2 whitespace-nowrap text-xs">
              <span className="font-mono text-zinc-700 dark:text-zinc-200">{t('{n} 条', '{n} rules', { n: total })}</span>
              {!hasPlatform && (
                <span className="text-[11px] text-amber-700 dark:text-amber-400" title={t('缺少控制面地址，保存或创建实例时会自动补全', 'Missing control-plane egress; auto-added on save')}>
                  · {t('待补全控制面', 'Pending control plane')}
                </span>
              )}
            </div>
          );
        },
      },
      ...(canManageGW ? [{
        id: 'actions', header: t('操作', 'Actions'), meta: { className: 'w-[128px]' }, enableSorting: false,
        cell: ({ row: { original: g } }) => (
          <div className="flex flex-nowrap items-center gap-1">
            <Btn variant="ghost" size="xs" onClick={() => openGW(g)}><Pencil className="h-3 w-3 text-zinc-500 dark:text-zinc-400" /> {t('编辑', 'Edit')}</Btn>
            <Btn variant="ghost" size="icon" className="text-zinc-500 hover:bg-red-500/10 hover:text-red-600 dark:text-zinc-400 dark:hover:text-red-400" aria-label={t('删除网关 {name}', 'Delete gateway {name}', { name: g.metadata.name })} title={t('删除网关', 'Delete gateway')} onClick={() => void confirmDel(t('删除出网网关', 'Delete Egress Gateway'), g.metadata.name, t('删除后依赖该网关的 Agent 将无法出网。', 'Agents relying on this gateway will lose egress access.'), () => hubAPI.deleteGateway(g.metadata.name), t('已删除网关 {name}', 'Deleted gateway {name}', { name: g.metadata.name }), undefined, g.metadata.name)}><Trash2 className="h-3.5 w-3.5" /></Btn>
          </div>
        ),
      } as ColumnDef<AXGateway, unknown>] : []),
    ];
  }, [canManageGW, extraDefaults, defAIHost, defSecret, platformEp, t]);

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
      authRules.push({ tag: t('模型/连接器', 'Model/Connector'), target: hp, detail: `${p.header}${p.prefix.trim() ? ` (${p.prefix.trim()})` : ''}${p.secret ? ` · ${p.secret}` : ''}` });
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
    <div className="flex h-full flex-col overflow-hidden bg-[#F7F8FB] dark:bg-[#0D1017]">
      <PageHeader
        title={t('模型与网关', 'Models & Gateways')}
        icon={<Cpu className="h-4 w-4 text-zinc-500 dark:text-zinc-400" />}
        tabs={(
          <Tabs
            variant="underline"
            value={tab}
            onChange={setTab}
            items={[
              { id: 'models', label: t('模型', 'Models'), badge: models.length, icon: Cpu },
              { id: 'gw', label: t('出网网关', 'Egress Gateways'), badge: gateways.length, icon: Globe },
            ]}
          />
        )}
      />

      <div className="flex-1 overflow-y-auto px-5 py-6 sm:px-7">
        <div className="mx-auto w-full max-w-[1440px]">

        {tab === 'models' && (
          <div>
            <div className="mb-5 flex flex-wrap items-center justify-between gap-2">
              <SearchInput value={modelSearch} onChange={setModelSearch} placeholder={t('搜索模型', 'Search models')} className="w-full max-w-xs" />
              {models.length > 0 && (
                <Btn variant="primary" onClick={() => { setMEditingID(null); setMShowAdv(false); setModelDirty(false); setMTestRes(null); setMF(initModel()); setModelModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增模型', 'Add Model')}</Btn>
              )}
            </div>
            <DataTable
              data={models}
              columns={modelCols}
              globalFilter={modelSearch}
              tableClassName="table-fixed min-w-[820px]"
              emptyNode={(
                <EmptyState
                  compact
                  icon={<Cpu className="h-5 w-5" />}
                  title={modelSearch ? t('未找到匹配的模型配置', 'No matching model configs') : t('暂无模型配置', 'No model configs yet')}
                  desc={t('配置 OpenAI 或 Anthropic 兼容模型端点与计价参数，供智能体统一调用。', 'Configure OpenAI or Anthropic compatible endpoints and token pricing for agents.')}
                  action={!modelSearch ? (
                    <Btn variant="primary" onClick={() => { setMEditingID(null); setMShowAdv(false); setModelDirty(false); setMTestRes(null); setMF(initModel()); setModelModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增模型', 'Add Model')}</Btn>
                  ) : undefined}
                />
              )}
            />
            <Modal open={modelModal} wide title={mEditingID ? t('编辑模型 · {name}', 'Edit Model · {name}', { name: mf.name || mEditingID }) : t('新增模型', 'Add Model')} onClose={() => void closeModelModal()} footer={<><Btn onClick={() => void closeModelModal()}>{t('取消', 'Cancel')}</Btn><Btn variant="soft" disabled={mTesting || mSaving} onClick={() => void handleTestDraftModel()}>{mTesting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Zap className="h-3.5 w-3.5" />}{mTesting ? t('测试中...', 'Testing...') : t('测试连接', 'Test Connection')}</Btn><Btn variant="primary" disabled={mSaving || mTesting} onClick={() => void handleSaveModel()}>{mSaving ? t('保存中...', 'Saving...') : t('保存模型', 'Save Model')}</Btn></>}>
              <div className="space-y-4">
                {!mEditingID && (
                  <div className="flex flex-wrap justify-end gap-2">{MODEL_PRESETS.map((p) => <button key={p.label} type="button" onClick={() => patchM({ ...p.patch, baseURL: defBaseURL })} className={`rounded-lg border px-2.5 py-1 text-xs font-medium ${p.cls}`}>{p.label}</button>)}</div>
                )}
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  <Field label={t('显示名称', 'Display Name')}><input value={mf.name} onChange={(e) => patchM({ name: e.target.value })} placeholder={t('留空默认使用 Model ID', 'Defaults to Model ID')} className={CLS.input} /></Field>
                  <Field label={t('接口协议', 'Protocol')}>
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
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  <Field label="API Key"><input type="password" value={mf.apiKey} onChange={(e) => patchM({ apiKey: e.target.value })} placeholder={mEditingID ? t('留空沿用已有密钥', 'Leave blank to keep existing key') : t('留空使用平台默认密钥', 'Leave blank to use default key')} className={CLS.input} /></Field>
                  <Field label={t('思考强度', 'Reasoning Effort')}>
                    <Select
                      value={mf.reasoningEffort}
                      searchable={false}
                      onChange={(reasoningEffort) => patchM({ reasoningEffort })}
                      options={[
                        { value: '' as ReasoningEffort, label: t('默认', 'Default') },
                        { value: 'none' as ReasoningEffort, label: t('关闭', 'None') },
                        { value: 'minimal' as ReasoningEffort, label: t('极低', 'Minimal') },
                        { value: 'low' as ReasoningEffort, label: t('低', 'Low') },
                        { value: 'medium' as ReasoningEffort, label: t('中', 'Medium') },
                        { value: 'high' as ReasoningEffort, label: t('高', 'High') },
                        { value: 'xhigh' as ReasoningEffort, label: t('极高', 'XHigh') },
                      ]}
                    />
                  </Field>
                </div>
                <div className="flex flex-wrap items-center gap-5">
                  <Checkbox checked={mf.isDefault} onChange={(isDefault) => patchM({ isDefault })} label={t('设为默认', 'Set as Default')} />
                  {isAdmin && <Checkbox checked={mf.isShared} onChange={(isShared) => patchM({ isShared })} label={t('平台共享', 'Platform Shared')} />}
                </div>
                <AdvancedSection open={mShowAdv} onToggle={() => setMShowAdv((v) => !v)} label={t('高级设置', 'Advanced')}>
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
                    <Field label={t('关联网关', 'Gateway')}><GatewaySelect value={mf.gateway} onChange={(gateway) => patchM({ gateway })} gateways={gateways} fallback={defGW} /></Field>
                    <Field label={t('配置 ID', 'Config ID')}><input value={mf.id} disabled={Boolean(mEditingID)} onChange={(e) => patchM({ id: e.target.value })} placeholder={t('留空自动生成', 'Auto-generated if blank')} className={`${CLS.input} font-mono`} /></Field>
                  </div>
                  <div className="flex flex-wrap items-end gap-4">
                    <Field label="Context Window" className="w-32"><input type="number" min={1024} value={mf.ctxWin} placeholder="131072" onChange={(e) => patchM({ ctxWin: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                    <Field label="Max Tokens" className="w-32"><input type="number" min={256} value={mf.maxTok} placeholder="16384" onChange={(e) => patchM({ maxTok: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                    <Checkbox checked={mf.reasoning} onChange={(reasoning) => patchM({ reasoning })} label="Reasoning" className="pb-1.5" />
                    <Checkbox checked={mf.webSearch} onChange={(webSearch) => patchM({ webSearch })} label={t('支持联网搜索', 'Supports Web Search')} className="pb-1.5" />
                  </div>
                  <div className="grid grid-cols-1 gap-2.5 rounded-lg border border-zinc-200/85 bg-[#F7F8FB] p-2.5 sm:grid-cols-3 dark:border-zinc-800 dark:bg-[#12151E]">
                    <Field label={t('输入单价 · 每 1M Tokens', 'Input Price / 1M Tokens')}><input type="number" min="0" step="0.01" value={mf.inputPrice} onChange={(e) => patchM({ inputPrice: e.target.value })} placeholder={t('例如 2.0', 'e.g. 2.0')} className={`${CLS.input} font-mono`} /></Field>
                    <Field label={t('输出单价 · 每 1M Tokens', 'Output Price / 1M Tokens')}><input type="number" min="0" step="0.01" value={mf.outputPrice} onChange={(e) => patchM({ outputPrice: e.target.value })} placeholder={t('例如 8.0', 'e.g. 8.0')} className={`${CLS.input} font-mono`} /></Field>
                    <Field label={t('计价币种', 'Currency')}>
                      <Select
                        value={mf.currency}
                        searchable={false}
                        onChange={(currency) => patchM({ currency })}
                        options={[
                          { value: 'CNY' as const, label: 'CNY ¥' },
                          { value: 'USD' as const, label: 'USD $' },
                        ]}
                      />
                    </Field>
                  </div>
                </AdvancedSection>
                {mTestRes && (
                  <div className={`rounded-lg border px-3.5 py-2.5 text-xs ${mTestRes.ok ? 'border-emerald-200 bg-emerald-50/80 text-emerald-900 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-200' : 'border-red-200 bg-red-50/80 text-red-900 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-200'}`}>
                    <div className="flex flex-wrap items-center justify-between gap-2 font-medium">
                      <span className="inline-flex items-center gap-1.5">
                        {mTestRes.ok ? <CheckCircle2 className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" /> : <XCircle className="h-3.5 w-3.5 text-red-600 dark:text-red-400" />}
                        {mTestRes.ok ? t('连接测试通过', 'Connection Passed') : t('连接测试失败', 'Connection Failed')}
                      </span>
                      <div className="flex flex-wrap items-center gap-2 font-mono text-[11px] opacity-85">
                        {mTestRes.latency_ms > 0 && <span>{mTestRes.latency_ms}ms</span>}
                        {Boolean(mTestRes.first_token_ms) && <span>{t('首字', 'TTFT')} {mTestRes.first_token_ms}ms</span>}
                        {Boolean(mTestRes.input_tokens || mTestRes.output_tokens) && <span>{mTestRes.input_tokens || 0}/{mTestRes.output_tokens || 0} tokens</span>}
                      </div>
                    </div>
                    {mTestRes.ok && mTestRes.reply && (
                      <p className="mt-1.5 break-all font-mono text-[11px] opacity-90">{t('模型回复', 'Reply')}: {mTestRes.reply}</p>
                    )}
                    {!mTestRes.ok && mTestRes.error && (
                      <p className="mt-1.5 break-all font-mono text-[11px] opacity-90">{mTestRes.error}</p>
                    )}
                  </div>
                )}
              </div>
            </Modal>
          </div>
        )}

        {tab === 'gw' && (
          <div>
            <div className="mb-5 flex flex-wrap items-center justify-between gap-2">
              <SearchInput value={gwSearch} onChange={setGwSearch} placeholder={t('搜索网关', 'Search gateways')} className="w-full max-w-xs" />
              {canManageGW ? <Btn variant="primary" onClick={() => { setGF(initGW()); setGwModalTab('config'); setGwModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增网关', 'Add Gateway')}</Btn> : <span className="text-xs text-zinc-500 dark:text-zinc-400">{t('只读', 'Read-only')}</span>}
            </div>
            <DataTable
              data={gateways}
              columns={gwCols}
              globalFilter={gwSearch}
              tableClassName="table-fixed min-w-[640px]"
              emptyNode={(
                <EmptyState
                  compact
                  icon={<Globe className="h-5 w-5" />}
                  title={gwSearch ? t('未找到匹配的出网网关', 'No matching egress gateways') : t('暂无出网网关', 'No egress gateways yet')}
                  desc={t('通过出网网关统一托管 AI、Git 凭证和域名白名单，隔离沙箱出网流量。', 'Manage AI/Git credentials and outbound domain allowlists through egress gateways.')}
                  action={canManageGW && !gwSearch ? (
                    <Btn variant="primary" onClick={() => { setGF(initGW()); setGwModalTab('config'); setGwModal(true); }}><Plus className="h-3.5 w-3.5" /> {t('新增网关', 'Add Gateway')}</Btn>
                  ) : undefined}
                />
              )}
            />
            <Modal
              open={canManageGW && gwModal}
              wide
              title={gf.editing ? t('编辑出网网关 · {name}', 'Edit Egress Gateway · {name}', { name: gf.editing }) : t('新增出网网关', 'Add Egress Gateway')}
              headerBottom={
                <Tabs
                  variant="underline"
                  value={gwModalTab}
                  onChange={setGwModalTab}
                  items={[
                    { id: 'config', label: t('网关配置', 'Configuration') },
                    { id: 'rules', label: t('生效规则', 'Effective Rules'), badge: effectiveGWRules.totalCount },
                  ]}
                />
              }
              onClose={() => void closeGWModal()}
              footer={<><Btn onClick={() => void closeGWModal()}>{t('取消', 'Cancel')}</Btn><Btn variant="primary" onClick={() => void handleSaveGW()}>{t('保存配置', 'Save Config')}</Btn></>}
            >
              {gwModalTab === 'config' ? (
                <div className="space-y-5">
                  <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
                    <div className="space-y-3">
                      <h3 className="text-sm font-semibold">{t('AI 出网', 'AI Egress')}</h3>
                      <div className="grid grid-cols-2 gap-3">
                        <Field label={t('网关名称', 'Gateway Name')}><input value={gf.name} disabled={Boolean(gf.editing)} onChange={(e) => patchG({ name: e.target.value })} placeholder={t('例如: {gw}', 'e.g. {gw}', { gw: defGW })} className={CLS.input} /></Field>
                        <Field label={t('AI 目标域名', 'AI Target Host')}><input value={gf.host} onChange={(e) => patchG({ host: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                        <Field label="AI K8s Secret"><input value={gf.secret} onChange={(e) => patchG({ secret: e.target.value })} className={`${CLS.input} font-mono`} /></Field>
                        <Field label={t('更新 API Key', 'Update API Key')}><input type="password" value={gf.key} onChange={(e) => patchG({ key: e.target.value })} placeholder={t('留空沿用当前密钥', 'Leave blank to keep current key')} className={CLS.input} /></Field>
                      </div>
                    </div>
                    <div className="space-y-3 border-t border-zinc-100 pt-4 lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6 dark:border-zinc-800">
                      <h3 className="flex items-center gap-1.5 text-sm font-semibold text-zinc-900 dark:text-zinc-100"><GitBranch className="h-4 w-4 text-zinc-500 dark:text-zinc-400" /> {t('Git 凭证', 'Git Credentials')}</h3>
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
                      <Field label="Git Secret"><input value={gf.gitSecret} onChange={(e) => patchG({ gitSecret: e.target.value })} placeholder={`${gf.name || defGW}-git-creds`} className={`${CLS.input} font-mono`} /></Field>
                    </div>
                  </div>

                  <div className="space-y-3 border-t border-zinc-100 pt-4 dark:border-zinc-800">
                    <Field
                      label={t('自定义额外放行地址', 'Custom Extra Allowed Hosts')}
                      hint={t('每行或逗号分隔，支持域名、http://域名、host:port、IPv4 或 alias=IPv4', 'One per line or comma-separated: domain, http://domain, host:port, IPv4, or alias=IPv4')}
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
                            <span className="font-mono text-[11px] text-zinc-600 dark:text-zinc-400">{gf.platformRuleURL}</span>
                            {gf.editing && !gf.hadPlatformRule && gf.allowPlatform && <Badge tone="amber">{t('保存时自动补全', 'Auto-add on save')}</Badge>}
                          </span>
                        }
                      />
                      <Checkbox
                        checked={gf.allowDevNet}
                        onChange={(allowDevNet) => patchG({ allowDevNet })}
                        label={t('放行默认开发源与平台域名', 'Allow default dev registries and platform hosts')}
                      />
                    </div>
                  </div>
                </div>
              ) : (
                <div className="space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 text-xs font-semibold text-zinc-900 dark:text-zinc-100">
                      <Globe className="h-3.5 w-3.5 text-indigo-600 dark:text-indigo-400" />
                      <span>{t('全部生效放行规则', 'All Effective Egress Rules')}</span>
                      <Badge tone="indigo" mono>{effectiveGWRules.totalCount}</Badge>
                    </div>
                    <div className="flex flex-wrap items-center gap-2 text-[11px] text-zinc-600 dark:text-zinc-400">
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-indigo-500" />{t('自定义', 'Custom')}</span>
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-violet-500" />{t('平台默认', 'Platform')}</span>
                      <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-zinc-400" />{t('开发默认', 'Dev Default')}</span>
                    </div>
                  </div>

                  {effectiveGWRules.authRules.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-[11px] font-medium text-zinc-600 dark:text-zinc-400">
                        {t('凭证注入规则 · {count}', 'Auth Rules · {count}', { count: effectiveGWRules.authRules.length })}
                        {gf.preservedAuth.length > 0 && <span className="ml-1.5 text-[11px] text-zinc-500 dark:text-zinc-400">{t('· 模型 / 连接器规则保存时自动保留', '· Model / Connector rules auto-preserved on save')}</span>}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.authRules.map((a, i) => (
                          <Badge key={`ar-${i}`} tone="emerald" mono title={a.detail}>
                            <KeyRound className="h-3 w-3" />
                            <span>{a.tag}: {a.target}</span>
                            {a.detail && <span>· {a.detail}</span>}
                          </Badge>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-zinc-600 dark:text-zinc-400">{t('平台控制面通信', 'Control Plane Bridge')}</div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      {gf.allowPlatform ? (
                        <Badge tone="indigo" mono><Server className="h-3 w-3" /> {gf.platformRuleURL}</Badge>
                      ) : (
                        <Badge tone="amber">{t('已关闭，工作环境将无法回连控制面', 'Disabled, environments cannot connect back to control plane')}</Badge>
                      )}
                    </div>
                  </div>

                  {effectiveGWRules.customEps.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-[11px] font-medium text-zinc-600 dark:text-zinc-400">
                        {t('自定义端口与 IP 映射 · {count}', 'Custom Ports & IP Aliases · {count}', { count: effectiveGWRules.customEps.length })}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.customEps.map((ep, i) => (
                          <button
                            key={`ep-${i}`}
                            type="button"
                            onClick={() => { navigator.clipboard?.writeText(ep.url).catch(() => {}); onNotify(t('已复制环境访问地址 {url}', 'Copied environment URL {url}', { url: ep.url }), 'ok'); }}
                            className="inline-flex min-h-6 items-center gap-1 rounded-md border border-indigo-200 bg-indigo-50 px-2 py-0.5 font-mono text-[11px] text-indigo-700 hover:bg-indigo-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300"
                          >
                            {ep.url}{ep.ip && <span className="text-[11px]">· {ep.ip}</span>}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-zinc-600 dark:text-zinc-400">
                      {t('HTTPS 放行域名 · {count}', 'Allowed HTTPS Hosts · {count}', { count: effectiveGWRules.httpsHosts.length })}
                    </div>
                    {effectiveGWRules.httpsHosts.length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.httpsHosts.map((item) => (
                          <span
                            key={`https-${item.host}`}
                            className={`rounded-md border px-2 py-0.5 font-mono text-[11px] ${
                              item.source === 'custom'
                                ? 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300'
                                : item.source === 'platform'
                                  ? 'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300'
                                  : 'border-zinc-200 bg-white text-zinc-700 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300'
                            }`}
                          >
                            {item.host}
                          </span>
                        ))}
                      </div>
                    ) : (
                      <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('无额外 HTTPS 域名', 'No plain HTTPS hosts')}</div>
                    )}
                  </div>

                  <div className="space-y-1.5">
                    <div className="text-[11px] font-medium text-zinc-600 dark:text-zinc-400">
                      {t('HTTP 放行域名 · {count}', 'Allowed HTTP Hosts · {count}', { count: effectiveGWRules.httpHosts.length })}
                    </div>
                    {effectiveGWRules.httpHosts.length > 0 ? (
                      <div className="flex flex-wrap gap-1.5">
                        {effectiveGWRules.httpHosts.map((item) => (
                          <span
                            key={`http-${item.host}`}
                            className={`rounded-md border px-2 py-0.5 font-mono text-[11px] ${
                              item.source === 'custom'
                                ? 'border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300'
                                : item.source === 'platform'
                                  ? 'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300'
                                  : 'border-zinc-200 bg-white text-zinc-700 dark:border-zinc-700 dark:bg-[#161923] dark:text-zinc-300'
                            }`}
                          >
                            {item.host}
                          </span>
                        ))}
                      </div>
                    ) : (
                      <div className="text-[11px] text-zinc-500 dark:text-zinc-400">{t('无额外 HTTP 域名', 'No plain HTTP hosts')}</div>
                    )}
                  </div>

                  {gf.editing && gf.rawEgress && gf.rawEgress.length > 0 && (
                    <details className="border-t border-zinc-200/80 pt-2 dark:border-zinc-800">
                      <summary className="cursor-pointer select-none text-[11px] font-medium text-zinc-600 hover:text-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-200">
                        {t('查看当前出网规则 JSON · {count} 条', 'View Raw Egress Rules JSON · {count}', { count: gf.rawEgress.length })}
                      </summary>
                      <pre className="mt-2 max-h-56 overflow-auto rounded-lg border border-zinc-200 bg-white p-2.5 font-mono text-[11px] leading-relaxed text-zinc-700 dark:border-zinc-800 dark:bg-[#12151E] dark:text-zinc-300">
                        {JSON.stringify(gf.rawEgress, null, 2)}
                      </pre>
                    </details>
                  )}
                </div>
              )}
            </Modal>
          </div>
        )}
        </div>
      </div>
    </div>
  );
}
