import type { ArtifactInfo, BridgeSSEEvent, TranscriptStep, TurnMessage } from '../types/api';

export interface TurnFoldState {
  content: string;
  activeMessageID: string;
  messages: TurnMessage[];
  steps: TranscriptStep[];
  artifacts: ArtifactInfo[];
}

export function createTurnFoldState(initial?: {
  content?: string;
  messages?: TurnMessage[];
  steps?: TranscriptStep[];
  artifacts?: ArtifactInfo[];
}): TurnFoldState {
  return {
    content: initial?.content || '',
    activeMessageID: '',
    messages: [...(initial?.messages || [])],
    steps: [...(initial?.steps || [])],
    artifacts: [...(initial?.artifacts || [])],
  };
}

function upsertTurnMessage(messages: TurnMessage[], next: TurnMessage): TurnMessage[] {
  if (!next.content.trim()) return messages;
  const idx = next.id ? messages.findIndex((m) => m.id === next.id) : -1;
  if (idx >= 0) {
    return messages.map((m, i) => (i === idx ? { ...m, ...next } : m));
  }
  return [...messages, next];
}

function upsertArtifact(artifacts: ArtifactInfo[], art: ArtifactInfo): ArtifactInfo[] {
  const idx = artifacts.findIndex(
    (a) => (art.key && a.key === art.key) || (!art.key && art.download_path && a.download_path === art.download_path),
  );
  if (idx >= 0) {
    return artifacts.map((a, i) => (i === idx ? art : a));
  }
  return [...artifacts, art];
}

/**
 * Pure reducer folding live or replayed BridgeSSEEvents into assistant TurnFoldState.
 * Preserves pre-tool text as normal progress TurnMessages instead of folding into thinking,
 * and carries tool_call_id for parallel tool call correlation.
 */
export function applyTurnSSEEvent(state: TurnFoldState, eventType: string, ev: BridgeSSEEvent): TurnFoldState {
  if (eventType === 'thinking') {
    const chunk = ev.content || '';
    const steps = [...state.steps];
    if (steps.length && steps[steps.length - 1].kind === 'thinking' && (!ev.step || steps[steps.length - 1].step === ev.step)) {
      steps[steps.length - 1] = { ...steps[steps.length - 1], content: (steps[steps.length - 1].content || '') + chunk };
    } else {
      steps.push({ kind: 'thinking', step: ev.step, content: chunk });
    }
    return { ...state, steps };
  }

  if (eventType === 'delta') {
    let { content, activeMessageID, messages } = state;
    if (ev.message_id && activeMessageID && ev.message_id !== activeMessageID && content.trim()) {
      messages = upsertTurnMessage(messages, {
        id: activeMessageID,
        kind: 'progress',
        content: content.trim(),
        step: ev.step,
      });
      content = '';
    }
    return {
      ...state,
      content: content + (ev.content || ''),
      activeMessageID: ev.message_id || activeMessageID,
      messages,
    };
  }

  if (eventType === 'message_commit') {
    const kind = ev.message_kind || 'progress';
    const raw = ev.content || state.content;
    const text = kind === 'progress' ? raw.trim() : raw;
    const id = ev.message_id || state.activeMessageID || `step-${ev.step || 0}-${kind}-${state.messages.length + 1}`;
    const messages = upsertTurnMessage(state.messages, { id, kind, content: text, step: ev.step });
    if (kind === 'progress') {
      return { ...state, content: '', activeMessageID: '', messages };
    }
    return {
      ...state,
      content: text || state.content,
      activeMessageID: id,
      messages,
    };
  }

  if (eventType === 'tool_call') {
    let { content, activeMessageID, messages } = state;
    const pre = content.trim();
    if (pre) {
      const id = activeMessageID || `step-${ev.step || 0}-p${messages.length + 1}`;
      messages = upsertTurnMessage(messages, { id, kind: 'progress', content: pre, step: ev.step });
      content = '';
      activeMessageID = '';
    }
    const steps: TranscriptStep[] = [
      ...state.steps,
      {
        kind: 'tool_call',
        step: ev.step,
        tool: ev.tool,
        tool_call_id: ev.tool_call_id,
        summary: ev.summary,
        input: ev.tool_input || '',
      },
    ];
    return { ...state, content, activeMessageID, messages, steps };
  }

  if (eventType === 'tool_result') {
    const steps: TranscriptStep[] = [
      ...state.steps,
      {
        kind: 'tool_result',
        step: ev.step,
        tool: ev.tool,
        tool_call_id: ev.tool_call_id,
        summary: ev.summary,
        content: ev.content || '',
        exit_code: ev.exit_code ?? 0,
        duration_ms: ev.duration_ms,
      },
    ];
    return { ...state, steps };
  }

  if (eventType === 'artifact' && ev.artifact) {
    return { ...state, artifacts: upsertArtifact(state.artifacts, ev.artifact) };
  }

  return state;
}
