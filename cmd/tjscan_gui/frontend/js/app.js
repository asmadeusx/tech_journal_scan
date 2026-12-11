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

  // Храним исходный Markdown для экспорта
  let currentMarkdown = '';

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
      // Склонение
      const filesWord = pluralizeRu(d.files, ['файл', 'файла', 'файлов']);
      const recordsWord = pluralizeRu(d.records, ['запись', 'записи', 'записей']);
      statusEl.textContent = `Готово: ${d.records} ${recordsWord}, ${d.files} ${filesWord}, формат ${d.format}`;
      statusEl.className = 'status success';
      resultsEl.style.display = 'block';
      // Сохраняем данные для экспорта и кликабельности
      currentMarkdown = d.summary || '';
      currentTops = {
        topCalls: d.topCalls || [],
        topDb:    d.topDb    || [],
        topLocks: d.topLocks || [],
      };
      // Рендер Markdown как HTML-таблицы
      const summaryHtml = document.getElementById('summary-html');
      if (summaryHtml) summaryHtml.innerHTML = renderMarkdown(d.summary);
      renderFindings(parseFindings(d.summary));
      // Делаем строки кликабельными после рендера
      setTimeout(makeRowsClickable, 50);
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

  // --- Склонение для русского языка ---
  // forms = ['единичная', '2-4', '5-20/мн']
  function pluralizeRu(n, forms) {
    const mod10 = n % 10;
    const mod100 = n % 100;
    if (mod10 === 1 && mod100 !== 11) return forms[0];
    if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return forms[1];
    return forms[2];
  }

  // --- Простой парсер Markdown → HTML (без внешних библиотек) ---
  function renderMarkdown(md) {
    if (!md) return '';
    const lines = md.split('\n');
    const out = [];
    let i = 0;
    while (i < lines.length) {
      const line = lines[i];
      // Заголовки
      if (line.startsWith('# ')) {
        out.push(`<h1>${inline(line.slice(2))}</h1>`);
        i++;
      } else if (line.startsWith('## ')) {
        out.push(`<h2>${inline(line.slice(3))}</h2>`);
        i++;
      } else if (line.startsWith('### ')) {
        out.push(`<h3>${inline(line.slice(4))}</h3>`);
        i++;
      }
      // Таблица (строка начинается и заканчивается на |)
      else if (line.startsWith('|') && line.endsWith('|')) {
        const tableLines = [];
        while (i < lines.length && lines[i].startsWith('|') && lines[i].endsWith('|')) {
          tableLines.push(lines[i]);
          i++;
        }
        out.push(renderTable(tableLines));
      }
      // Горизонтальная линия
      else if (line.trim().startsWith('---')) {
        out.push('<hr>');
        i++;
      }
      // Пустая строка
      else if (line.trim() === '') {
        i++;
      }
      // Параграф (обычный текст)
      else {
        const para = [];
        while (i < lines.length &&
          lines[i].trim() !== '' &&
          !lines[i].startsWith('#') &&
          !lines[i].startsWith('|') &&
          !lines[i].trim().startsWith('---')) {
          para.push(lines[i]);
          i++;
        }
        out.push(`<p>${inline(para.join(' '))}</p>`);
      }
    }
    return out.join('\n');
  }

  function renderTable(lines) {
    if (lines.length < 2) return '';
    const parseRow = (line) => line.split('|').slice(1, -1).map(c => c.trim());
    const headers = parseRow(lines[0]);
    const alignLine = parseRow(lines[1]);
    const aligns = alignLine.map(c => {
      if (c.startsWith(':') && c.endsWith(':')) return 'center';
      if (c.endsWith(':')) return 'right';
      if (c.startsWith(':')) return 'left';
      return '';
    });
    let html = '<table><thead><tr>';
    headers.forEach((h, idx) => {
      const align = aligns[idx] ? ` style="text-align:${aligns[idx]}"` : '';
      html += `<th${align}>${inline(h)}</th>`;
    });
    html += '</tr></thead><tbody>';
    for (let r = 2; r < lines.length; r++) {
      const cells = parseRow(lines[r]);
      html += '<tr>';
      cells.forEach((c, idx) => {
        const align = aligns[idx] ? ` style="text-align:${aligns[idx]}"` : '';
        html += `<td${align}>${inline(c)}</td>`;
      });
      html += '</tr>';
    }
    html += '</tbody></table>';
    return html;
  }

  function inline(text) {
    // **bold**
    text = text.replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>');
    // _italic_
    text = text.replace(/_(.+?)_/g, '<em>$1</em>');
    // `code`
    text = text.replace(/`([^`]+)`/g, '<code>$1</code>');
    return text;
  }

  // --- Кнопка выбора папки ---
  const btnFolder = document.getElementById('btn-folder');
  btnFolder.addEventListener('click', async () => {
    if (!Wails) return;
    try {
      // Вызываем метод Go через bindings (генерируются автоматически)
      const path = await Wails.Bindings.SelectFolder();
      if (path) {
        pathInput.value = path;
      }
    } catch (err) {
      console.error('SelectFolder error:', err);
    }
  });

  // --- Кнопка экспорта отчёта ---
  const btnExport = document.getElementById('btn-export');
  btnExport.addEventListener('click', () => {
    // Проверяем, есть ли отчёт
    if (!currentMarkdown) {
      statusEl.textContent = 'Нет отчёта для сохранения';
      statusEl.className = 'status error';
      return;
    }
    
    // Создаём Blob и инициируем скачивание
    const blob = new Blob([currentMarkdown], { type: 'text/markdown;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'tjscan-report.md';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
    
    statusEl.textContent = 'Отчёт сохранён в tjscan-report.md';
    statusEl.className = 'status success';
  });

    // --- Модальное окно деталей ---
  const modal = document.getElementById('detail-modal');
  const modalClose = document.getElementById('modal-close');
  
  modalClose.addEventListener('click', () => {
    modal.style.display = 'none';
  });
  
  modal.addEventListener('click', (e) => {
    if (e.target === modal) {
      modal.style.display = 'none';
    }
  });

    // Форматирование unix µs → "11.12 10:10:00"
  function fmtTime(us) {
    if (!us) return '';
    const d = new Date(us / 1000);
    const dd = String(d.getDate()).padStart(2, '0');
    const mm = String(d.getMonth() + 1).padStart(2, '0');
    const hh = String(d.getHours()).padStart(2, '0');
    const mi = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    return `${dd}.${mm} ${hh}:${mi}:${ss}`;
  }

  // Форматирование микросекунд → миллисекунды с разделителями разрядов
  function fmtDur(us) {
    const ms = Math.round((us || 0) / 1000);
    return ms.toLocaleString('ru-RU');
  }

  function showDetail(item) {
    document.getElementById('detail-time').textContent = fmtTime(item.tsUs);
    document.getElementById('detail-ms').textContent = fmtDur(item.durUs) + ' мс';
    document.getElementById('detail-user').textContent = item.user || '—';
    document.getElementById('detail-ctx').textContent = item.ctx || '—';
    document.getElementById('detail-file').textContent = `${item.file}:${item.line}`;

    const sqlRow = document.getElementById('detail-sql-row');
    if (item.sql) {
      document.getElementById('detail-sql').textContent = item.sql;
      sqlRow.style.display = 'block';
    } else {
      sqlRow.style.display = 'none';
    }

    const descrRow = document.getElementById('detail-descr-row');
    if (item.descr) {
      document.getElementById('detail-descr').textContent = item.descr;
      descrRow.style.display = 'block';
    } else {
      descrRow.style.display = 'none';
    }

    const rowsRow = document.getElementById('detail-rows-row');
    if (item.rows) {
      document.getElementById('detail-rows').textContent = item.rows;
      rowsRow.style.display = 'block';
    } else {
      rowsRow.style.display = 'none';
    }

    modal.style.display = 'flex';
  }

  // Сохраняем топ-таблицы для кликабельности
  let currentTops = { topCalls: [], topDb: [], topLocks: [] };

  // В обработчике analysis:done добавляем:
  W.Events.On('analysis:done', (e) => {
    const d = payload(e);
    // ... существующий код ...
    currentTopCalls = d.topCalls || [];
    // ... остальной код ...
  });

  // Делаем строки кликабельными: привязываем таблицу к нужному массиву по заголовку H2 перед ней.
  function makeRowsClickable() {
    document.querySelectorAll('.tab-content table').forEach(table => {
      // Ищем заголовок H2 перед таблицей
      let h = table.previousElementSibling;
      while (h && h.tagName !== 'H2') h = h.previousElementSibling;
      const title = h ? h.textContent.trim() : '';
      
      // Уникальные подстроки (порядок важен: сначала более специфичные)
      let key = null;
      if (title.includes('долгих CALL')) key = 'topCalls';
      else if (title.includes('долгих запросов')) key = 'topDb';
      else if (title === 'Топ блокировок') key = 'topLocks'; // точное совпадение, чтобы не цеплять "Топ контекстов блокировок"
      
      if (!key) return;
      const items = currentTops[key];
      table.querySelectorAll('tbody tr').forEach((row, idx) => {
        if (!items[idx]) return;
        row.style.cursor = 'pointer';
        row.addEventListener('click', () => showDetail(items[idx]));
      });
    });
  }

  // Вызываем после рендера
  W.Events.On('analysis:done', (e) => {
    // ... после renderMarkdown ...
    setTimeout(makeRowsClickable, 100);
  });

})();