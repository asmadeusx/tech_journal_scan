// SPDX-License-Identifier: MIT
// tjscan GUI — логика UI для Wails v3.
// ВАЖНО: в v3 глобал называется `wails` (в v2 был `runtime`),
// а данные события лежат в `event.data` (в v2 — первым аргументом).
(function () {
  'use strict';

  // --- DOM ---
  const pathInput = document.getElementById('path-input');
  const btnStart = document.getElementById('btn-start');
  const btnStop = document.getElementById('btn-stop');
  const progressContainer = document.getElementById('progress-container');
  const progressFill = document.getElementById('progress-fill');
  const progressText = document.getElementById('progress-text');
  const statusEl = document.getElementById('status');
  const resultsEl = document.getElementById('results');
  const summaryText = document.getElementById('summary-text');
  const findingsList = document.getElementById('findings-list');
  const themeToggle = document.getElementById('theme-toggle');

  // --- Вкладки ---
  const tabs = document.querySelectorAll('.tab');
  tabs.forEach((tab) => {
    tab.addEventListener('click', () => {
      tabs.forEach((t) => t.classList.remove('active'));
      tab.classList.add('active');
      document.querySelectorAll('.tab-content').forEach((c) => (c.style.display = 'none'));
      document.getElementById('tab-' + tab.dataset.tab).style.display = 'block';
    });
  });

  // --- Тема (не зависит от Wails, работает сразу) ---
  let currentTheme = localStorage.getItem('tjscan-theme') || 'light';
  document.documentElement.setAttribute('data-theme', currentTheme);
  updateThemeIcon();
  themeToggle.addEventListener('click', () => {
    currentTheme = currentTheme === 'light' ? 'dark' : 'light';
    document.documentElement.setAttribute('data-theme', currentTheme);
    localStorage.setItem('tjscan-theme', currentTheme);
    updateThemeIcon();
  });
  function updateThemeIcon() {
    themeToggle.textContent = currentTheme === 'light' ? '🌙' : '☀️';
  }

  // --- Wails v3: глобал `wails` (fallback на `runtime` на всякий случай) ---
  function getWails() {
    return window.wails || window.runtime || null;
  }

  // Данные события: в v3 это event.data; устойчиво к обоим API.
  function payload(e) {
    if (e && typeof e === 'object' && 'data' in e) return e.data;
    return e;
  }

  // --- Подписка на события Go (после готовности runtime) ---
  function bindEvents(W) {
    W.Events.On('analysis:progress', (e) => {
      const d = payload(e);
      progressContainer.style.display = 'flex';
      const pct = Math.round(d.percent || 0);
      progressFill.style.width = pct + '%';
      progressText.textContent = pct + '%';
      statusEl.textContent = `Файлов: ${d.done}/${d.total}`;
      statusEl.className = 'status';
    });

    W.Events.On('analysis:done', (e) => {
      const d = payload(e);
      btnStart.disabled = false;
      btnStop.disabled = true;
      progressContainer.style.display = 'none';
      statusEl.textContent = `Готово: ${d.records} записей, ${d.files} файлов, формат ${d.format}`;
      statusEl.className = 'status success';
      resultsEl.style.display = 'block';
      summaryText.textContent = d.summary;
      renderFindings(parseFindings(d.summary));
    });

    W.Events.On('analysis:error', (e) => {
      btnStart.disabled = false;
      btnStop.disabled = true;
      progressContainer.style.display = 'none';
      statusEl.textContent = 'Ошибка: ' + payload(e);
      statusEl.className = 'status error';
    });

    W.Events.On('analysis:cancelled', (e) => {
      btnStart.disabled = false;
      btnStop.disabled = true;
      progressContainer.style.display = 'none';
      statusEl.textContent = payload(e);
      statusEl.className = 'status';
    });
  }

  // --- Ожидание глобала `wails` (asset-сервер инжектит его асинхронно) ---
  function waitForWails(cb, tries) {
    tries = tries || 0;
    const W = getWails();
    if (W && W.Events) { cb(W); return; }
    if (tries > 100) { // ~10 секунд
      statusEl.textContent = 'Ошибка: Wails runtime не доступен (проверь /wails/runtime.js)';
      statusEl.className = 'status error';
      return;
    }
    setTimeout(() => waitForWails(cb, tries + 1), 100);
  }

  let Wails = null;
  waitForWails((W) => {
    Wails = W;
    console.log('tjscan: Wails runtime ready');
    bindEvents(W);
  });

  // --- Кнопка "Анализировать" ---
  btnStart.addEventListener('click', () => {
    const path = pathInput.value.trim();
    if (!path) {
      statusEl.textContent = 'Укажите путь к логам';
      statusEl.className = 'status error';
      return;
    }
    if (!Wails) {
      statusEl.textContent = 'Ошибка: Wails runtime ещё не готов';
      statusEl.className = 'status error';
      return;
    }
    btnStart.disabled = true;
    btnStop.disabled = false;
    statusEl.textContent = 'Запуск анализа...';
    statusEl.className = 'status';
    resultsEl.style.display = 'none';
    Wails.Events.Emit('start:analysis', { path: path, workers: 0 });
  });

  // --- Кнопка "Стоп" ---
  btnStop.addEventListener('click', () => {
    if (Wails) Wails.Events.Emit('cancel:analysis', {});
  });

  // --- Парсинг находок из Markdown (упрощённый, для вкладки «Находки») ---
  function parseFindings(md) {
    const lines = (md || '').split('\n');
    const findings = [];
    let inFindings = false;
    for (const line of lines) {
      if (line.startsWith('## Находки')) { inFindings = true; continue; }
      if (inFindings && line.startsWith('## ')) break;
      if (inFindings && line.startsWith('| **')) {
        const cells = line.split('|').map((c) => c.trim()).filter(Boolean);
        if (cells.length >= 5) {
          findings.push({
            priority: cells[0].replace(/\*\*/g, ''),
            what: cells[1], why: cells[2], howCheck: cells[3],
            source: cells[4].replace(/`/g, ''),
          });
        }
      }
    }
    return findings;
  }

  function renderFindings(findings) {
    if (!findings.length) {
      findingsList.innerHTML = '<p>Рекомендаций нет.</p>';
      return;
    }
    findingsList.innerHTML = findings.map((f) => {
      const cls = f.priority === 'Критично' ? 'critical'
        : f.priority === 'Важно' ? 'warning' : 'info';
      return `<div class="finding ${cls}">
        <div class="finding-priority">${f.priority}</div>
        <div class="finding-what">${f.what}</div>
        <div class="finding-why">${f.why}</div>
      </div>`;
    }).join('');
  }
})();