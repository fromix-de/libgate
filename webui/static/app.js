'use strict';

// Ask for confirmation before submitting forms, or by buttons, marked with
// data-confirm. A declined choice of an autosubmit form is undone.
document.addEventListener('submit', (event) => {
  const message = event.submitter?.dataset.confirm || event.target.dataset.confirm;
  if (message && !window.confirm(message)) {
    event.preventDefault();
    if (event.target.hasAttribute('data-autosubmit')) {
      event.target.reset();
    }
  }
});

// Select all: a checkbox with data-select-all="name" checks every box of
// that name in its form, including boxes tied to it by the form attribute.
document.addEventListener('change', (event) => {
  const name = event.target.dataset?.selectAll;
  if (name && event.target.form) {
    for (const box of event.target.form.elements) {
      if (box.type === 'checkbox' && box.name === name) {
        box.checked = event.target.checked;
      }
    }
  }
});

// Approval page: a field inside a decision row selects that row, the
// submit button names the chosen action, and "new list" in the list field
// opens the dialog for the name of the new list.
const approveForm = document.querySelector('form.approve-form');
if (approveForm) {
  const submit = approveForm.querySelector('button[data-label-ignore]');
  const listField = approveForm.querySelector('select[name="list"]');
  const dialog = approveForm.querySelector('dialog.new-list');
  let chosenList = listField.value;
  const nameAction = () => {
    const ignore = approveForm.querySelector('input[name="decision"][value="ignore"]').checked;
    submit.textContent = ignore ? submit.dataset.labelIgnore : submit.dataset.labelApprove;
  };
  const selectRow = (field) => {
    const row = field.closest('label.opt');
    if (row && field.name !== 'decision') {
      row.querySelector('input[name="decision"]').checked = true;
    }
    nameAction();
  };
  approveForm.addEventListener('focusin', (event) => selectRow(event.target));
  approveForm.addEventListener('change', (event) => {
    selectRow(event.target);
    if (event.target === listField && listField.value === 'new') {
      dialog.showModal();
    } else if (event.target === listField) {
      chosenList = listField.value;
    }
  });
  dialog.querySelector('[data-close-dialog]').addEventListener('click', () => dialog.close());
  // Closing without creating the list restores the list chosen before.
  dialog.addEventListener('close', () => { listField.value = chosenList; });
}

// Live log: prepend rows that the server sends as server-sent events. The
// rows are rendered and escaped by the server's html/template engine. Rows
// with data-minute are grouped under a divider row per minute; the divider
// text is set with textContent. While paused, the newest rows wait in a queue.
const liveBody = document.querySelector('tbody[data-live]');
if (liveBody) {
  const maxRows = Number.parseInt(liveBody.dataset.maxRows, 10) || 200;
  const indicator = document.querySelector('[data-live-indicator]');
  const pause = document.querySelector('[data-live-pause]');
  const waiting = [];
  let paused = false;
  let offline = false;

  const showState = () => {
    if (!indicator) {
      return;
    }
    indicator.classList.toggle('offline', offline || paused);
    if (!indicator.dataset.labelRunning) {
      return;
    }
    if (offline) {
      indicator.textContent = indicator.dataset.labelOffline;
    } else if (paused) {
      indicator.textContent = indicator.dataset.labelPaused.replace('%d', String(waiting.length));
    } else {
      indicator.textContent = indicator.dataset.labelRunning;
    }
  };

  const divider = (minute) => {
    const row = document.createElement('tr');
    row.className = 'minute';
    row.dataset.minute = minute;
    const cell = row.insertCell();
    cell.colSpan = liveBody.closest('table')?.tHead?.rows[0]?.cells.length || 8;
    const label = document.createElement('span');
    label.textContent = minute;
    cell.append(label);
    return row;
  };

  const insert = (html) => {
    const template = document.createElement('template');
    template.innerHTML = html.trim();
    const row = template.content.firstElementChild;
    if (!row) {
      return;
    }
    const minute = row.dataset.minute;
    const first = liveBody.firstElementChild;
    if (minute && first && first.classList.contains('minute') && first.dataset.minute === minute) {
      first.after(row);
    } else {
      liveBody.prepend(row);
      if (minute) {
        liveBody.prepend(divider(minute));
      }
    }
    let rows = liveBody.querySelectorAll('tr:not(.minute)');
    while (rows.length > maxRows) {
      rows[rows.length - 1].remove();
      rows = liveBody.querySelectorAll('tr:not(.minute)');
    }
    while (liveBody.lastElementChild?.classList.contains('minute')) {
      liveBody.lastElementChild.remove();
    }
  };

  const source = new EventSource(liveBody.dataset.live);
  source.addEventListener('log', (event) => {
    if (paused) {
      waiting.push(event.data);
      if (waiting.length > maxRows) {
        waiting.shift();
      }
      showState();
    } else {
      insert(event.data);
    }
  });
  source.addEventListener('open', () => { offline = false; showState(); });
  source.addEventListener('error', () => {
    offline = true;
    showState();
    // The browser tries again by itself, but not after a refusal: the
    // session has ended or too many pages follow the log.
    if (source.readyState === EventSource.CLOSED) {
      fetch(location.href, { method: 'HEAD', headers: { 'X-Background': '1' } }).then((answer) => {
        if (answer.status === 401) {
          location.reload();
        }
      }).catch(() => {});
    }
  });

  if (pause) {
    pause.hidden = false;
    pause.addEventListener('click', () => {
      paused = !paused;
      pause.textContent = paused ? pause.dataset.labelResume : pause.dataset.labelPause;
      pause.setAttribute('aria-pressed', String(paused));
      if (!paused) {
        for (const html of waiting.splice(0)) {
          insert(html);
        }
      }
      showState();
    });
  }
}

// Filter forms marked with data-autosubmit apply a choice right away.
document.addEventListener('change', (event) => {
  const form = event.target.form;
  if (form?.hasAttribute('data-autosubmit') && (event.target.type === 'radio' || event.target.tagName === 'SELECT')) {
    form.requestSubmit();
  }
});

// Header menus close when the user clicks anywhere outside of them, so
// only one is open at a time.
document.addEventListener('click', (event) => {
  for (const menu of document.querySelectorAll('details.head-menu[open]')) {
    if (!menu.contains(event.target)) {
      menu.open = false;
    }
  }
});

// Side menu on narrow screens: collapsed behind a toggle. Without script the
// toggle stays hidden and the menu stays open.
const navToggle = document.querySelector('[data-nav-toggle]');
if (navToggle) {
  navToggle.hidden = false;
  navToggle.addEventListener('click', () => {
    navToggle.setAttribute('aria-expanded', String(navToggle.getAttribute('aria-expanded') !== 'true'));
  });
}

// Colour scheme: follow the system, light or dark. The choice is kept in a
// cookie so that the server renders the right scheme without a flash.
const themeToggle = document.querySelector('[data-theme-toggle]');
if (themeToggle) {
  const order = ['auto', 'light', 'dark'];
  const cookie = themeToggle.dataset.themeToggle;
  const prefix = themeToggle.textContent.split(':')[0];
  themeToggle.addEventListener('click', () => {
    const current = document.documentElement.dataset.theme || 'auto';
    const next = order[(order.indexOf(current) + 1) % order.length];
    if (next === 'auto') {
      delete document.documentElement.dataset.theme;
      document.cookie = `${cookie}=; path=/; max-age=0; SameSite=Strict`;
    } else {
      document.documentElement.dataset.theme = next;
      const secure = window.location.protocol === 'https:' ? '; Secure' : '';
      document.cookie = `${cookie}=${next}; path=/; max-age=31536000; SameSite=Strict${secure}`;
    }
    themeToggle.textContent = `${prefix}: ${themeToggle.dataset['label' + next[0].toUpperCase() + next.slice(1)]}`;
  });
}

// Statistics: zoomable timeline. The page loads the hourly series of the
// whole retention period once. The mouse wheel zooms around the pointer,
// dragging pans, a double click shows one day hour by hour. When the window
// rests, the URL and the server-rendered parts of the page follow it. Without
// script the server-rendered charts stay in place.
const statsTimeline = document.querySelector('[data-timeline]');
if (statsTimeline) {
  startTimeline(statsTimeline);
}

