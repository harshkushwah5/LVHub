(function() {
  'use strict';

  const api = {
    health:       '/api/health',
    pnlToday:     '/api/paper/pnl?period=today',
    paperOpen:    '/api/paper/positions?status=open',
    market:       '/api/realtime/quotes',
    composerSum:  '/api/composer/strategies?status=all',
    riskState:    '/api/risk/state',
    leaderboard:  '/api/composer/leaderboard?days=30&min_trades=10',
    signals:      '/api/signals?limit=15',
    audit:        '/api/audit?limit=20',
    bridgeStatus: '/api/bridge/status',
    sseStream:    '/api/events/stream?filter=signal_fired,trade_opened,trade_closed,risk_alert',
  };

  const el = (id) => document.getElementById(id);
  const fmtINR = (n) => (n >= 0 ? '+' : '') + '₹' + Math.round(n).toLocaleString('en-IN');
  const fmtPct = (n) => (n >= 0 ? '+' : '') + n.toFixed(1) + '%';
  const sign = (n) => n > 0 ? 'positive' : n < 0 ? 'negative' : '';

  // Clock (IST)
  function tickClock() {
    const now = new Date();
    const ist = new Date(now.toLocaleString('en-US', { timeZone: 'Asia/Kolkata' }));
    el('clock').textContent = 'IST ' + ist.toTimeString().slice(0, 8);
  }
  setInterval(tickClock, 1000);
  tickClock();

  let healthCount = 0, healthOk = 0, lastSuccessAt = null;
  async function get(url) {
    healthCount++;
    try {
      const r = await fetch(url, { credentials: 'include' });
      if (!r.ok) throw new Error(r.status);
      healthOk++;
      lastSuccessAt = Date.now();
      return await r.json();
    } catch (e) {
      console.warn('fetch failed', url, e);
      return null;
    }
  }

  function updateSystemStatus() {
    const dot = el('status-dot');
    const text = el('status-text');
    if (healthCount === 0) return;
    const staleSec = lastSuccessAt ? Math.round((Date.now() - lastSuccessAt) / 1000) : 999;
    if (!lastSuccessAt || staleSec > 30) {
      dot.className = 'dot red';
      const ts = lastSuccessAt ? new Date(lastSuccessAt).toTimeString().slice(0, 8) : 'never';
      text.textContent = `stale / offline · last ${ts}`;
      return;
    }
    const rate = healthOk / healthCount;
    if (rate > 0.95) { dot.className = 'dot green'; text.textContent = 'all systems normal'; }
    else if (rate > 0.6) { dot.className = 'dot yellow'; text.textContent = 'degraded'; }
    else { dot.className = 'dot red'; text.textContent = 'issues'; }
  }

  async function refreshPnL() {
    const d = await get(api.pnlToday);
    if (!d) return;
    const pnl = d.net_pnl != null ? d.net_pnl : (d.total_pnl || 0);
    const total = (d.open_count || 0) + (d.closed_count || 0);
    el('pnl-value').textContent = fmtINR(pnl);
    el('pnl-detail').textContent = `${total} trades · ${d.open_count || 0} open / ${d.closed_count || 0} closed`;
    const card = el('card-pnl');
    card.classList.remove('positive', 'negative');
    if (pnl > 0) card.classList.add('positive');
    else if (pnl < 0) card.classList.add('negative');
  }

  async function refreshMarket() {
    const d = await get(api.market);
    if (!d) return;
    const n = d.nifty || {};
    const b = d.banknifty || {};
    const v = d.vix || {};
    el('market-nifty').textContent = `NIFTY ${n.ltp ? n.ltp.toLocaleString() : '—'} ${arrowPct(n.change_pct)}`;
    el('market-banknifty').textContent = `BANKNIFTY ${b.ltp ? b.ltp.toLocaleString() : '—'} ${arrowPct(b.change_pct)}`;
    el('market-vix').textContent = `VIX ${v.value != null ? v.value.toFixed(1) : '—'} · ${v.regime || '—'}`;
  }
  function arrowPct(pct) {
    if (pct == null) return '';
    const arrow = pct > 0 ? '▲' : pct < 0 ? '▼' : '—';
    return `${arrow}${Math.abs(pct).toFixed(2)}%`;
  }

  async function refreshComposer() {
    const d = await get(api.composerSum);
    if (!d) return;
    const by = { paper: 0, live: 0, retired: 0, recommend_live: 0 };
    (d.strategies || []).forEach(s => { by[s.status] = (by[s.status] || 0) + 1; });
    el('composer-paper').textContent = `${by.paper} paper`;
    el('composer-live').textContent = `${by.live} live`;
    el('composer-retired').textContent = `${by.retired} retired`;
  }

  async function refreshRisk() {
    const d = await get(api.riskState);
    if (!d) return;
    el('risk-killswitch').textContent = `Kill: ${d.kill_switch_active ? 'ON ⚠' : 'OFF'}`;
    el('risk-drawdown').textContent = `DD: ${fmtPct(d.drawdown_pct || 0)}`;
    el('risk-budget').textContent = `Budget: ${d.trades_count || 0}/${d.max_positions || '—'}`;
    el('card-risk').classList.toggle('negative', !!d.kill_switch_active);
  }

  async function refreshPositions() {
    const d = await get(api.paperOpen);
    if (!d) return;
    const rows = d.positions || [];
    el('pos-count').textContent = rows.length;
    const tbody = el('positions-body');
    if (rows.length === 0) {
      tbody.innerHTML = '<tr><td colspan="8" class="empty">No open positions</td></tr>';
      return;
    }
    tbody.innerHTML = rows.map((p, i) => {
      const pnl = p.unrealized_pnl || 0;
      const age = ageMin(p.opened_at);
      return `<tr>
        <td>${i + 1}</td>
        <td>${p.symbol}</td>
        <td>${p.strike}</td>
        <td>${p.option_type}</td>
        <td>${p.entry_premium}</td>
        <td>${p.current_premium}</td>
        <td class="${sign(pnl)}">${fmtINR(pnl)}</td>
        <td>${age}</td>
      </tr>`;
    }).join('');
  }

  async function refreshLeaderboard() {
    const d = await get(api.leaderboard);
    if (!d) return;
    const rows = d.leaderboard || d.entries || [];
    const tbody = el('leaderboard-body');
    if (rows.length === 0) {
      tbody.innerHTML = '<tr><td colspan="5" class="empty">No entries yet</td></tr>';
      return;
    }
    tbody.innerHTML = rows.slice(0, 10).map((s, i) => `
      <tr>
        <td>${i + 1}</td>
        <td>${s.strategy_name || s.name || ('#' + s.strategy_id)}</td>
        <td>${s.paper_trades}</td>
        <td>${(s.win_rate * 100).toFixed(0)}%</td>
        <td class="${sign(s.baseline_delta)}">${fmtPct((s.baseline_delta || 0) * 100)}</td>
      </tr>
    `).join('');
  }

  async function refreshSignals() {
    const d = await get(api.signals);
    if (!d) return;
    const feed = el('signals-feed');
    if (feed.dataset.sseActive === '1') return;
    const rows = d.signals || [];
    if (rows.length === 0) {
      feed.innerHTML = '<li><span class="time">—</span><span>No signals yet</span></li>';
      return;
    }
    feed.innerHTML = rows.map(s => `
      <li>
        <span class="time">${fmtTime(s.created_at)}</span>
        <span>${s.agent_name}</span>
        <span>${s.symbol} → ${s.direction} · ${((s.strength || 0) * 100).toFixed(0)}%</span>
      </li>
    `).join('');
  }

  async function refreshAudit() {
    const d = await get(api.audit);
    if (!d) return;
    const rows = d.entries || [];
    el('audit-feed').innerHTML = rows.map(e => `
      <li>
        <span class="time">${fmtTime(e.created_at)}</span>
        <span>${e.action}</span>
        <span style="color:var(--text-dim)">${e.actor}</span>
        <span>${(e.details && (e.details.summary || e.details.reason)) || e.target || ''}</span>
      </li>
    `).join('');
  }

  function fmtTime(iso) {
    try {
      const d = new Date(iso);
      return d.toTimeString().slice(0, 5);
    } catch { return '—'; }
  }
  function ageMin(iso) {
    try {
      const d = new Date(iso);
      const min = Math.round((Date.now() - d.getTime()) / 60000);
      return min < 60 ? `${min}m` : `${Math.floor(min / 60)}h${min % 60}m`;
    } catch { return '—'; }
  }

  function attachSSE() {
    const indicator = el('sse-indicator');
    const feed = el('signals-feed');

    function connect() {
      const ev = new EventSource(api.sseStream, { withCredentials: true });
      ev.onopen = () => { indicator.className = 'dot green'; };
      ev.onerror = () => {
        indicator.className = 'dot red';
        ev.close();
        setTimeout(connect, 5000);
      };

      ev.addEventListener('signal_fired', (e) => { feed.dataset.sseActive = '1'; prependFeed('signal', JSON.parse(e.data)); });
      ev.addEventListener('trade_opened', (e) => { feed.dataset.sseActive = '1'; prependFeed('open', JSON.parse(e.data)); });
      ev.addEventListener('trade_closed', (e) => { feed.dataset.sseActive = '1'; prependFeed('close', JSON.parse(e.data)); });
      ev.addEventListener('risk_alert',   (e) => { feed.dataset.sseActive = '1'; prependFeed('alert', JSON.parse(e.data)); });
    }

    function prependFeed(kind, data) {
      const time = new Date().toTimeString().slice(0, 5);
      let text = '';
      switch (kind) {
        case 'signal':  text = `${data.symbol || ''} → ${data.direction || ''} · conf ${((data.confidence || 0) * 100).toFixed(0)}%`; break;
        case 'open':    text = `trade opened ${data.symbol} ${data.direction} @ ${data.entry_price}`; break;
        case 'close':   text = `trade closed ${data.symbol} pnl=${fmtINR(data.pnl || 0)}`; break;
        case 'alert':   text = `⚠ ${data.alert || ''}`; break;
      }
      const li = document.createElement('li');
      li.innerHTML = `<span class="time">${time}</span><span>${kind}</span><span>${text}</span>`;
      feed.insertBefore(li, feed.firstChild);
      while (feed.childElementCount > 50) feed.removeChild(feed.lastChild);
    }

    connect();
  }

  async function refreshBridge() {
    const d = await get(api.bridgeStatus);
    if (!d) return;
    const state = !d.enabled ? 'disabled' : (d.dry_run ? 'dry-run ✓' : 'LIVE ⚡');
    el('bridge-state').textContent = `State: ${state}`;
    el('bridge-sent').textContent = `Sent today: ${d.sent_today || 0}`;
    el('bridge-counts').textContent = `Acked: ${d.acked || 0} / Rejected: ${d.rejected || 0}`;
  }

  async function refreshAll() {
    healthCount = 0;
    healthOk = 0;
    await Promise.all([
      refreshPnL(), refreshMarket(), refreshComposer(), refreshRisk(),
      refreshPositions(), refreshLeaderboard(), refreshSignals(), refreshAudit(), refreshBridge(),
    ]);
    updateSystemStatus();
  }
  refreshAll();
  setInterval(refreshAll, 10000);
  attachSSE();
})();
