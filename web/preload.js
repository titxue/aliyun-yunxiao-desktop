(() => {
  if (window.__yunxiaoDesktopBridged) return;
  window.__yunxiaoDesktopBridged = true;

  let activeWorkspaces = [];
  const workspaceListeners = new Set();
  let desktopInfo = { engines: { antigravityPath: '', antigravityInstallCmd: '', codexPath: '', claudePath: '', active: 'codex' }, activeWorkspace: '' };
  let installingAgy = false;
  let activeDrawerJobId = '';
  let drawerOpen = false;
  let drawerRawMode = false;
  let pollTimer = null;

  async function apiPost(path, body = {}) {
    const res = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body || {}),
    });
    return res.json();
  }

  function emitWorkspaces(next) {
    activeWorkspaces = Array.isArray(next) ? next.filter(Boolean) : [];
    for (const fn of workspaceListeners) {
      try { fn(activeWorkspaces); } catch {}
    }
  }

  // Expose full window.sidecar API expected by the existing Powertools workbench UI
  window.sidecar = {
    conversationId: 'desktop-session',
    fetch: (path, opts = {}) => {
      const headers = new Headers(opts.headers || {});
      if (!headers.has('Content-Type') && opts.body) {
        headers.set('Content-Type', 'application/json');
      }
      return fetch(path, { ...opts, headers });
    },
    getWorkspaceUris: async () => {
      if (activeWorkspaces.length === 0) {
        try {
          const info = await apiPost('/api/desktop_info', {});
          desktopInfo = info || desktopInfo;
          if (info?.activeWorkspace) {
            activeWorkspaces = [info.activeWorkspace];
          }
        } catch {}
      }
      return activeWorkspaces;
    },
    onWorkspaceChange: (cb) => {
      if (typeof cb === 'function') workspaceListeners.add(cb);
      return () => workspaceListeners.delete(cb);
    },
    ui: {
      openExternal: (url) => {
        if (!url) return;
        void apiPost('/api/desktop_open_external', { url });
      },
      setTabTitle: (title) => {
        if (title) {
          document.title = title;
          void apiPost('/api/desktop_set_title', { title });
        }
      },
      toggleConversation: (jobId) => {
        if (jobId) activeDrawerJobId = String(jobId);
        openAiDrawer(activeDrawerJobId);
      },
      addArtifactComment: (payload) => {
        const text = payload?.comment || '';
        if (text && navigator.clipboard?.writeText) {
          void navigator.clipboard.writeText(text);
        }
        showDesktopToast('已将上下文复制到剪贴板，可直接粘贴到 AI 工具');
      },
    },
    agent: {
      startConversation: async (prompt, title) => {
        const res = await apiPost('/api/desktop_ai_start', {
          prompt: String(prompt || ''),
          title: String(title || 'AI 任务'),
        });
        if (!res?.ok) {
          throw new Error(res?.error || '启动本地 AI 任务失败');
        }
        const jobId = res.conversationId || res.job?.id || '';
        activeDrawerJobId = jobId;
        updateAiHeaderBadge();
        // Open AI drawer immediately unless it's a background daily report (which has its own live banner + "打开会话" button)
        if (!String(title || '').startsWith('云效日报')) {
          openAiDrawer(jobId);
        }
        startJobPolling();
        return { conversationId: jobId };
      },
      sendMessage: async (prompt) => {
        return window.sidecar.agent.startConversation(prompt, 'AI 助手任务');
      },
    },
  };

  function showDesktopToast(msg) {
    const el = document.getElementById('global-toast');
    if (!el) return;
    el.className = 'pt-alert';
    el.innerHTML = `<div class="pt-alert-row"><span>${escapeHtml(msg)}</span></div>`;
    el.hidden = false;
    setTimeout(() => { el.hidden = true; }, 3200);
  }

  function escapeHtml(s) {
    return String(s ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function injectDesktopStyles() {
    if (document.getElementById('yx-desktop-style')) return;
    const style = document.createElement('style');
    style.id = 'yx-desktop-style';
    style.textContent = `
      .yx-dt-pill {
        appearance: none;
        display: inline-flex;
        align-items: center;
        gap: 6px;
        height: 30px;
        padding: 0 10px;
        border-radius: 9999px;
        border: 1px solid var(--pt-border);
        background: color-mix(in srgb, var(--pt-sec) 36%, var(--pt-card));
        color: var(--pt-fg-sec);
        font: 500 12px/1 var(--font);
        cursor: pointer;
        transition: background-color 120ms ease, color 120ms ease, border-color 120ms ease;
      }
      .yx-dt-pill:hover {
        background: var(--pt-sec);
        color: var(--pt-fg);
        border-color: var(--pt-border-strong);
      }
      .yx-dt-dot {
        width: 7px;
        height: 7px;
        border-radius: 9999px;
        background: var(--pt-green);
      }
      .yx-dt-dot.running {
        background: var(--pt-blue);
        animation: yxPulse 1.2s ease-in-out infinite;
      }
      @keyframes yxPulse {
        0%, 100% { opacity: 1; transform: scale(1); }
        50% { opacity: 0.45; transform: scale(0.85); }
      }
      #yx-ai-drawer-backdrop {
        position: fixed;
        inset: 0;
        background: rgba(0, 0, 0, 0.52);
        z-index: 9990;
        display: flex;
        justify-content: flex-end;
      }
      #yx-ai-drawer-backdrop[hidden] { display: none !important; }
      #yx-ai-drawer {
        width: min(640px, 92vw);
        height: 100%;
        background: var(--pt-bg);
        border-left: 1px solid var(--pt-border);
        display: flex;
        flex-direction: column;
        box-shadow: -12px 0 32px rgba(0, 0, 0, 0.35);
      }
      .yx-ai-head {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 10px;
        padding: 12px 16px;
        border-bottom: 1px solid var(--pt-border);
      }
      .yx-ai-body {
        flex: 1;
        overflow: auto;
        padding: 14px 16px;
        display: flex;
        flex-direction: column;
        gap: 12px;
      }
      .yx-ai-pre {
        margin: 0;
        padding: 12px 14px;
        border-radius: 10px;
        border: 1px solid var(--pt-border);
        background: var(--pt-card);
        color: var(--pt-fg);
        font: 12.5px/1.6 var(--mono);
        white-space: pre-wrap;
        word-break: break-word;
      }
      .yx-ai-md {
        padding: 14px 16px;
        border-radius: 10px;
        border: 1px solid var(--pt-border);
        background: var(--pt-card);
        color: var(--pt-fg);
        font: 13px/1.65 var(--font);
        word-break: break-word;
      }
      .yx-ai-md > :first-child { margin-top: 0; }
      .yx-ai-md > :last-child { margin-bottom: 0; }
      .yx-ai-md h3, .yx-ai-md h4 {
        margin: 14px 0 6px;
        font-size: 13.5px;
        font-weight: 600;
        color: var(--pt-fg);
      }
      .yx-ai-md p { margin: 6px 0; color: var(--pt-fg-sec); }
      .yx-ai-md ul, .yx-ai-md ol {
        margin: 6px 0;
        padding-left: 20px;
        color: var(--pt-fg-sec);
      }
      .yx-ai-md li { margin: 4px 0; }
      .yx-ai-md strong { color: var(--pt-fg); font-weight: 600; }
      .yx-ai-md code {
        padding: 1px 5px;
        border-radius: 4px;
        background: color-mix(in srgb, var(--pt-sec) 65%, transparent);
        font: 12px/1.4 var(--mono);
        color: var(--pt-fg);
      }
      .yx-ai-md pre {
        margin: 8px 0;
        padding: 10px 12px;
        border-radius: 8px;
        border: 1px solid var(--pt-border);
        background: var(--pt-bg);
        overflow-x: auto;
      }
      .yx-ai-md pre code {
        padding: 0;
        background: transparent;
      }
      .yx-ai-md hr {
        border: 0;
        border-top: 1px solid var(--pt-border);
        margin: 12px 0;
      }
      .yx-ai-md a {
        color: var(--pt-blue);
        text-decoration: none;
      }
      .yx-ai-md a:hover { text-decoration: underline; }
      .yx-ai-saved-bar {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 10px;
        padding: 9px 12px;
        border-radius: 10px;
        border: 1px solid color-mix(in srgb, var(--pt-green) 35%, var(--pt-border));
        background: color-mix(in srgb, var(--pt-green) 10%, var(--pt-card));
        font-size: 12.5px;
        color: var(--pt-fg);
      }
      .yx-ai-job-tabs {
        display: flex;
        gap: 6px;
        overflow-x: auto;
        padding-bottom: 2px;
      }
      .yx-ai-install-banner {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 10px;
        padding: 10px 12px;
        border-radius: 10px;
        border: 1px solid var(--pt-border);
        background: color-mix(in srgb, var(--pt-sec) 28%, var(--pt-card));
        font-size: 12px;
        color: var(--pt-fg-sec);
      }
      .yx-ai-install-banner code {
        font: 11.5px/1.4 var(--mono);
        color: var(--pt-fg);
      }
    `;
    document.head.appendChild(style);
  }

  function renderDesktopMarkdown(md) {
    const raw = String(md ?? '').replace(/\r\n/g, '\n').trim();
    if (!raw) return '<div class="pt-muted">（无输出）</div>';
    const lines = raw.split('\n');
    const out = [];
    let inCode = false;
    let codeLines = [];
    let listType = '';

    const formatInline = (text) => {
      const tokens = [];
      const stash = (html) => {
        const idx = tokens.length;
        tokens.push(html);
        return `\u0000TOK${idx}\u0000`;
      };
      let s = escapeHtml(text);
      s = s.replace(/`([^`]+)`/g, (_, c) => stash(`<code>${c}</code>`));
      s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_, label, url) =>
        stash(`<a href="${url}" data-dt-ext-url="${url}">${label}</a>`)
      );
      s = s.replace(/(https?:\/\/[^\s<>"')\]，。；！？、]+)/g, (url) =>
        stash(`<a href="${url}" data-dt-ext-url="${url}">${url}</a>`)
      );
      s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
      s = s.replace(/(?<!\*)\*([^*]+)\*(?!\*)/g, '<em>$1</em>');
      return s.replace(/\u0000TOK(\d+)\u0000/g, (_, i) => tokens[Number(i)]);
    };

    const closeList = () => {
      if (listType) {
        out.push(`</${listType}>`);
        listType = '';
      }
    };

    for (const line of lines) {
      const trimmed = line.trim();
      if (trimmed.startsWith('```')) {
        closeList();
        if (inCode) {
          out.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
          codeLines = [];
          inCode = false;
        } else {
          inCode = true;
        }
        continue;
      }
      if (inCode) {
        codeLines.push(line);
        continue;
      }
      if (!trimmed) {
        closeList();
        continue;
      }
      if (/^-{3,}$/.test(trimmed) || /^\*{3,}$/.test(trimmed)) {
        closeList();
        out.push('<hr>');
        continue;
      }
      const hMatch = trimmed.match(/^(#{1,6})\s+(.+)$/);
      if (hMatch) {
        closeList();
        const tag = hMatch[1].length <= 2 ? 'h3' : 'h4';
        out.push(`<${tag}>${formatInline(hMatch[2])}</${tag}>`);
        continue;
      }
      const ulMatch = line.match(/^\s*[-*•]\s+(.+)$/);
      if (ulMatch) {
        if (listType && listType !== 'ul') closeList();
        if (!listType) {
          out.push('<ul>');
          listType = 'ul';
        }
        out.push(`<li>${formatInline(ulMatch[1])}</li>`);
        continue;
      }
      const olMatch = line.match(/^\s*\d+[.)、]\s+(.+)$/);
      if (olMatch) {
        if (listType && listType !== 'ol') closeList();
        if (!listType) {
          out.push('<ol>');
          listType = 'ol';
        }
        out.push(`<li>${formatInline(olMatch[1])}</li>`);
        continue;
      }
      closeList();
      out.push(`<p>${formatInline(trimmed)}</p>`);
    }
    closeList();
    if (inCode && codeLines.length > 0) {
      out.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
    }
    return out.join('');
  }

  function formatJobTime(tsMs) {
    if (!tsMs) return '';
    try {
      const d = new Date(Number(tsMs));
      if (Number.isNaN(d.getTime())) return '';
      const pad = (n) => String(n).padStart(2, '0');
      const now = new Date();
      const sameDay = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
      return sameDay
        ? `${pad(d.getHours())}:${pad(d.getMinutes())}`
        : `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
    } catch {
      return '';
    }
  }

  function engineLabel(eng) {
    if (eng === 'antigravity') return 'Antigravity';
    if (eng === 'codex') return 'Codex';
    if (eng === 'claude') return 'Claude';
    return '复制 Prompt';
  }

  async function updateAiHeaderBadge() {
    const btn = document.getElementById('btn-dt-ai');
    if (!btn) return;
    try {
      const [info, jobsRes] = await Promise.all([
        apiPost('/api/desktop_info', {}),
        apiPost('/api/desktop_ai_jobs', {}),
      ]);
      desktopInfo = info || desktopInfo;
      const jobs = jobsRes?.jobs || [];
      const running = jobs.filter((j) => j.status === 'running').length;
      const activeEng = desktopInfo?.engines?.active || 'codex';
      const dot = btn.querySelector('.yx-dt-dot');
      const label = btn.querySelector('.yx-dt-ai-label');
      if (dot) dot.className = `yx-dt-dot${running > 0 ? ' running' : ''}`;
      if (label) {
        label.textContent = running > 0 ? `${engineLabel(activeEng)} (${running})` : engineLabel(activeEng);
      }
    } catch {}
  }

  async function renderAiDrawer() {
    const backdrop = document.getElementById('yx-ai-drawer-backdrop');
    const body = document.getElementById('yx-ai-drawer-body');
    const engGroup = document.getElementById('yx-ai-engine-group');
    if (!backdrop || !body || backdrop.hidden) return;

    const [info, jobsRes] = await Promise.all([
      apiPost('/api/desktop_info', {}).catch(() => desktopInfo),
      apiPost('/api/desktop_ai_jobs', {}).catch(() => ({ jobs: [] })),
    ]);
    desktopInfo = info || desktopInfo;
    const engines = desktopInfo?.engines || {};
    const jobs = jobsRes?.jobs || [];

    if (engGroup) {
      const opts = [
        { id: 'antigravity', label: 'Antigravity', available: Boolean(engines.antigravityPath), hint: '未检测到 agy CLI，可在下方一键安装' },
        { id: 'codex', label: 'Codex CLI', available: Boolean(engines.codexPath), hint: '本机未检测到 codex CLI' },
        { id: 'claude', label: 'Claude Code', available: Boolean(engines.claudePath), hint: '本机未检测到 claude CLI' },
        { id: 'copy', label: '仅复制 Prompt', available: true, hint: '' },
      ];
      engGroup.innerHTML = opts
        .map(
          (o) => `<button type="button" class="pt-price-mode-btn" data-dt-eng="${o.id}" aria-pressed="${String(engines.active === o.id)}" ${!o.available ? `disabled title="${escapeHtml(o.hint)}"` : ''}>${o.label}</button>`
        )
        .join('');
      engGroup.querySelectorAll('[data-dt-eng]').forEach((b) => {
        b.addEventListener('click', async () => {
          await apiPost('/api/desktop_set_ai_engine', { engine: b.dataset.dtEng });
          await updateAiHeaderBadge();
          await renderAiDrawer();
        });
      });
    }

    const agyBannerHtml = !engines.antigravityPath
      ? `<div class="yx-ai-install-banner">
          <div style="min-width:0;">
            <strong style="color:var(--pt-fg);display:block;margin-bottom:2px;">启用 Antigravity 引擎</strong>
            <span>安装官方 <code>agy</code> CLI 后即可在桌面端直接调用 Antigravity（自动共享本机 Antigravity 登录态）。</span>
          </div>
          <div class="pt-toolbar" style="gap:6px;flex-shrink:0;">
            <button type="button" id="btn-dt-copy-agy-cmd" class="pt-btn pt-btn-sm">复制命令</button>
            <button type="button" id="btn-dt-install-agy" class="pt-btn pt-btn-sm pt-btn-subtle" ${installingAgy ? 'disabled' : ''}>${installingAgy ? '安装中...' : '一键安装 agy'}</button>
          </div>
        </div>`
      : '';

    const bindAgyBanner = () => {
      document.getElementById('btn-dt-copy-agy-cmd')?.addEventListener('click', () => {
        const cmd = engines.antigravityInstallCmd || 'irm https://antigravity.google/cli/install.ps1 | iex';
        void navigator.clipboard?.writeText(cmd);
        showDesktopToast('已复制 Antigravity CLI 安装命令');
      });
      document.getElementById('btn-dt-install-agy')?.addEventListener('click', async () => {
        if (installingAgy) return;
        installingAgy = true;
        void renderAiDrawer();
        try {
          const res = await apiPost('/api/desktop_install_agy', {});
          if (!res?.ok) {
            showDesktopToast(res?.error || '安装 Antigravity CLI 失败');
          } else {
            showDesktopToast('Antigravity CLI 安装成功，已自动切换为默认引擎');
          }
        } catch (err) {
          showDesktopToast(`安装失败：${err?.message || err}`);
        } finally {
          installingAgy = false;
          await updateAiHeaderBadge();
          await renderAiDrawer();
        }
      });
    };

    if (jobs.length === 0) {
      body.innerHTML = `${agyBannerHtml}<div class="pt-empty-state"><strong>暂无 AI 任务</strong><div class="pt-muted">点击页面中的「AI 写今日日报」「发起 AI Review」「联合 AI Review」或「AI 开始开发」，将自动调用本机 ${escapeHtml(engineLabel(engines.active))} 执行并实时展示结果。</div></div>`;
      bindAgyBanner();
      return;
    }

    if (!activeDrawerJobId || !jobs.some((j) => j.id === activeDrawerJobId)) {
      activeDrawerJobId = jobs[0].id;
    }
    const cur = jobs.find((j) => j.id === activeDrawerJobId) || jobs[0];
    const statusText = cur.status === 'running' ? '执行中...' : cur.status === 'done' ? '已完成' : '执行失败';
    const statusCls = cur.status === 'running' ? 'pt-pill-info' : cur.status === 'done' ? 'pt-pill-open' : 'pt-pill-closed';

    const rawOutput = cur.output || (cur.status === 'running' ? `正在调用本机 ${engineLabel(cur.engine)} 处理中，请稍候...` : '(无输出)');
    const savedBannerHtml = cur.savedDailyUrl
      ? `<div class="yx-ai-saved-bar">
          <span>已自动写入云效日报${cur.dailyDate ? `（${escapeHtml(cur.dailyDate)}）` : ''}</span>
          <button type="button" id="btn-dt-open-saved-daily" class="pt-btn pt-btn-sm pt-btn-subtle">在云效查看</button>
        </div>`
      : '';
    const displayContentHtml = drawerRawMode
      ? `<pre class="yx-ai-pre">${escapeHtml(rawOutput)}</pre>`
      : `<div class="yx-ai-md">${renderDesktopMarkdown(rawOutput)}</div>`;

    body.innerHTML = `
      ${agyBannerHtml}
      <div class="pt-toolbar" style="justify-content:space-between;gap:8px;">
        <div class="yx-ai-job-tabs" style="flex:1;min-width:0;">
          ${jobs
            .slice(0, 20)
            .map(
              (j) => `<button type="button" class="pt-btn pt-btn-sm ${j.id === cur.id ? 'pt-btn-subtle' : ''}" data-pick-job="${escapeHtml(j.id)}" title="${escapeHtml(j.title)} · ${escapeHtml(formatJobTime(j.startedAt))}">${escapeHtml(j.title)}</button>`
            )
            .join('')}
        </div>
        <button type="button" id="btn-dt-clear-jobs" class="pt-btn pt-btn-sm" style="flex-shrink:0;" title="清空已完成的历史记录">清空历史</button>
      </div>
      <div class="pt-toolbar" style="justify-content:space-between;">
        <div class="pt-toolbar" style="gap:8px;">
          <span class="pt-pill ${statusCls}">${statusText}</span>
          <span class="pt-chip-tag">${escapeHtml(engineLabel(cur.engine))}</span>
          <span class="pt-muted" style="font-size:12px;">${escapeHtml(cur.title)}${cur.startedAt ? ` · ${escapeHtml(formatJobTime(cur.startedAt))}` : ''}</span>
        </div>
        <div class="pt-toolbar" style="gap:6px;">
          <button type="button" id="btn-dt-toggle-raw" class="pt-btn pt-btn-sm">${drawerRawMode ? '渲染视图' : '原始文本'}</button>
          <button type="button" id="btn-dt-copy-prompt" class="pt-btn pt-btn-sm">复制 Prompt</button>
          <button type="button" id="btn-dt-copy-output" class="pt-btn pt-btn-sm pt-btn-subtle">复制结果</button>
          ${cur.status !== 'running' ? `<button type="button" id="btn-dt-delete-job" class="pt-btn pt-btn-sm" title="删除此条记录">删除</button>` : ''}
        </div>
      </div>
      ${savedBannerHtml}
      ${displayContentHtml}
    `;

    bindAgyBanner();
    document.getElementById('btn-dt-clear-jobs')?.addEventListener('click', async () => {
      await apiPost('/api/desktop_ai_clear', {});
      activeDrawerJobId = '';
      await updateAiHeaderBadge();
      await renderAiDrawer();
      showDesktopToast('已清空 AI 历史记录');
    });
    document.getElementById('btn-dt-delete-job')?.addEventListener('click', async () => {
      await apiPost('/api/desktop_ai_delete', { id: cur.id });
      activeDrawerJobId = '';
      await updateAiHeaderBadge();
      await renderAiDrawer();
    });
    document.getElementById('btn-dt-toggle-raw')?.addEventListener('click', () => {
      drawerRawMode = !drawerRawMode;
      void renderAiDrawer();
    });
    document.getElementById('btn-dt-open-saved-daily')?.addEventListener('click', () => {
      if (cur.savedDailyUrl) window.sidecar.ui.openExternal(cur.savedDailyUrl);
    });
    body.querySelectorAll('[data-dt-ext-url]').forEach((a) => {
      a.addEventListener('click', (e) => {
        e.preventDefault();
        if (a.dataset.dtExtUrl) window.sidecar.ui.openExternal(a.dataset.dtExtUrl);
      });
    });
    body.querySelectorAll('[data-pick-job]').forEach((b) => {
      b.addEventListener('click', () => {
        activeDrawerJobId = b.dataset.pickJob;
        void renderAiDrawer();
      });
    });
    document.getElementById('btn-dt-copy-prompt')?.addEventListener('click', () => {
      void navigator.clipboard?.writeText(cur.prompt || '');
      showDesktopToast('已复制完整 Prompt');
    });
    document.getElementById('btn-dt-copy-output')?.addEventListener('click', () => {
      void navigator.clipboard?.writeText(cur.output || '');
      showDesktopToast('已复制 AI 输出结果');
    });
  }

  function openAiDrawer(jobId) {
    if (jobId) activeDrawerJobId = jobId;
    ensureAiDrawerDom();
    const backdrop = document.getElementById('yx-ai-drawer-backdrop');
    if (backdrop) {
      backdrop.hidden = false;
      drawerOpen = true;
      void renderAiDrawer();
      startJobPolling();
    }
  }

  function closeAiDrawer() {
    const backdrop = document.getElementById('yx-ai-drawer-backdrop');
    if (backdrop) backdrop.hidden = true;
    drawerOpen = false;
  }

  function ensureAiDrawerDom() {
    if (document.getElementById('yx-ai-drawer-backdrop')) return;
    const wrap = document.createElement('div');
    wrap.id = 'yx-ai-drawer-backdrop';
    wrap.hidden = true;
    wrap.innerHTML = `
      <div id="yx-ai-drawer" role="dialog" aria-label="本地 AI 执行中心">
        <div class="yx-ai-head">
          <div class="pt-toolbar" style="gap:10px;">
            <strong style="font-size:14px;">本地 AI 引擎</strong>
            <div id="yx-ai-engine-group" class="pt-price-mode" role="group" aria-label="选择本地 AI 引擎"></div>
          </div>
          <button id="btn-dt-close-ai" class="pt-icon-btn" type="button" aria-label="关闭">
            <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 4l8 8M12 4l-8 8"/></svg>
          </button>
        </div>
        <div id="yx-ai-drawer-body" class="yx-ai-body"></div>
      </div>
    `;
    wrap.addEventListener('click', (e) => {
      if (e.target === wrap) closeAiDrawer();
    });
    document.body.appendChild(wrap);
    document.getElementById('btn-dt-close-ai')?.addEventListener('click', closeAiDrawer);
  }

  function startJobPolling() {
    if (pollTimer) return;
    pollTimer = setInterval(async () => {
      try {
        const res = await apiPost('/api/desktop_ai_jobs', {});
        const jobs = res?.jobs || [];
        const hasRunning = jobs.some((j) => j.status === 'running');
        await updateAiHeaderBadge();
        if (drawerOpen) await renderAiDrawer();
        if (!hasRunning && !drawerOpen) {
          clearInterval(pollTimer);
          pollTimer = null;
        }
      } catch {}
    }, 1500);
  }

  function mountDesktopControls() {
    injectDesktopStyles();
    ensureAiDrawerDom();

    const headerActions = document.querySelector('.pt-header-actions');
    if (!headerActions || document.getElementById('btn-dt-ai')) return;

    const wsBtn = document.createElement('button');
    wsBtn.id = 'btn-dt-workspace';
    wsBtn.type = 'button';
    wsBtn.className = 'yx-dt-pill';
    wsBtn.title = '选择本地工作区文件夹（自动识别当前仓库与分支）';
    wsBtn.innerHTML = `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.25 4.25A1.25 1.25 0 0 1 3.5 3h3l1.25 1.5h4.75a1.25 1.25 0 0 1 1.25 1.25v6A1.25 1.25 0 0 1 12.5 13h-9a1.25 1.25 0 0 1-1.25-1.25v-7.5Z"/></svg><span>工作区</span>`;
    wsBtn.addEventListener('click', async () => {
      const res = await apiPost('/api/desktop_pick_workspace', {});
      if (res?.ok && res.workspace) {
        emitWorkspaces([res.workspace]);
      }
    });

    const aiBtn = document.createElement('button');
    aiBtn.id = 'btn-dt-ai';
    aiBtn.type = 'button';
    aiBtn.className = 'yx-dt-pill';
    aiBtn.title = '切换本地 AI 引擎（Antigravity / Codex / Claude）及查看执行记录';
    aiBtn.innerHTML = `<span class="yx-dt-dot"></span><span class="yx-dt-ai-label">AI</span>`;
    aiBtn.addEventListener('click', () => openAiDrawer());

    headerActions.prepend(aiBtn);
    headerActions.prepend(wsBtn);
    void updateAiHeaderBadge();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', mountDesktopControls);
  } else {
    mountDesktopControls();
  }
})();