function startTimeline(root) {
  const HOUR = 3600;
  const MIN_HOURS = 12;
  const HOURLY_UP_TO = 72; // same limit as dailyAfter on the server
  const SETTLE_MS = 300;
  const LABEL_GAP_PX = 72;
  const SVG = 'http://www.w3.org/2000/svg';
  const labels = root.dataset;
  const tools = document.querySelector('[data-timeline-tools]');
  const unit = document.querySelector('[data-timeline-unit]');
  const errorBox = document.querySelector('[data-timeline-error]');
  const numbers = new Intl.NumberFormat(document.documentElement.lang || undefined);
  let series = null;
  let total = 0;
  let w0 = 0;
  let w1 = 0;
  let buckets = [];
  let settleTimer = 0;
  let pending = null;

  const svgElement = (name, attributes, parent) => {
    const element = document.createElementNS(SVG, name);
    for (const [key, value] of Object.entries(attributes)) {
      element.setAttribute(key, String(value));
    }
    parent.appendChild(element);
    return element;
  };
  const showError = (text) => {
    errorBox.textContent = text;
    errorBox.hidden = false;
  };

  // Time zone: series.offsets holds [unix, offset] from which an offset applies.
  const offsetAt = (unix) => {
    let offset = series.offsets[0][1];
    for (const [from, value] of series.offsets) {
      if (from > unix) {
        break;
      }
      offset = value;
    }
    return offset;
  };
  const unixOf = (index) => series.start + index * HOUR;
  const localDate = (index) => new Date((unixOf(index) + offsetAt(unixOf(index))) * 1000);
  const dayKey = (index) => Math.floor((unixOf(index) + offsetAt(unixOf(index))) / 86400);
  const two = (n) => String(n).padStart(2, '0');
  const dayLabel = (index) => {
    const date = localDate(index);
    return `${two(date.getUTCDate())}.${two(date.getUTCMonth() + 1)}.`;
  };
  const hourLabel = (index) => `${two(localDate(index).getUTCHours())}:00`;
  const urlBound = (index) => {
    const date = localDate(index);
    return `${date.getUTCFullYear()}-${two(date.getUTCMonth() + 1)}-${two(date.getUTCDate())}T${two(date.getUTCHours())}:00`;
  };
  // niceMax rounds the scale up so that its half is a whole number too.
  const niceMax = (largest) => {
    if (largest <= 2) {
      return 2;
    }
    const power = 10 ** Math.floor(Math.log10(largest));
    const step = [1, 2, 4, 10].find((factor) => factor * power >= largest);
    return step * power;
  };

  // Buckets: hours up to HOURLY_UP_TO, local days above.
  const hourly = () => w1 - w0 <= HOURLY_UP_TO;
  const makeBuckets = () => {
    const result = [];
    for (let index = w0; index < w1; index++) {
      const last = result[result.length - 1];
      if (last && !hourly() && dayKey(index) === last.day) {
        last.to = index + 1;
        last.allowed += series.allowed[index];
        last.denied += series.denied[index];
      } else {
        result.push({ from: index, to: index + 1, day: dayKey(index),
          allowed: series.allowed[index], denied: series.denied[index] });
      }
    }
    return result;
  };

  const chart = document.createElementNS(SVG, 'svg');
  chart.setAttribute('class', 'timeline-chart');
  chart.setAttribute('role', 'img');
  chart.setAttribute('tabindex', '0');
  chart.setAttribute('aria-label', labels.labelChart);
  const overview = document.createElementNS(SVG, 'svg');
  overview.setAttribute('class', 'timeline-overview');
  overview.setAttribute('role', 'img');
  overview.setAttribute('aria-label', labels.labelOverview);
  const tip = document.createElement('div');
  tip.className = 'timeline-tip';
  tip.hidden = true;

  // Geometry of the chart in pixels.
  const geometry = () => {
    const width = Math.max(chart.clientWidth, 200);
    return { width, left: 52, right: 8, top: 10, middle: 140, gap: 6, bottom: 222, height: 246 };
  };
  const xOf = (index, g) => g.left + ((index - w0) / (w1 - w0)) * (g.width - g.left - g.right);
  const indexAt = (clientX) => {
    const g = geometry();
    const box = chart.getBoundingClientRect();
    const ratio = (clientX - box.left - g.left) / (box.width - g.left - g.right);
    return w0 + Math.min(Math.max(ratio, 0), 1) * (w1 - w0);
  };

  const drawChart = () => {
    const g = geometry();
    chart.setAttribute('viewBox', `0 0 ${g.width} ${g.height}`);
    chart.replaceChildren();
    buckets = makeBuckets();
    const maxAllowed = niceMax(Math.max(0, ...buckets.map((b) => b.allowed)));
    const maxDenied = niceMax(Math.max(0, ...buckets.map((b) => b.denied)));
    const upper = g.middle - g.top;
    const lower = g.bottom - g.middle - g.gap;
    for (const fraction of [0.5, 1]) {
      const yUp = g.middle - upper * fraction;
      const yDown = g.middle + g.gap + lower * fraction;
      for (const [y, value] of [[yUp, maxAllowed * fraction], [yDown, maxDenied * fraction]]) {
        svgElement('line', { class: 'grid', x1: g.left, x2: g.width - g.right, y1: y, y2: y }, chart);
        svgElement('text', { class: 'tick', x: g.left - 6, y: y + 4, 'text-anchor': 'end' }, chart)
          .textContent = numbers.format(Math.round(value));
      }
    }
    for (const bucket of buckets) {
      const x = xOf(bucket.from, g);
      const slot = xOf(bucket.to, g) - x;
      const width = Math.max(slot - (slot > 6 ? 2 : 0.5), 1);
      const allowedHeight = (upper * bucket.allowed) / maxAllowed;
      const deniedHeight = (lower * bucket.denied) / maxDenied;
      if (allowedHeight > 0) {
        svgElement('rect', { class: 'c1', x, y: g.middle - allowedHeight, width, height: allowedHeight }, chart);
      }
      if (deniedHeight > 0) {
        svgElement('rect', { class: 'c2', x, y: g.middle + g.gap, width, height: deniedHeight }, chart);
      }
    }
    svgElement('line', { class: 'baseline', x1: g.left, x2: g.width - g.right,
      y1: g.middle + g.gap / 2, y2: g.middle + g.gap / 2 }, chart);
    svgElement('text', { class: 'series-name c1-text', x: g.left + 4, y: g.top + 10 }, chart).textContent = labels.labelAllowed;
    svgElement('text', { class: 'series-name c2-text', x: g.left + 4, y: g.bottom - 4 }, chart).textContent = labels.labelDenied;
    drawAxis(g);
    unit.textContent = hourly() ? labels.labelHour : labels.labelDay;
  };

  // Axis labels at least LABEL_GAP_PX apart: hours (midnight shows the date)
  // or days.
  const drawAxis = (g) => {
    lastLabelX = -Infinity;
    const perHour = (g.width - g.left - g.right) / (w1 - w0);
    if (hourly()) {
      const step = [1, 2, 3, 6, 12, 24].find((hours) => hours * perHour >= LABEL_GAP_PX) || 24;
      for (let index = w0; index < w1; index++) {
        const hour = localDate(index).getUTCHours();
        if (hour % step === 0) {
          axisLabel(xOf(index, g), hour === 0 ? dayLabel(index) : hourLabel(index), g);
        }
      }
      return;
    }
    const step = [1, 2, 7, 14, 28, 56, 91].find((days) => days * 24 * perHour >= LABEL_GAP_PX) || 91;
    for (const bucket of buckets) {
      if (bucket.day % step === 0) {
        axisLabel(xOf(bucket.from, g), dayLabel(bucket.from), g);
      }
    }
  };
  // axisLabel skips labels that would touch the previous one or the edges.
  let lastLabelX = -Infinity;
  const axisLabel = (x, text, g) => {
    if (x - lastLabelX < LABEL_GAP_PX * 0.8 || x < g.left + 16 || x > g.width - g.right - 16) {
      return;
    }
    lastLabelX = x;
    svgElement('text', { class: 'tick', x, y: g.height - 4, 'text-anchor': 'middle' }, chart).textContent = text;
  };

  // Overview: one bar per local day over the whole series, window marked.
  const drawOverview = () => {
    const width = Math.max(overview.clientWidth, 200);
    const height = 40;
    overview.setAttribute('viewBox', `0 0 ${width} ${height}`);
    overview.replaceChildren();
    const days = [];
    for (let index = 0; index < total; index++) {
      const key = dayKey(index);
      const last = days[days.length - 1];
      const value = series.allowed[index] + series.denied[index];
      if (last && last.day === key) {
        last.value += value;
        last.to = index + 1;
      } else {
        days.push({ day: key, from: index, to: index + 1, value });
      }
    }
    const largest = Math.max(1, ...days.map((day) => day.value));
    for (const day of days) {
      const x = (day.from / total) * width;
      const barHeight = ((height - 4) * day.value) / largest;
      if (barHeight > 0) {
        svgElement('rect', { class: 'day', x, y: height - barHeight, width: Math.max(((day.to - day.from) / total) * width - 1, 1), height: barHeight }, overview);
      }
    }
    const left = (w0 / total) * width;
    svgElement('rect', { class: 'window', x: left, y: 0.5, width: Math.max(((w1 - w0) / total) * width, 3), height: height - 1, rx: 3 }, overview);
  };

  const render = () => {
    drawChart();
    drawOverview();
  };

  // Window changes, clamped to [MIN_HOURS, total] and the series.
  const setWindow = (from, to) => {
    const span = Math.round(Math.min(total, Math.max(MIN_HOURS, to - from)));
    const start = Math.round(Math.min(Math.max(from, 0), total - span));
    if (start === w0 && start + span === w1) {
      return;
    }
    w0 = start;
    w1 = start + span;
    render();
    clearTimeout(settleTimer);
    settleTimer = setTimeout(followWindow, SETTLE_MS);
  };
  const zoom = (factor, anchor) => {
    const span = (w1 - w0) * factor;
    const share = (anchor - w0) / (w1 - w0);
    setWindow(anchor - span * share, anchor - span * share + span);
  };
  const pan = (hours) => setWindow(w0 + hours, w1 + hours);

  // The rest of the page: the server renders it for the window; the parts
  // marked with data-stats-part are swapped in.
  const followWindow = async () => {
    const query = new URLSearchParams({ from: urlBound(w0), to: urlBound(w1) });
    const address = `${window.location.pathname}?${query}`;
    window.history.replaceState(null, '', address);
    if (pending) {
      pending.abort();
    }
    pending = new AbortController();
    try {
      const response = await fetch(address, { signal: pending.signal });
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      const page = new DOMParser().parseFromString(await response.text(), 'text/html');
      for (const part of document.querySelectorAll('[data-stats-part]')) {
        const replacement = page.querySelector(`[data-stats-part="${part.dataset.statsPart}"]`);
        if (replacement) {
          part.replaceWith(document.importNode(replacement, true));
        }
      }
      errorBox.hidden = true;
    } catch (error) {
      if (error.name !== 'AbortError') {
        showError(`${labels.labelUpdateFailed} (${error.message})`);
      }
    }
  };

  const showTip = (event) => {
    const position = indexAt(event.clientX);
    const bucket = buckets.find((b) => position >= b.from && position < b.to);
    if (!bucket) {
      tip.hidden = true;
      return;
    }
    const title = hourly()
      ? `${dayLabel(bucket.from)} ${hourLabel(bucket.from)}–${hourLabel(bucket.to)}`
      : dayLabel(bucket.from);
    const lines = [[title, ''], [labels.labelAllowed, 'c1'], [labels.labelDenied, 'c2']];
    const values = [null, bucket.allowed, bucket.denied];
    tip.replaceChildren(...lines.map(([text, swatch], index) => {
      const line = document.createElement('div');
      if (swatch) {
        const mark = document.createElement('span');
        mark.className = `swatch ${swatch}`;
        line.append(mark, `${text}: ${numbers.format(values[index])}`);
      } else {
        line.className = 'timeline-tip-title';
        line.textContent = text;
      }
      return line;
    }));
    tip.hidden = false;
    const box = root.getBoundingClientRect();
    const x = event.clientX - box.left;
    tip.style.left = `${Math.min(x + 14, box.width - tip.offsetWidth - 4)}px`;
  };

  let drag = null;
  chart.addEventListener('wheel', (event) => {
    event.preventDefault();
    zoom(event.deltaY > 0 ? 1.25 : 0.8, indexAt(event.clientX));
  }, { passive: false });
  chart.addEventListener('pointerdown', (event) => {
    drag = { x: event.clientX, from: w0, to: w1 };
    chart.setPointerCapture(event.pointerId);
    chart.classList.add('dragging');
  });
  chart.addEventListener('pointerup', () => {
    drag = null;
    chart.classList.remove('dragging');
  });
  chart.addEventListener('pointermove', (event) => {
    if (!drag) {
      showTip(event);
      return;
    }
    tip.hidden = true;
    const g = geometry();
    const hours = ((drag.x - event.clientX) / (chart.getBoundingClientRect().width - g.left - g.right)) * (drag.to - drag.from);
    setWindow(drag.from + hours, drag.to + hours);
  });
  chart.addEventListener('pointerleave', () => {
    tip.hidden = true;
  });
  chart.addEventListener('dblclick', (event) => {
    const position = Math.floor(indexAt(event.clientX));
    let from = position;
    while (from > 0 && dayKey(from - 1) === dayKey(position)) {
      from--;
    }
    let to = position + 1;
    while (to < total && dayKey(to) === dayKey(position)) {
      to++;
    }
    setWindow(from, to);
  });
  chart.addEventListener('keydown', (event) => {
    const step = Math.max(1, Math.round((w1 - w0) / 5));
    const actions = {
      ArrowLeft: () => pan(-step), ArrowRight: () => pan(step),
      '+': () => zoom(0.5, (w0 + w1) / 2), '=': () => zoom(0.5, (w0 + w1) / 2), '-': () => zoom(2, (w0 + w1) / 2),
    };
    if (actions[event.key]) {
      event.preventDefault();
      actions[event.key]();
    }
  });
  overview.addEventListener('pointerdown', (event) => {
    const box = overview.getBoundingClientRect();
    const center = ((event.clientX - box.left) / box.width) * total;
    const span = w1 - w0;
    setWindow(center - span / 2, center + span / 2);
  });
  tools.addEventListener('click', (event) => {
    const button = event.target.closest('[data-zoom]');
    if (button) {
      zoom(button.dataset.zoom === 'in' ? 0.5 : 2, (w0 + w1) / 2);
    }
  });

  fetch(labels.seriesUrl)
    .then((response) => {
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }
      return response.json();
    })
    .then((data) => {
      series = data;
      total = data.allowed.length;
      const from = Math.round((Number(labels.from) - data.start) / HOUR);
      const to = Math.round((Number(labels.to) - data.start) / HOUR);
      const span = Math.min(total, Math.max(MIN_HOURS, to - from));
      w0 = Math.min(Math.max(from, 0), total - span);
      w1 = w0 + span;
      root.replaceChildren(chart, overview, tip);
      root.classList.add('interactive');
      tools.hidden = false;
      render();
      new ResizeObserver(render).observe(root);
    })
    .catch((error) => showError(labels.labelFailed.replace('%s', error.message)));
}

