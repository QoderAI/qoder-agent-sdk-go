const timeline = document.querySelector('#timeline');
const composer = document.querySelector('#composer');
const messageInput = document.querySelector('#message-input');
const sendButton = document.querySelector('#send-button');
const connectionStatus = document.querySelector('#connection-status');
const phaseStatus = document.querySelector('#phase-status');
const sessionId = document.querySelector('#session-id');
const workspace = document.querySelector('#workspace');
const messageCount = document.querySelector('#message-count');
const errorBanner = document.querySelector('#error-banner');
const dialog = document.querySelector('#edit-dialog');
const editTargetId = document.querySelector('#edit-target-id');
const editInput = document.querySelector('#edit-input');
const previewButton = document.querySelector('#preview-button');
const applyButton = document.querySelector('#apply-button');
const previewPanel = document.querySelector('#preview-panel');
const dialogError = document.querySelector('#dialog-error');

let currentState = null;
let editingTarget = null;
let previewReady = false;

function escapeHtml(value) {
  return String(value ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#039;');
}

function shortId(value) {
  if (!value) return '—';
  return value.length > 18 ? `${value.slice(0, 8)}…${value.slice(-6)}` : value;
}

function pretty(value) {
  if (typeof value === 'string') return value;
  return JSON.stringify(value, null, 2);
}

function renderBlock(block) {
  if (block.type === 'text') {
    return `<div class="text-block">${escapeHtml(block.text)}</div>`;
  }
  if (block.type === 'thinking') {
    return `<details class="thinking-block"><summary>Thinking</summary><pre>${escapeHtml(block.text)}</pre></details>`;
  }
  if (block.type === 'tool_use') {
    return `<div class="tool-block tool-use">
      <div class="tool-heading"><span>TOOL CALL</span><strong>${escapeHtml(block.name)}</strong></div>
      <pre>${escapeHtml(pretty(block.input))}</pre>
    </div>`;
  }
  if (block.type === 'tool_result') {
    return `<div class="tool-block ${block.isError ? 'tool-error' : 'tool-result'}">
      <div class="tool-heading"><span>TOOL RESULT</span><code>${escapeHtml(shortId(block.toolUseId))}</code></div>
      <pre>${escapeHtml(pretty(block.content))}</pre>
    </div>`;
  }
  if (block.type === 'rewind') {
    const files = block.filesChanged?.length
      ? `<div class="rewind-files">恢复文件：${block.filesChanged.map(escapeHtml).join('、')}</div>`
      : '<div class="rewind-files">没有文件需要恢复</div>';
    return `<div class="rewind-block">
      <strong>会话已从 ${escapeHtml(shortId(block.targetId))} 回退</strong>
      <span>移出 ${block.removedCount} 条消息 · 保留 leaf ${escapeHtml(shortId(block.retainedLeafId))}</span>
      ${files}
    </div>`;
  }
  return `<details class="raw-block"><summary>${escapeHtml(block.type)}</summary><pre>${escapeHtml(pretty(block))}</pre></details>`;
}

function renderMessage(item) {
  const roleLabel =
    item.type === 'result'
      ? item.result?.isError
        ? 'RESULT · ERROR'
        : 'RESULT · SUCCESS'
      : item.type === 'rewind'
        ? 'REWIND'
        : `${item.role.toUpperCase()}${item.subtype ? ` · ${item.subtype}` : ''}`;
  const blocks = item.blocks?.length
    ? item.blocks.map(renderBlock).join('')
    : item.result
      ? `<div class="result-block">${escapeHtml(item.result.result ?? item.result.errors?.join('\n') ?? item.result.subtype)}</div>`
      : '<div class="muted">无可展示内容</div>';
  const editButton = item.editable && item.active
    ? `<button class="edit-button" data-edit-id="${escapeHtml(item.id)}" ${currentState?.busy ? 'disabled' : ''}>二次编辑</button>`
    : '';
  const branchBadge = item.active
    ? '<span class="branch-badge active">ACTIVE</span>'
    : '<span class="branch-badge rewound">旧分支 · 已回退</span>';

  return `<article class="message-card role-${escapeHtml(item.role)} ${item.active ? '' : 'is-rewound'}" data-message-id="${escapeHtml(item.id)}">
    <div class="message-rail"><span class="rail-dot"></span></div>
    <div class="message-body">
      <header class="message-header">
        <div class="message-title">
          <span class="role-label">${escapeHtml(roleLabel)}</span>
          ${branchBadge}
        </div>
        <div class="message-actions">
          <code title="${escapeHtml(item.id)}">${escapeHtml(shortId(item.id))}</code>
          ${editButton}
        </div>
      </header>
      <div class="message-content">${blocks}</div>
    </div>
  </article>`;
}

function renderState(state) {
  currentState = state;
  connectionStatus.textContent = state.connected ? 'CLI 已连接' : '连接中';
  connectionStatus.classList.toggle('connected', state.connected);
  phaseStatus.textContent = state.phase;
  phaseStatus.dataset.phase = state.phase;
  sessionId.textContent = state.sessionId ?? '等待首条消息';
  workspace.textContent = state.workspace;
  messageCount.textContent = String(state.timeline.length);
  sendButton.disabled = state.busy || !state.connected;
  messageInput.disabled = state.busy || !state.connected;

  if (state.lastError) {
    errorBanner.textContent = state.lastError;
    errorBanner.classList.remove('hidden');
  } else {
    errorBanner.classList.add('hidden');
  }

  timeline.innerHTML = state.timeline.length
    ? state.timeline.map(renderMessage).join('')
    : `<div class="empty-state panel">
        <span class="empty-icon">↳</span>
        <h2>还没有会话消息</h2>
        <p>从下方发送第一条输入，消息和工具事件会实时出现在这里。</p>
      </div>`;

  document.querySelectorAll('[data-edit-id]').forEach((button) => {
    button.addEventListener('click', () => openEditor(button.dataset.editId));
  });

  if (state.busy) {
    const activeCard = [...document.querySelectorAll('.message-card')].at(-1);
    activeCard?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }
}

async function requestJson(url, options = {}) {
  const response = await fetch(url, {
    ...options,
    headers: {
      'content-type': 'application/json',
      ...(options.headers ?? {}),
    },
  });
  const body = await response.json();
  if (!response.ok) {
    const error = new Error(body.error ?? body.result?.error ?? 'Request failed');
    error.body = body;
    throw error;
  }
  return body;
}

function resetPreview() {
  previewReady = false;
  previewPanel.classList.add('hidden');
  previewPanel.innerHTML = '';
  dialogError.classList.add('hidden');
  dialogError.textContent = '';
  applyButton.disabled = true;
}

function openEditor(targetId) {
  const target = currentState.timeline.find(
    (item) => item.id === targetId && item.active,
  );
  if (!target) return;
  editingTarget = target;
  editTargetId.textContent = target.id;
  editInput.value = target.text;
  resetPreview();
  dialog.showModal();
  editInput.focus();
}

previewButton.addEventListener('click', async () => {
  if (!editingTarget) return;
  resetPreview();
  previewButton.disabled = true;
  previewButton.textContent = '正在预览…';
  try {
    const preview = await requestJson(
      `/api/messages/${encodeURIComponent(editingTarget.id)}/rewind-preview`,
      { method: 'POST', body: '{}' },
    );
    previewReady = preview.status === 'ready';
    previewPanel.innerHTML = `<div class="preview-title">
        <strong>${previewReady ? '可以安全回退' : '当前不可回退'}</strong>
        <span class="preview-status">${escapeHtml(preview.status)}</span>
      </div>
      <div class="preview-grid">
        <div><span>移出消息</span><strong>${preview.removedMessageIds?.length ?? 0}</strong></div>
        <div><span>受影响文件</span><strong>${preview.filesChanged?.length ?? 0}</strong></div>
        <div><span>增 / 删行</span><strong>+${preview.insertions ?? 0} / -${preview.deletions ?? 0}</strong></div>
      </div>
      <code>retained leaf: ${escapeHtml(preview.retainedLeafId ?? 'null')}</code>
      ${preview.error ? `<p>${escapeHtml(preview.error)}</p>` : ''}`;
    previewPanel.classList.remove('hidden');
    applyButton.disabled = !previewReady;
  } catch (error) {
    dialogError.textContent = error.message;
    dialogError.classList.remove('hidden');
  } finally {
    previewButton.disabled = false;
    previewButton.textContent = '1. 重新预览 Rewind';
  }
});

applyButton.addEventListener('click', async () => {
  if (!editingTarget || !previewReady || !editInput.value.trim()) return;
  applyButton.disabled = true;
  applyButton.textContent = '正在回退并提交…';
  try {
    await requestJson(
      `/api/messages/${encodeURIComponent(editingTarget.id)}/edit`,
      {
        method: 'POST',
        body: JSON.stringify({ text: editInput.value.trim() }),
      },
    );
    dialog.close();
    editingTarget = null;
  } catch (error) {
    dialogError.textContent = error.message;
    dialogError.classList.remove('hidden');
  } finally {
    applyButton.textContent = '2. 回退并发送编辑内容';
    applyButton.disabled = !previewReady;
  }
});

editInput.addEventListener('input', () => {
  if (previewReady) resetPreview();
});

composer.addEventListener('submit', async (event) => {
  event.preventDefault();
  const text = messageInput.value.trim();
  if (!text || currentState?.busy) return;
  sendButton.disabled = true;
  try {
    await requestJson('/api/messages', {
      method: 'POST',
      body: JSON.stringify({ text }),
    });
    messageInput.value = '';
  } catch (error) {
    errorBanner.textContent = error.message;
    errorBanner.classList.remove('hidden');
  }
});

messageInput.addEventListener('keydown', (event) => {
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    composer.requestSubmit();
  }
});

const events = new EventSource('/api/events');
events.addEventListener('state', (event) => renderState(JSON.parse(event.data)));
events.onerror = () => {
  connectionStatus.textContent = '连接已断开';
  connectionStatus.classList.remove('connected');
};

const initialState = await requestJson('/api/state');
renderState(initialState);
