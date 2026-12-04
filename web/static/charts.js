(function () {
  // Farben aus dem Stylesheet übernehmen (passt sich dem Dunkelmodus an).
  const css = getComputedStyle(document.documentElement);
  const cssVar = (name, fallback) => (css.getPropertyValue(name) || '').trim() || fallback;
  const lineColor = cssVar('--accent', '#4f5bd5');
  if (typeof Chart !== 'undefined') {
    Chart.defaults.color = cssVar('--text-muted', '#77716a');
    Chart.defaults.borderColor = cssVar('--border', '#ebe7e0');
    Chart.defaults.font.family = cssVar('--font', 'system-ui');
  }

  function showMessage(canvas, text) {
    const wrapper = canvas.closest('section') || canvas.parentElement;
    let msg = wrapper.querySelector('.chart-message');
    if (!msg) {
      msg = document.createElement('p');
      msg.className = 'chart-message empty-hint';
      canvas.insertAdjacentElement('afterend', msg);
    }
    msg.textContent = text;
    msg.style.display = 'block';
    canvas.style.display = 'none';
  }

  function clearMessage(canvas) {
    const wrapper = canvas.closest('section') || canvas.parentElement;
    const msg = wrapper.querySelector('.chart-message');
    if (msg) msg.style.display = 'none';
    canvas.style.display = 'block';
  }

  const rangeLabels = { '1d': 'heute', '1m': 'im letzten Monat', '3m': 'in 3 Monaten', '6m': 'in 6 Monaten', '1y': 'in 1 Jahr', 'max': 'seit Beginn' };

  function setupPeriodChart(chartKey, canvasId, fetchUrl, defaultRange) {
    const canvas = document.getElementById(canvasId);
    if (!canvas) return;

    if (typeof Chart === 'undefined') {
      showMessage(canvas, 'Diagramm-Bibliothek konnte nicht geladen werden (CDN nicht erreichbar?).');
      console.error('Chart.js ist nicht geladen – Skript-Tag prüfen.');
      return;
    }

    const container = document.querySelector('.period-selector[data-chart="' + chartKey + '"]');
    let chart = null;
    let latest = 0; // nur die Antwort der zuletzt gewählten Zeitspanne zeichnen

    async function load(range) {
      const request = ++latest;
      let data;
      try {
        const res = await fetch(fetchUrl + '?range=' + encodeURIComponent(range));
        if (!res.ok) {
          throw new Error('HTTP ' + res.status);
        }
        data = await res.json();
        // Langsamere ältere Antwort (z. B. 3M beim Seitenaufbau) darf die
        // inzwischen gewählte Zeitspanne nicht überschreiben.
        if (request !== latest) return;
      } catch (e) {
        if (request !== latest) return;
        console.error('[' + chartKey + '] Diagrammdaten konnten nicht geladen werden:', e);
        showMessage(canvas, 'Daten konnten nicht geladen werden (' + e.message + '). Details siehe Browser-Konsole (F12).');
        return;
      }

      const points = data.points || [];
      if (points.length === 0) {
        showMessage(canvas, 'Noch keine Daten für diesen Zeitraum.');
        return;
      }
      clearMessage(canvas);

      const labels = points.map(p => p.label);
      const values = points.map(p => p.value);
      // 1T: gestrichelte Linie auf Höhe des Vortagesschlusses; die Kurve ist
      // darüber grün, darunter rot.
      const ref = data.reference || null;
      const refData = ref ? labels.map(() => ref) : [];
      const last = values[values.length - 1];
      const color = ref ? (last >= ref ? cssVar('--positive', '#15803d') : cssVar('--negative', '#d33c3c')) : lineColor;
      const fill = 'color-mix(in srgb, ' + color + ' 12%, transparent)';

      try {
        if (chart) {
          chart.data.labels = labels;
          chart.data.datasets[0].data = values;
          chart.data.datasets[0].borderColor = color;
          chart.data.datasets[0].backgroundColor = fill;
          chart.data.datasets[1].data = refData;
          chart.update();
        } else {
          chart = new Chart(canvas, {
            type: 'line',
            data: {
              labels: labels,
              datasets: [{
                data: values,
                borderColor: color,
                backgroundColor: fill,
                fill: true,
                tension: 0.15,
                pointRadius: 0,
                borderWidth: 2,
              }, {
                data: refData,
                borderColor: cssVar('--text-muted', '#77716a'),
                borderDash: [4, 4],
                borderWidth: 1,
                pointRadius: 0,
                fill: false,
              }],
            },
            options: {
              responsive: true,
              maintainAspectRatio: false,
              interaction: { mode: 'index', intersect: false },
              plugins: {
                legend: { display: false },
                tooltip: { filter: item => item.datasetIndex === 0 },
              },
              scales: {
                x: { ticks: { maxTicksLimit: 8, autoSkip: true } },
                y: { ticks: { callback: v => Number(v).toLocaleString('de-CH') } },
              },
            },
          });
        }
      } catch (e) {
        console.error('[' + chartKey + '] Diagramm konnte nicht gezeichnet werden:', e);
        showMessage(canvas, 'Diagramm konnte nicht gezeichnet werden. Details siehe Browser-Konsole (F12).');
        return;
      }

      // Rendite im Zeitraum (ohne Einzahlungen), nur beim Depot-Verlauf.
      const changeEl = document.querySelector('.period-change[data-chart="' + chartKey + '"]');
      if (changeEl) {
        const c = data.change;
        if (c) {
          const fmt = new Intl.NumberFormat('de-CH', { style: 'currency', currency: 'CHF' });
          const up = c.chf >= 0;
          const pct = (up ? '+' : '') + c.pct.toFixed(2) + ' %';
          changeEl.className = 'period-change ' + (up ? 'up' : 'down');
          changeEl.innerHTML = '';
          const main = document.createElement('strong');
          main.textContent = (up ? '▲ ' : '▼ ') + fmt.format(Math.abs(c.chf)) + ' (' + pct + ')';
          changeEl.appendChild(main);
          const label = document.createElement('span');
          label.textContent = ' ' + (rangeLabels[range] || '') +
            (c.inflows > 0.5 ? ' · ohne ' + fmt.format(c.inflows) + ' Einzahlungen' : '');
          changeEl.appendChild(label);
          changeEl.hidden = false;
        } else {
          changeEl.hidden = true;
        }
      }

      const hint = document.querySelector('.chart-fx-hint[data-chart="' + chartKey + '"]');
      if (hint) hint.style.display = data.hasForeignCurrency ? 'block' : 'none';
    }

    if (container) {
      container.querySelectorAll('.period-btn').forEach(btn => {
        btn.addEventListener('click', () => {
          container.querySelectorAll('.period-btn').forEach(b => b.classList.remove('active'));
          btn.classList.add('active');
          load(btn.dataset.range);
        });
      });
    }

    // Steckt das Diagramm in einem zugeklappten Bereich (Startseite:
    // „Verlauf"), wird es erst beim Aufklappen geladen.
    const lazy = canvas.closest('details[data-chart-lazy]');
    if (lazy && !lazy.open) {
      lazy.addEventListener('toggle', function once() {
        if (!lazy.open) return;
        lazy.removeEventListener('toggle', once);
        load(defaultRange);
      });
      return;
    }
    load(defaultRange);
  }

  // Kleine Kurve ohne Achsen (Startseite) mit Veränderung im Zeitraum.
  async function setupSparkline(canvasId, changeId, fetchUrl, range, rangeLabel) {
    const canvas = document.getElementById(canvasId);
    if (!canvas || typeof Chart === 'undefined') return;
    let points;
    try {
      const res = await fetch(fetchUrl + '?range=' + encodeURIComponent(range));
      if (!res.ok) throw new Error('HTTP ' + res.status);
      points = (await res.json()).points || [];
    } catch (e) {
      console.error('[sparkline] Daten konnten nicht geladen werden:', e);
      canvas.closest('.sparkline-box').hidden = true;
      return;
    }
    if (points.length < 2) {
      canvas.closest('.sparkline-box').hidden = true;
      return;
    }
    const values = points.map(p => p.value);
    const first = values[0], last = values[values.length - 1];
    const up = last >= first;
    const color = up ? cssVar('--positive', '#15803d') : cssVar('--negative', '#d33c3c');
    new Chart(canvas, {
      type: 'line',
      data: {
        labels: points.map(p => p.label),
        datasets: [{
          data: values,
          borderColor: color,
          backgroundColor: 'color-mix(in srgb, ' + color + ' 10%, transparent)',
          fill: true,
          tension: 0.25,
          pointRadius: 0,
          borderWidth: 2,
        }],
      },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        events: [],
        plugins: { legend: { display: false }, tooltip: { enabled: false } },
        scales: { x: { display: false }, y: { display: false } },
        layout: { padding: { top: 2, bottom: 2 } },
      },
    });

    const changeEl = document.getElementById(changeId);
    if (!changeEl) return;
    const fmt = new Intl.NumberFormat('de-CH', { style: 'currency', currency: 'CHF', maximumFractionDigits: 0 });
    const diff = last - first;
    changeEl.className = 'period-change home-change ' + (up ? 'up' : 'down');
    changeEl.innerHTML = '';
    const main = document.createElement('strong');
    main.textContent = (up ? '▲ ' : '▼ ') + fmt.format(Math.abs(diff)) +
      (first > 0 ? ' (' + (up ? '+' : '−') + Math.abs(diff / first * 100).toFixed(1) + ' %)' : '');
    changeEl.appendChild(main);
    const label = document.createElement('span');
    label.textContent = ' ' + rangeLabel;
    changeEl.appendChild(label);
    changeEl.hidden = false;
  }

  document.addEventListener('DOMContentLoaded', function () {
    setupPeriodChart('networth', 'networth-chart', '/api/networth-history', '3m');
    setupSparkline('networth-spark', 'networth-change', '/api/networth-history', '3m', 'in 3 Monaten');
    setupPeriodChart('depot', 'depot-chart', '/api/depot-history', '3m');
  });
})();