// Areas that scroll can be reached and moved with the keyboard.
function markScrollAreas() {
  for (const area of document.querySelectorAll('.main :is(table, .table-wrap, pre)')) {
    const scrolls = getComputedStyle(area).overflowX === 'auto' &&
      (area.scrollWidth > area.clientWidth || area.scrollHeight > area.clientHeight);
    area.toggleAttribute('data-scroll', scrolls);
    if (scrolls) {
      area.tabIndex = 0;
    } else {
      area.removeAttribute('tabindex');
    }
  }
}
markScrollAreas();
window.addEventListener('resize', markScrollAreas);
document.addEventListener('toggle', markScrollAreas, true);

// Settings draft. A form with data-draft is saved in the shared draft of
// the settings (see webui/draft.go). The script fills in the values of the
// draft, shows each field that differs from the current value with that
// value ("previously ..."), counts the changes not yet saved and sends the
// list of changed fields for the review of the draft.
(() => {
  const data = document.getElementById('draft-data');
  if (!data) {
    return;
  }
  const words = data.dataset;
  let entries = [];
  try {
    entries = JSON.parse(words.entries || '[]') || [];
  } catch {
    entries = [];
  }
  const skipped = new Set(['hidden', 'submit', 'button', 'reset', 'password', 'file']);
  const forms = [...document.querySelectorAll('form[data-draft]')].map((form) => setupDraft(form, entries, words, skipped));
  setupEditTables(forms);
  setupAdvanced();
  pageSave(forms, words);
  let submitting = false;
  document.addEventListener('submit', (event) => {
    if (event.defaultPrevented || event.target.method === 'dialog') {
      return;
    }
    // A download leaves the page open; leaving it later warns again.
    submitting = true;
    setTimeout(() => { submitting = false; }, 1000);
  });
  window.addEventListener('beforeunload', (event) => {
    if (!submitting && forms.some((form) => form.unsaved() > 0)) {
      event.preventDefault();
    }
  });
})();

