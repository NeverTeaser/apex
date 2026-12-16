import type {
  Assistant, ConsumerTeam, FriendlyCapability, PortalMeta, PortalMetricsSnapshot,
  PortalRunListResult, PortalRunStats, PortalRunTraceDetail, PortalSessionSummary,
  PortalUser, SaveAssistantPayload, SessionSummary,
} from '../types';

const enc = encodeURIComponent;
const qs = (path: string, p?: Record<string, string | number | undefined>) => {
  const q = new URLSearchParams(Object.entries(p || {}).filter(([, v]) => v !== undefined && v !== '' && v !== 0).map(([k, v]) => [k, String(v)]));
  return q.size ? `${path}?${q}` : path;
};
async function req<T>(path: string, method?: string, body?: unknown): Promise<T> {
  const res = await fetch(path, { method, credentials: 'include', headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined, body: body !== undefined ? JSON.stringify(body) : undefined });
  const text = await res.text();
  let data: any = {};
  try { data = text ? JSON.parse(text) : {}; } catch { data = { error: text }; }
  if (!res.ok) throw new Error(data?.error || `请求失败 ${res.status}`);
  return data as T;
}
export const portalAPI = {
  getMeta: () => req<PortalMeta>('api/portal/meta'),
  getMe: () => req<{ user: PortalUser; guest_mode?: boolean }>('api/portal/auth/me'),
  login: (username: string, displayName?: string) => req<{ user: PortalUser }>('api/portal/auth/login', 'POST', { username, display_name: displayName }),
  logout: () => req('api/portal/auth/logout', 'POST'),
  listAssistants: () => req<{ assistants: Assistant[] }>('api/portal/assistants'),
  saveAssistant: (p: SaveAssistantPayload) => req<Assistant>(p.id ? `api/portal/assistants/${enc(p.id)}` : 'api/portal/assistants', p.id ? 'PUT' : 'POST', p),
  deleteAssistant: (id: string) => req<{ deleted: boolean }>(`api/portal/assistants/${enc(id)}`, 'DELETE'),
  listSessions: (id: string) => req<{ sessions: SessionSummary[] }>(`api/portal/assistants/${enc(id)}/sessions`),
  getMessages: (id: string, sid: string) => req<{ messages: any[] }>(`api/portal/assistants/${enc(id)}/messages?session_id=${enc(sid)}`),
  cancelRun: (id: string) => req(`api/portal/runs/${enc(id)}/cancel`, 'POST'),
  listCapabilities: () => req<{ capabilities: FriendlyCapability[] }>('api/portal/capabilities'),
  listTeams: () => req<{ teams: ConsumerTeam[] }>('api/portal/teams'),
  runTeam: (id: string, goal: string) => req<{ result: { status: string; content: string; artifacts?: Array<{ key: string; filename: string }> }; board?: any[] }>(`api/portal/teams/${enc(id)}/run`, 'POST', { goal, timeout_seconds: 180 }),
  getTeamBoard: (id: string) => req<{ messages: any[] }>(`api/portal/teams/${enc(id)}/board`),
  artifactDownloadURL: (key: string) => `api/portal/artifacts/download?key=${enc(key)}`,
  getObservabilityStats: (p?: { assistant_id?: string; range?: string }) => req<{ stats: PortalRunStats; portal_metrics: PortalMetricsSnapshot }>(qs('api/portal/observability/stats', p)),
  listObservabilityRuns: (p?: { assistant_id?: string; source?: string; status?: string; q?: string; limit?: number; offset?: number }) => req<PortalRunListResult>(qs('api/portal/observability/runs', p)),
  getRunTrace: (id: string) => req<PortalRunTraceDetail>(`api/portal/observability/runs/${enc(id)}/trace`),
  listObservabilitySessions: (p?: { assistant_id?: string; q?: string; limit?: number }) => req<{ sessions: PortalSessionSummary[] }>(qs('api/portal/observability/sessions', p)),
  streamChat: async (assistantID: string, sessionID: string, message: string, onEvent: (ev: string, data: any) => void, signal?: AbortSignal) => {
    const res = await fetch(`api/portal/assistants/${enc(assistantID)}/chat`, { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ session_id: sessionID, message }), signal });
    if (!res.ok || !res.body) {
      const t = await res.text();
      let msg = t; try { msg = JSON.parse(t).error || t; } catch { /* ignore */ }
      throw new Error(msg || `对话请求失败 ${res.status}`);
    }
    const reader = res.body.getReader(), dec = new TextDecoder();
    for (let buf = ''; ;) {
      const { value, done } = await reader.read();
      if (done) break;
      const blocks = (buf + dec.decode(value, { stream: true })).split('\n\n');
      buf = blocks.pop() || '';
      for (const blk of blocks) {
        let ev = 'message';
        const data: string[] = [];
        for (const l of blk.split('\n')) {
          const s = l.trimEnd();
          if (s.startsWith('event:')) ev = s.slice(6).trim(); else if (s.startsWith('data:')) data.push(s.slice(5).trim());
        }
        if (data.length) try { const p = JSON.parse(data.join('\n')); onEvent(ev || p.type || 'message', p); } catch { /* keepalive */ }
      }
    }
  },
};