function setupDraft(form, entries, words, skipped) {
  const path = new URL(form.getAttribute('action'), location.href).pathname;
  const keyField = form.elements._key;
  // A row that sets up something new shows its draft like a changed one, but
  // the review lists all its values.
  const fresh = form.hasAttribute('data-draft-new');
  const action = form.hasAttribute('data-draft-action');
  const fields = [...form.elements].filter((f) => f.name && !f.name.startsWith('_') &&
    f.name !== 'csrf_token' && f.name !== 'revision' && !skipped.has(f.type) && !f.disabled);
  // Secret fields (name ending in _password) are never filled in; a value
  // typed into one counts as a change without showing it.
  const secrets = [...form.elements].filter((f) => f.type === 'password' && f.name.endsWith('_password') && !f.disabled);
  const value = (f) => (f.type === 'checkbox' || f.type === 'radio') ? (f.checked ? '1' : '') : f.value;
  const base = (f) => {
    if (f.type === 'checkbox' || f.type === 'radio') {
      return f.defaultChecked ? '1' : '';
    }
    if (f.tagName === 'SELECT') {
      const option = [...f.options].find((o) => o.defaultSelected) || f.options[0];
      return option ? option.value : '';
    }
    return f.defaultValue;
  };
  const display = (f, v) => {
    if (f.type === 'checkbox' || f.type === 'radio') {
      return v ? words.yes : words.no;
    }
    if (f.tagName === 'SELECT') {
      const option = [...f.options].find((o) => o.value === v);
      return option ? option.textContent.trim() : v;
    }
    const certificates = v.split('-----BEGIN CERTIFICATE-----').length - 1;
    return v === '' ? words.empty : certificates > 0 ? words.certificates.replace('%d', certificates) : v;
  };
  const label = (f) => {
    const text = f.labels?.[0]?.cloneNode(true);
    // A label around its control contains the control, e.g. all options.
    text?.querySelectorAll('input, select, textarea, button').forEach((e) => e.remove());
    const named = document.getElementById(f.getAttribute('aria-labelledby'));
    return (text?.textContent || f.getAttribute('aria-label') || named?.textContent || f.name).trim();
  };

  const entry = entries.find((e) => e.path === path && e.key === (keyField ? keyField.value : ''));
  // The page itself shows the drafted actions, such as a new route.
  if (entry && !action) {
    // A row form folded in a table opens when the draft has values for it.
    form.closest('details.row-edit')?.setAttribute('open', '');
    for (const f of fields) {
      const values = entry.values[f.name] || [];
      if (f.type === 'checkbox' || f.type === 'radio') {
        f.checked = values.includes(f.value);
      } else if (!f.multiple) {
        f.value = values[0] ?? '';
      }
    }
    // An empty field keeps the secret of the draft (keepSecrets in draft.go).
    for (const f of secrets.filter((f) => entry.secrets?.includes(f.name))) {
      f.placeholder = words.drafted;
    }
  }
  const saved = new Map(fields.map((f) => [f, value(f)]));
  // Every field has a button right behind it that takes it back to the active
  // value (undoPlace). Its place is always kept, so nothing moves.
  const differs = (f) => secrets.includes(f) ? f.value !== '' : value(f) !== base(f);
  const undos = new Map();
  for (const f of action ? [] : [...fields, ...secrets]) {
    const place = undoPlace(f);
    if (!undos.has(place)) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'undo';
      place.append(button);
      undos.set(place, { button, fields: [] });
      button.addEventListener('click', () => {
        const changed = undos.get(place).fields.filter(differs);
        for (const c of changed) {
          if (c.type === 'checkbox' || c.type === 'radio') {
            c.checked = c.defaultChecked;
          } else {
            c.value = secrets.includes(c) ? '' : base(c);
          }
        }
        changed.forEach((c) => c.dispatchEvent(new Event('change', { bubbles: true })));
        changed[0]?.focus();
      });
    }
    undos.get(place).fields.push(f);
  }
  const status = form.querySelector('[data-draft-status]');
  const statusText = status ? status.textContent : '';
  const bar = form.querySelector('[data-draft-bar]');
  const discard = form.querySelector('[data-draft-reset]');
  const unsaved = () => fields.filter((f) => value(f) !== saved.get(f)).length + secrets.filter((f) => f.value !== '').length;
  // data-when shows a part of the form only for a value of another field.
  const scope = form.closest('tbody.row') || form.closest('.edit-table') || form;
  function update() {
    for (const e of scope.querySelectorAll('[data-when]')) {
      const [name, wanted] = e.dataset.when.split(/!?=/);
      const same = form.elements[name]?.value === wanted;
      e.hidden = same === e.dataset.when.includes('!=');
      for (const f of e.querySelectorAll('input')) {
        f.dataset.required ??= f.required;
        f.required = !e.hidden && f.dataset.required === 'true';
        if (f.pattern) {
          f.dataset.pattern ??= f.pattern;
          f.pattern = e.hidden ? '.*' : f.dataset.pattern;
        }
      }
    }
    let drafted = false;
    for (const f of fields) {
      const changed = !action && value(f) !== base(f);
      drafted = drafted || changed;
      f.classList.toggle('changed', changed);
    }
    for (const { button, fields: own } of undos.values()) {
      const changed = own.filter((f) => differs(f) && !f.closest('[data-when][hidden]'));
      const old = changed.filter((f) => !secrets.includes(f)).map((f) => (changed.length > 1 ? `${label(f)}: ` : '') + display(f, base(f)));
      // A new row has no active values.
      button.classList.toggle('on', !fresh && changed.length > 0);
      button.title = old.length > 0 ? `${words.reset}\n${words.was.replace('%s', old.join(', '))}` : words.reset;
      button.setAttribute('aria-label', button.title);
    }
    const count = unsaved();
    bar?.classList.toggle('dirty', count > 0);
    if (discard) {
      discard.hidden = count === 0;
    }
    if (status) {
      status.textContent = count > 0 ? (count === 1 ? words.unsavedOne : words.unsavedMany.replace('%d', count))
        : (drafted ? words.drafted : statusText);
    }
  }
  function reset() {
    for (const f of secrets) {
      f.value = '';
    }
    for (const f of fields) {
      if (f.type === 'checkbox' || f.type === 'radio') {
        f.checked = saved.get(f) === '1';
      } else {
        f.value = saved.get(f);
      }
    }
    update();
  }
  discard?.addEventListener('click', reset);
  form.addEventListener('input', update);
  form.addEventListener('change', update);
  // The fields of a table row stand outside their form element.
  for (const f of fields.filter((f) => !form.contains(f))) {
    f.addEventListener('input', update);
    f.addEventListener('change', update);
  }
  form.addEventListener('submit', (event) => {
    const target = event.submitter?.getAttribute('formaction');
    if (target && new URL(target, location.href).pathname !== path) {
      return;
    }
    prepare();
  });
  // A field whose condition is not met does not matter (update).
  const sent = () => fields.filter((f) => !f.closest('[data-when][hidden]'));
  // appears reports a field that matters only since another one changed: its
  // proposed value is new although nobody touched it.
  const appears = (f) => {
    const when = f.closest('[data-when]')?.dataset.when;
    if (!when) {
      return false;
    }
    const [name, wanted] = when.split(/!?=/);
    return (base(form.elements[name]) === wanted) === when.includes('!=');
  };
  // prepare sets the hidden fields of the draft before the form is sent.
  function prepare() {
    const hidden = (name, content) => {
      let field = form.querySelector(`input[type="hidden"][name="${name}"]`);
      if (!field) {
        field = document.createElement('input');
        field.type = 'hidden';
        field.name = name;
        form.append(field);
      }
      field.value = content;
    };
    if (form.dataset.draftKey) {
      hidden('_key', form.dataset.draftKey.split(' ').map((n) => form.elements[n]?.value || '').join(' '));
    }
    hidden('_back', location.pathname + location.search);
    if (action || fresh) {
      const values = sent().filter((f) => value(f) !== '').map((f) => ({ l: label(f), o: '', n: display(f, value(f)) }));
      if (values.length) {
        hidden('_changes', JSON.stringify(values));
      }
    } else {
      const changes = sent().filter((f) => value(f) !== base(f) || appears(f))
        .map((f) => ({ l: label(f), o: appears(f) ? words.empty : display(f, base(f)), n: display(f, value(f)) }));
      for (const f of secrets.filter((f) => f.value !== '')) {
        changes.push({ l: label(f), o: '', n: '\u2022\u2022\u2022\u2022\u2022\u2022' });
      }
      hidden('_changes', changes.length ? JSON.stringify(changes) : 'null');
    }
  }
  update();
  return { form, unsaved, prepare, bar, reset, update, fields, secrets, saved, value, base };
}

// openChanged unfolds the parts of the page with a changed field.
function openChanged() {
  document.querySelectorAll('details.advanced:has(.changed)').forEach((part) => { part.open = true; });
}

// The folded part of a settings page (webui/advanced.go): its heading tells
// how many fields differ from their standard, so that nothing stays unnoticed.
function setupAdvanced() {
  const plain = (text) => text.replace(/\r\n/g, '\n').trim();
  for (const part of document.querySelectorAll('details.advanced')) {
    const note = part.querySelector('[data-advanced-note]');
    const fields = [...part.querySelectorAll('[data-default]')];
    // Without the standard of every field "all at their standard" is no
    // statement the page can make.
    const known = fields.length > 0 && [...part.querySelectorAll('[name]')]
      .filter((f) => !['hidden', 'file', 'submit', 'button'].includes(f.type) && f.closest('form[data-draft]'))
      .every((f) => fields.includes(f));
    const differs = (f) => (f.type === 'checkbox' ? (f.checked ? '1' : '') : plain(f.value)) !== plain(f.dataset.default);
    const count = () => {
      // Two fields of one value, such as address and port, count once.
      const places = new Set(fields.filter((f) => !f.closest('[data-when][hidden]') && differs(f)).map((f) => f.closest('.field') || f));
      note.textContent = places.size === 0 ? (known ? note.dataset.none : '')
        : places.size === 1 ? note.dataset.single : note.dataset.many.replace('%d', places.size);
      note.classList.toggle('differs', places.size > 0);
    };
    part.addEventListener('input', count);
    part.addEventListener('change', count);
    count();
    // The value a refusal is about may stand here.
    if (document.querySelector('.settings-body .flash.error')) {
      part.open = true;
    }
  }
  openChanged();
}

// A field the browser refuses must be visible, wherever it is folded.
document.addEventListener('invalid', (event) => {
  for (let part = event.target.closest('details'); part; part = part.parentElement.closest('details')) {
    part.open = true;
  }
}, true);

// undoPlace returns the element whose last child is the undo button of a
// field: the group (.field) of its controls and unit, or the name of a
// switch, which stands behind the switch. A control on its own gets a group.
function undoPlace(f) {
  const group = f.closest('.fields') || f.closest('.field');
  if (group) {
    return group;
  }
  const name = f.type === 'checkbox' && (f.closest('label') || f.closest('table.props tr')?.cells[0]);
  if (name) {
    return name;
  }
  const box = document.createElement('span');
  box.className = 'field';
  const unit = f.nextElementSibling;
  f.before(box);
  box.append(f);
  if (unit?.classList.contains('unit')) {
    box.append(unit);
  }
  return box;
}

// A row with a body (EditRow.Body) opens and closes below its values.
document.addEventListener('click', (event) => {
  const button = event.target.closest?.('[data-row-open]');
  if (button) {
    button.setAttribute('aria-expanded', String(button.closest('tbody.row').classList.toggle('unfolded')));
  }
});

// Tables of settings (webui/edittable.go). A row turns into its form in
// place; the form belongs to the fields by its id. data-together keeps two
// fields at a value they take and leave together, and a table that is one
// form tells what follows from the chosen values.
function setupEditTables(drafts) {
  for (const table of document.querySelectorAll('.edit-table')) {
    // A field named "id" hides the property id of its form.
    for (const d of drafts.filter((d) => table.contains(d.form) && d.form.hasAttribute('id'))) {
      const id = d.form.getAttribute('id');
      const row = d.form.closest('tbody.row');
      const effects = d.form.querySelector('.effects');
      let coupled = '';
      const refresh = () => {
        if (!effects) {
          return;
        }
        const changed = d.fields.filter((f) => d.value(f) !== d.base(f));
        const texts = new Set(coupled ? [coupled] : []);
        for (const f of changed) {
          (f.selectedOptions?.[0]?.dataset.effect || '').split('\n').filter(Boolean).forEach((t) => texts.add(t));
        }
        const box = effects.querySelector('[data-effects]');
        box.querySelectorAll('p.follows').forEach((p) => p.remove());
        box.prepend(...[...texts].map((t) => Object.assign(document.createElement('p'), { textContent: t, className: 'follows' })));
        effects.hidden = d.unsaved() === 0;
      };
      for (const f of d.fields) {
        f.addEventListener('change', () => {
          const other = d.form.elements[f.dataset.together];
          if (other) {
            const at = f.dataset.togetherValue;
            coupled = '';
            if ((f.value === at) !== (other.value === at)) {
              // Taking one field back takes the other back as well.
              other.value = d.value(f) === d.base(f) ? d.base(other) : f.value;
              coupled = f.value === at ? f.dataset.enter : f.dataset.leave;
              d.update();
            }
          }
          refresh();
        });
        f.addEventListener('input', refresh);
      }
      const show = (open) => {
        row?.classList.toggle('open', open);
        const add = table.querySelector(`button.add[data-row-edit="${id}"]`);
        if (add) {
          add.hidden = open;
        }
      };
      const button = table.querySelector(`[data-row-edit="${id}"]`);
      button?.addEventListener('click', () => {
        show(true);
        row.querySelector('tr.edit :is(input, select):not([type="hidden"])')?.focus();
      });
      d.form.querySelector('[data-row-cancel]')?.addEventListener('click', () => {
        coupled = '';
        d.reset();
        show(false);
        refresh();
        d.form.dispatchEvent(new Event('change', { bubbles: true }));
        button?.focus();
      });
      refresh();
    }
  }
}

// pageSave puts the saving of a settings page into its header: one
// "Save" for all forms of the page that are saved in the draft, e.g. the
// time zone and the log target. The changed forms are sent one after the
// other. The page is only left when all are accepted, so that a refused value
// can be corrected. The bars of the single forms stay for a browser without
// script.
function pageSave(drafts, words) {
  const list = drafts.filter((d) => (d.bar || d.form.closest('.edit-table')) && !d.form.classList.contains('inline'));
  const head = document.querySelector('[data-settings-save]');
  if (list.length === 0 || !head) {
    return;
  }
  const status = head.querySelector('[data-settings-status]');
  const reset = head.querySelector('[data-settings-reset]');
  const save = head.querySelector('[data-settings-submit]');
  head.hidden = false;
  for (const d of list.filter((d) => d.bar)) {
    d.bar.hidden = true;
  }
  const count = () => list.reduce((n, d) => n + d.unsaved(), 0);
  const refresh = () => {
    const n = count();
    head.classList.toggle('dirty', n > 0);
    reset.hidden = n === 0;
    save.disabled = n === 0;
    status.textContent = n > 0 ? (n === 1 ? words.unsavedOne : words.unsavedMany.replace('%d', n)) : '';
  };
  document.addEventListener('input', refresh);
  document.addEventListener('change', refresh);
  reset.addEventListener('click', () => {
    for (const d of list) {
      (d.form.querySelector('[data-row-cancel]') || d.form.querySelector('[data-draft-reset]'))?.click();
    }
    refresh();
  });
  const unsaved = () => list.filter((d) => d.unsaved() > 0);
  save.addEventListener('click', () => {
    saveAll(unsaved());
  });
  // Saving with the Enter key or a button of the form does the same. Buttons
  // with a target of their own, for example a preview, are sent as usual
  // unless that loses what is not saved in another form.
  for (const d of list) {
    d.form.addEventListener('submit', (event) => {
      const others = unsaved().filter((o) => o !== d);
      if (others.length > 0 || !event.submitter?.hasAttribute('formaction')) {
        event.preventDefault();
        event.stopPropagation(); // the page stays, see beforeunload
        saveAll([...others, d]);
      }
    });
  }
  async function saveAll(dirty) {
    for (const d of dirty) {
      if (!d.form.reportValidity()) {
        return;
      }
    }
    save.disabled = true;
    const refused = [];
    for (const d of dirty) {
      d.prepare();
      const error = await send(d.form);
      if (error) {
        refused.push(dirty.length > 1 ? `${d.form.elements._title?.value || ''}: ${error}` : error);
        continue;
      }
      // The values are sent: leaving the page asks no more for them.
      for (const f of d.fields) {
        d.saved.set(f, d.value(f));
      }
      d.secrets.forEach((f) => { f.value = ''; });
    }
    if (refused.length > 0) {
      // The page stays, so that the refused values can be corrected.
      document.querySelectorAll('.save-refused').forEach((e) => e.remove());
      const box = Object.assign(document.createElement('div'), { className: 'flash error save-refused' });
      box.setAttribute('role', 'alert');
      box.append(...refused.map((text) => Object.assign(document.createElement('div'), { textContent: text })));
      head.closest('.settings-head').after(box);
      box.scrollIntoView({ block: 'center' });
      list.forEach((d) => d.update());
      openChanged();
      refresh();
      return;
    }
    const target = new URL(location.href);
    target.searchParams.delete('err');
    target.searchParams.set('ok', 'drafted');
    location.assign(target);
  }

  // send saves one form in the draft; it returns the reason of a refusal,
  // which the answer shows like after a normal submission.
  async function send(form) {
    try {
      const response = await fetch(form.action, { method: 'POST', body: new FormData(form), credentials: 'same-origin' });
      if (response.ok && !new URL(response.url).searchParams.get('err')) {
        return '';
      }
      const page = new DOMParser().parseFromString(await response.text(), 'text/html');
      return page.querySelector('.flash.error')?.textContent.trim() || `HTTP ${response.status}`;
    } catch (error) {
      return error.message;
    }
  }
  refresh();
}

// Immediate system changes and the activation of system settings ask for
// the password of the signed-in administrator in a dialog. A form with
// data-reauth names the question; data-reauth-field the field that carries
// the password (default "password").
(() => {
  const dialog = document.getElementById('reauth-dialog');
  if (!dialog) {
    return;
  }
  const input = dialog.querySelector('input[name="reauth_password"]');
  const code = dialog.querySelector('input[name="reauth_code"]'); // with a second factor only
  const question = dialog.querySelector('[data-reauth-question]');
  const clear = () => {
    input.value = '';
    if (code) {
      code.value = '';
    }
  };
  const set = (form, name, value) => {
    let field = form.querySelector(`input[type="hidden"][name="${name}"]`);
    if (!field) {
      field = document.createElement('input');
      field.type = 'hidden';
      field.name = name;
      form.append(field);
    }
    field.value = value;
  };
  dialog.querySelector('[data-reauth-cancel]').addEventListener('click', () => dialog.close('cancel'));
  document.addEventListener('submit', (event) => {
    const form = event.target;
    if (event.defaultPrevented || !form.matches('form[data-reauth]')) {
      return;
    }
    if (form.dataset.reauthed === '1') {
      delete form.dataset.reauthed;
      return;
    }
    event.preventDefault();
    const submitter = event.submitter;
    question.textContent = form.dataset.reauth;
    clear();
    dialog.returnValue = '';
    dialog.showModal();
    input.focus();
    dialog.addEventListener('close', () => {
      const password = input.value;
      const oneTime = code?.value;
      clear();
      if (dialog.returnValue !== 'ok' || !password) {
        return;
      }
      set(form, form.dataset.reauthField || 'password', password);
      if (code) {
        set(form, '_code', oneTime);
      }
      form.dataset.reauthed = '1';
      form.requestSubmit(submitter && submitter.form === form ? submitter : undefined);
    }, { once: true });
  });
})();

// A countdown shows the time left to confirm a change of the management
// network before gateOS takes it back.
for (const element of document.querySelectorAll('[data-deadline]')) {
  const end = Date.parse(element.dataset.deadline);
  const tick = () => {
    const seconds = Math.max(0, Math.round((end - Date.now()) / 1000));
    element.textContent = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
    if (seconds > 0) {
      setTimeout(tick, 1000);
    } else {
      // The change is taken back now: show the state without the question.
      // The page can be the answer to a form, so it is not simply reloaded.
      setTimeout(() => location.replace(document.querySelector('[data-page]')?.dataset.page || location.pathname), 5000);
    }
  };
  if (!Number.isNaN(end)) {
    tick();
  }
}

// A key or certificate can be read from a file into the text field named by
// data-file-for, in place of its content or, with data-file-append, after it.
// Without script the field takes pasted text only.
document.querySelectorAll('[data-file-for]').forEach((label) => {
  const input = label.querySelector('input[type=file]');
  const field = label.closest('form')?.querySelector(`textarea[name="${label.dataset.fileFor}"]`);
  if (!input || !field || !window.FileReader) {
    return;
  }
  label.hidden = false;
  input.addEventListener('change', () => {
    const file = input.files[0];
    if (!file || file.size > 64 * 1024) {
      input.value = '';
      return;
    }
    file.text().then((text) => {
      const current = 'fileAppend' in label.dataset ? field.value.trim() : '';
      field.value = (current ? current + '\n' : '') + text.trim();
      field.rows = Math.max(field.rows, Math.min(6, field.value.split('\n').length));
      field.dispatchEvent(new Event('input', { bubbles: true }));
      input.value = '';
    });
  });
});

// A field that needs a check box, e.g. the system account the role of an
// administrator, is disabled and cleared without it. The server checks the
// role as well.
document.querySelectorAll('[data-requires]').forEach((field) => {
  const role = document.getElementById(field.dataset.requires);
  if (!role) {
    return;
  }
  const update = () => {
    field.disabled = !role.checked;
    if (field.disabled) {
      field.checked = false;
    }
    field.closest('tr')?.classList.toggle('is-disabled', field.disabled);
  };
  role.addEventListener('change', update);
  update();
});

// "All on" and "all off" of a group of check boxes: the buttons stand in
// the heading row; the check boxes in the row after it.
for (const bar of document.querySelectorAll('[data-check-all]')) {
  const row = bar.closest('tr')?.nextElementSibling;
  const boxes = row ? [...row.querySelectorAll('input[type="checkbox"]')] : [];
  if (boxes.length < 2) {
    continue;
  }
  bar.hidden = false;
  bar.addEventListener('click', (event) => {
    const button = event.target.closest('[data-check]');
    if (!button) {
      return;
    }
    for (const box of boxes) {
      box.checked = button.dataset.check === '1';
    }
    boxes[0].dispatchEvent(new Event('change', { bubbles: true }));
  });
}

// A page opened from a search unfolds the advanced settings that have a word
// searched for. The words last for the next page only.
const searchedKey = 'settings-searched';

function rememberSearch(text) {
  sessionStorage.setItem(searchedKey, text.trim());
}

(() => {
  const words = foldText(sessionStorage.getItem(searchedKey) || '').split(/\s+/).filter((w) => w.length > 1);
  sessionStorage.removeItem(searchedKey);
  for (const part of document.querySelectorAll('details.advanced')) {
    const body = [...part.children].filter((e) => e.tagName !== 'SUMMARY').map((e) => foldText(e.textContent)).join(' ');
    if (words.some((w) => body.includes(w))) {
      part.open = true;
    }
  }
})();

// foldText makes texts comparable for a search: small letters without accents.
function foldText(text) {
  return text.toLocaleLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
}

// Search of the settings menu: hides the entries whose title and search
// words do not contain every word typed; Enter opens the first entry left.
(() => {
  const input = document.querySelector('[data-settings-search]');
  if (!input) {
    return;
  }
  const menu = document.querySelector('.settings-menu');
  const none = document.querySelector('[data-settings-none]');
  const links = [...menu.querySelectorAll('a[data-search]')];
  input.closest('[data-settings-find]').hidden = false;
  // The search unfolds the groups with a match and restores them after it.
  const groups = [...menu.querySelectorAll('.settings-group')];
  const folding = groups.filter((group) => group.tagName === 'DETAILS');
  let before = null;
  const filter = () => {
    const words = foldText(input.value).split(/\s+/).filter(Boolean);
    let shown = 0;
    for (const link of links) {
      const text = foldText(link.dataset.search);
      const match = words.every((w) => text.includes(w));
      link.hidden = !match;
      shown += match ? 1 : 0;
    }
    if (words.length > 0 && !before) {
      before = folding.map((group) => group.open);
    }
    for (const group of groups) {
      group.hidden = ![...group.querySelectorAll('a[data-search]')].some((a) => !a.hidden);
    }
    if (before) {
      folding.forEach((group, i) => { group.open = words.length > 0 ? !group.hidden : before[i]; });
    }
    if (words.length === 0) {
      before = null;
    }
    none.hidden = shown > 0;
  };
  input.addEventListener('input', filter);
  menu.addEventListener('click', () => rememberSearch(input.value));
  input.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      const first = links.find((a) => !a.hidden);
      if (first) {
        event.preventDefault();
        rememberSearch(input.value);
        location.assign(first.href);
      }
    } else if (event.key === 'Escape') {
      input.value = '';
      filter();
    }
  });
})();

// The search of the interface: Strg+K or "/" opens it. It filters the pages
// of the menu and of the settings by all typed words and offers to search
// the log for the text; arrow keys move, Enter opens, Escape closes.
(() => {
  const box = document.querySelector('[data-jump]');
  if (!box) {
    return;
  }
  const input = box.querySelector('[data-jump-input]');
  const list = box.querySelector('[data-jump-list]');
  const none = box.querySelector('[data-jump-none]');
  const pages = [...list.querySelectorAll('a[data-search]')];
  const queries = [...list.querySelectorAll('[data-jump-query] a')];
  const limit = 8;
  let active = -1;
  const shown = () => [...list.querySelectorAll('li:not([hidden]) a')];
  const mark = (index) => {
    const links = shown();
    active = links.length ? (index + links.length) % links.length : -1;
    links.forEach((a, i) => a.parentElement.setAttribute('aria-selected', i === active));
    if (active >= 0) {
      const li = links[active].parentElement;
      li.id ||= 'jump-' + Math.random().toString(36).slice(2);
      input.setAttribute('aria-activedescendant', li.id);
    } else {
      input.removeAttribute('aria-activedescendant');
    }
  };
  const close = () => {
    list.hidden = true;
    none.hidden = true;
    input.setAttribute('aria-expanded', 'false');
  };
  const filter = () => {
    const text = input.value.trim();
    const words = text.toLowerCase().split(/\s+/).filter(Boolean);
    if (words.length === 0) {
      close();
      return;
    }
    let count = 0;
    for (const a of pages) {
      const hay = a.dataset.search.toLowerCase();
      const hit = count < limit && words.every((w) => hay.includes(w));
      a.parentElement.hidden = !hit;
      count += hit ? 1 : 0;
    }
    for (const a of queries) {
      a.href = a.dataset.base + (a.dataset.base.includes('?') ? '&' : '?') + 'q=' + encodeURIComponent(text);
      a.firstElementChild.textContent = a.dataset.text.replace('%s', text);
      a.parentElement.hidden = false;
    }
    list.hidden = false;
    none.hidden = count > 0 || queries.length > 0;
    input.setAttribute('aria-expanded', 'true');
    mark(0);
  };
  input.addEventListener('input', filter);
  input.addEventListener('focus', filter);
  input.addEventListener('keydown', (event) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      mark(active + (event.key === 'ArrowDown' ? 1 : -1));
    } else if (event.key === 'Enter') {
      const link = shown()[active];
      if (link) {
        event.preventDefault();
        rememberSearch(input.value);
        location.assign(link.href);
      }
    } else if (event.key === 'Escape') {
      input.value = '';
      close();
      input.blur();
    }
  });
  list.addEventListener('click', () => rememberSearch(input.value));
  box.addEventListener('focusout', (event) => {
    if (!box.contains(event.relatedTarget)) {
      close();
    }
  });
  document.addEventListener('keydown', (event) => {
    const typing = event.target.closest?.('input, textarea, select, [contenteditable="true"]');
    if ((event.key === 'k' && (event.ctrlKey || event.metaKey)) || (event.key === '/' && !typing)) {
      event.preventDefault();
      input.focus();
      input.select();
    }
  });
})();

// The filter of the task list of the overview shows all tasks, only the
// decisions or only the deadlines.
for (const bar of document.querySelectorAll('[data-queue-filter]')) {
  const list = bar.closest('section')?.querySelector('[data-queue]');
  bar.addEventListener('click', (event) => {
    const button = event.target.closest('button');
    if (!button || !list) {
      return;
    }
    for (const other of bar.querySelectorAll('button')) {
      other.setAttribute('aria-pressed', other === button);
    }
    for (const item of list.children) {
      item.hidden = button.dataset.kind !== '' && item.dataset.kind !== button.dataset.kind;
    }
  });
}

// Tiles of the start page open the drawer named in aria-controls below their
// row; one drawer of a page is open at a time, and its pointer marks the tile.
{
  const toggles = [...document.querySelectorAll('[data-drawer-toggle]')];
  for (const toggle of toggles) {
    toggle.addEventListener('click', () => {
      const drawer = document.getElementById(toggle.getAttribute('aria-controls'));
      const open = toggle.getAttribute('aria-expanded') !== 'true';
      for (const other of toggles) {
        other.setAttribute('aria-expanded', 'false');
        const target = document.getElementById(other.getAttribute('aria-controls'));
        if (target) {
          target.hidden = true;
        }
      }
      if (!drawer || !open) {
        return;
      }
      toggle.setAttribute('aria-expanded', 'true');
      drawer.hidden = false;
      const tile = toggle.getBoundingClientRect();
      const box = drawer.getBoundingClientRect();
      drawer.style.setProperty('--pointer', `${Math.round(tile.left + tile.width / 2 - box.left - 6)}px`);
    });
  }
}

// Copy buttons copy the text of data-copy and confirm it with data-copied;
// without a script they stay hidden. A data-poll element reloads the page
// once the answer of its address differs from data-poll-value, so that a
// step of the commissioning that the system detects is shown as done;
// data-poll-seconds shortens the wait. A button with data-fill-<name>
// attributes puts their values into the fields of its form.
for (const button of document.querySelectorAll('[data-copy]')) {
  button.hidden = false;
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(button.dataset.copy);
      button.textContent = button.dataset.copied;
    } catch {
      button.disabled = true;
    }
  });
}
{
  const poll = document.querySelector('[data-poll]');
  if (poll) {
    const wait = Number(poll.dataset.pollSeconds || 10) * 1000;
    const tick = async () => {
      try {
        const response = await fetch(poll.dataset.poll, { cache: 'no-store', headers: { 'X-Background': '1' } });
        if (response.status === 401) {
          location.reload(); // the session has ended: to the sign-in
          return;
        }
        if (response.ok && (await response.text()).trim() !== poll.dataset.pollValue) {
          location.reload();
          return;
        }
      } catch {
        // The next attempt follows.
      }
      setTimeout(tick, wait);
    };
    setTimeout(tick, wait);
  }
}
for (const button of document.querySelectorAll('form button[type=button]')) {
  const fill = [...button.attributes].filter((a) => a.name.startsWith('data-fill-'));
  if (fill.length === 0) continue;
  button.hidden = false;
  button.addEventListener('click', () => {
    for (const { name, value } of fill) {
      const field = button.form.elements[name.slice('data-fill-'.length)];
      field.value = value;
      field.dispatchEvent(new Event('input', { bubbles: true }));
      field.dispatchEvent(new Event('change', { bubbles: true }));
    }
  });
}

// Upload of an update: each file of the form goes as the body of its own
// request to data-update-upload, with a progress bar; the first one clears
// an unfinished earlier upload. Then the form is sent, which starts the
// check by gatectl.
for (const form of document.querySelectorAll('form[data-update-upload]')) {
  const input = form.querySelector('input[type=file]');
  const bar = form.querySelector('[data-upload-progress]');
  const status = form.querySelector('[data-upload-status]');
  const token = form.querySelector('input[name=csrf_token]').value;
  const send = (file, first) => new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    const url = form.dataset.updateUpload + '?name=' + encodeURIComponent(file.name) + (first ? '&first=1' : '');
    request.open('POST', url);
    request.setRequestHeader('X-CSRF-Token', token);
    request.upload.addEventListener('progress', (event) => {
      if (event.lengthComputable) bar.value = Math.round((event.loaded / event.total) * 100);
    });
    request.addEventListener('load', () => (request.status === 204 ? resolve() : reject(new Error(request.responseText.trim()))));
    request.addEventListener('error', () => reject(new Error('')));
    request.send(file);
  });
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const files = [...input.files];
    if (files.length === 0) return;
    const button = form.querySelector('button');
    button.disabled = true;
    bar.hidden = false;
    try {
      for (const [index, file] of files.entries()) {
        bar.value = 0;
        status.textContent = form.dataset.uploadSending + ' ' + file.name + ' (' + (index + 1) + '/' + files.length + ')';
        await send(file, index === 0);
      }
      input.disabled = true;
      form.submit();
    } catch (error) {
      status.textContent = form.dataset.uploadFailed + (error.message ? ' ' + error.message : '');
      button.disabled = false;
      bar.hidden = true;
    }
  });
}

// Explanations of single settings (.note in the rows of property tables,
// .hint.info) stand behind an information button: pointing at it shows the text, a click keeps
// it open until Escape or a click elsewhere. Without script or without
// popovers the texts stay in the page (see app.css).
// On every page a button with data-explain opens the same bubble with the
// text of its title, one paragraph a line; without script the browser shows
// the title itself.
(() => {
  const body = document.querySelector('.settings-body');
  if (!HTMLElement.prototype.showPopover) {
    body?.classList.add('plain-notes');
    return;
  }
  const bubble = document.createElement('div');
  bubble.id = 'info-bubble';
  bubble.className = 'info-bubble';
  bubble.popover = 'manual';
  bubble.setAttribute('role', 'status');
  document.body.append(bubble);
  const texts = new Map();
  let current = null;
  let pinned = false;
  let timer = 0;

  const close = () => {
    clearTimeout(timer);
    if (current) {
      current.setAttribute('aria-expanded', 'false');
      current = null;
      pinned = false;
      bubble.hidePopover();
    }
  };
  const open = (button, pin) => {
    clearTimeout(timer);
    if (current !== button) {
      close();
      const notes = texts.get(button) ?? button.dataset.explain.split('\n').map((line) => {
        const note = document.createElement('p');
        note.textContent = line;
        return note;
      });
      bubble.replaceChildren(...notes.map((note) => {
        const p = document.createElement('p');
        p.append(...[...note.childNodes].map((n) => n.cloneNode(true)));
        return p;
      }));
      bubble.showPopover();
      const at = button.getBoundingClientRect();
      const left = Math.min(at.left - 8, document.documentElement.clientWidth - bubble.offsetWidth - 8);
      const below = at.bottom + 4;
      const fits = below + bubble.offsetHeight <= window.innerHeight - 8;
      bubble.style.left = Math.max(8, left) + 'px';
      bubble.style.top = (fits ? below : Math.max(8, at.top - bubble.offsetHeight - 4)) + 'px';
      button.setAttribute('aria-expanded', 'true');
      current = button;
    }
    pinned = pinned || pin;
  };
  const leave = () => {
    clearTimeout(timer);
    if (!pinned) {
      timer = setTimeout(close, 200);
    }
  };
  const toggle = (button) => {
    if (current === button && pinned) {
      close();
    } else {
      open(button, true);
    }
  };
  // Rows and charts are replaced while the page is open, so the document
  // listens for their buttons.
  const explained = (event) => {
    const button = event.target.closest?.('button[data-explain]');
    if (button?.title) {
      button.dataset.explain = button.title;
      button.setAttribute('aria-description', button.title);
      button.removeAttribute('title');
    }
    return button;
  };
  document.addEventListener('pointerover', (event) => {
    const button = explained(event);
    if (button && event.pointerType === 'mouse' && !button.contains(event.relatedTarget)) {
      clearTimeout(timer);
      timer = setTimeout(() => open(button, false), 120);
    }
  });
  document.addEventListener('pointerout', (event) => {
    if (explained(event) && event.pointerType === 'mouse') {
      leave();
    }
  });
  document.addEventListener('focusin', (event) => {
    const button = explained(event);
    if (button?.matches(':focus-visible')) {
      open(button, false);
    }
  });
  document.addEventListener('focusout', (event) => {
    if (explained(event)) {
      leave();
    }
  });
  document.addEventListener('click', (event) => {
    const button = explained(event);
    if (button) {
      toggle(button);
    }
  });
  const create = (title, notes) => {
    const word = body.dataset.info;
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'info-button';
    button.setAttribute('aria-label', title ? word + ': ' + title : word);
    button.setAttribute('aria-expanded', 'false');
    button.setAttribute('aria-controls', bubble.id);
    texts.set(button, notes);
    button.addEventListener('pointerenter', (event) => {
      if (event.pointerType === 'mouse') {
        clearTimeout(timer);
        timer = setTimeout(() => open(button, false), 120);
      }
    });
    button.addEventListener('pointerleave', leave);
    button.addEventListener('click', () => toggle(button));
    return button;
  };
  bubble.addEventListener('pointerenter', () => clearTimeout(timer));
  bubble.addEventListener('pointerleave', leave);
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') {
      close();
    }
  });
  document.addEventListener('pointerdown', (event) => {
    if (current && !bubble.contains(event.target) && !current.contains(event.target)) {
      close();
    }
  });
  window.addEventListener('scroll', close, { passive: true });
  window.addEventListener('resize', close);

  if (!body) {
    return;
  }
  let count = 0;
  const describe = (field, note) => {
    note.id = note.id || 'note-' + (++count);
    if (field && !field.hasAttribute('aria-describedby')) {
      field.setAttribute('aria-describedby', note.id);
    }
  };
  for (const note of body.querySelectorAll(':is(table.props, table.matrix) tr:not(.group) .note:not(.keep)')) {
    const title = [...note.parentElement.childNodes].filter((n) => n !== note && !n.classList?.contains('note'))
      .map((n) => n.textContent).join(' ').trim();
    note.before(create(title, [note]));
    if (note.closest('th[scope="row"]')) {
      describe(note.closest('tr').querySelector('td :is(input:not([type="hidden"]), select, textarea)'), note);
    }
  }
  // A paragraph below a heading moves to that heading, one at the top of a
  // page to the title of the page, one in a numbered step to the title of the
  // step; elsewhere the button takes its place.
  const headings = new Map();
  for (const note of body.querySelectorAll('.hint.info')) {
    let before = note.previousElementSibling;
    while (before?.matches('.hint.info, .flash, input[type="hidden"]')) {
      before = before.previousElementSibling;
    }
    let heading = null;
    if (note.closest('li')) {
      heading = note.closest('li').querySelector('strong');
    } else if (!before) {
      heading = note.closest('details') ? null : body.querySelector('.settings-head h1');
    } else if (before.matches('h2')) {
      heading = before;
    } else if (before.matches('.card-head')) {
      heading = before.querySelector('h2');
    }
    if (!heading) {
      const button = create('', [note]);
      button.classList.add('with-text');
      button.textContent = body.dataset.info;
      note.before(button);
    } else if (headings.has(heading)) {
      headings.get(heading).push(note);
    } else {
      headings.set(heading, [note]);
      heading.append(create(heading.textContent.trim(), headings.get(heading)));
    }
  }
})();

// The answer to a settings form stands at the address of the form. The
// address bar gets the page it shows, so reloading opens this page and does
// not send the form again.
(() => {
  const page = document.querySelector('.settings-body')?.dataset.page;
  if (page && new URL(page, location.href).pathname !== location.pathname) {
    history.replaceState(history.state, '', page);
  }
})();
