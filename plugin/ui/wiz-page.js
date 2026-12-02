// @ts-nocheck -- plain browser JS served as-is by the core
// wiz-page: the WiZ devices of this system (list, remove) and, inside the
// "Gerät hinzufügen" dialog, the network search with one button per device
// (wiz-add-page). The plugin (Go) validates everything again. DOM is built
// with createElement/textContent only.
const PLUGIN_ID = 'wiz';
const REFRESH_MS = 5000;
const MAX_NAME = 64;

// --- texts ---------------------------------------------------------------------
// Inside the sandbox frame of market plugins the page has an opaque origin: it
// cannot fetch /api and cannot submit forms. Texts therefore come from
// window.smarthome.t (the bridge knows the plugin's translations); only
// outside the sandbox the config-schema endpoint is the fallback.

let texts = {};

async function loadTexts() {
  if (window.origin === 'null') return; // sandboxed: no fetch of /api possible
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const tr = (await res.json()).translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

/** The text for key, or undefined if neither the bridge nor the fallback knows it. */
function lookup(key) {
  const t = window.smarthome && window.smarthome.t;
  if (typeof t === 'function') {
    const v = t(key);
    if (typeof v === 'string' && v !== '' && v !== key) return v;
  }
  return texts[key];
}

function tr(key, params) {
  let msg = lookup(key);
  if (msg === undefined) msg = key;
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_duplicate" -> "duplicate"). */
function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

function errorText(e) {
  const code = errorCode(e);
  const known = code ? lookup(`wiz.err.${code}`) : undefined;
  if (known !== undefined) return known;
  return e && e.message ? e.message : String(e);
}

// --- validation, the same rules as the Go plugin -------------------------------

const isIPv4 = (s) => /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(s) && s.split('.').every((p) => Number(p) <= 255 && !/^0\d/.test(p));

/** A private (or loopback) IPv4 address. */
export function privateIPv4(s) {
  if (!isIPv4(s)) return false;
  const [a, b] = s.split('.').map(Number);
  return a === 10 || a === 127 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168);
}

/** Error text per field name for the manual form values (empty object: valid). */
export function validate(v) {
  const errors = {};
  if (!privateIPv4(v.ip.trim())) errors.ip = tr('wiz.val.ip');
  const name = v.name.trim();
  if ([...name].length > MAX_NAME) errors.name = tr('wiz.val.name_long');
  else if (/[\u0000-\u001f\u007f-\u009f]/.test(name)) errors.name = tr('wiz.val.name_control');
  return errors;
}

// --- DOM -----------------------------------------------------------------------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

function button(label, onClick, className = '') {
  const b = el('button', { type: 'button', textContent: label, className });
  b.addEventListener('click', onClick);
  return b;
}

const style = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 1rem 0 .5rem; font-size: 1rem; }

  section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  td.actions { display: flex; gap: .5rem; align-items: center; }
  details { margin-block: .75rem; }
  summary { cursor: pointer; font-weight: 600; margin-bottom: .5rem; }
  label.field { display: grid; gap: .35rem; margin-block: .6rem; max-width: 28rem; }
  /* Same look as the app's controls: the theme tokens reach into the shadow DOM. */
  input, select {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); min-height: var(--control-height, 2.5rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit); max-width: 100%;
  }
  input[aria-invalid="true"] { border-color: var(--color-problem, #c00); }
  input:focus-visible, select:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-text, #000) 30%, var(--color-border, #8884)); }
  button:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 2px; }
  button:disabled { opacity: .55; cursor: default; }
  button.primary, button.danger { min-height: var(--control-height, 2.5rem); padding-inline: var(--space-4, 1rem); border-color: transparent; }
  button.primary { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); }
  button.danger { background: var(--color-problem, #c0392b); color: #fff; }
`;

/** Devices sorted by name (case-insensitive, natural numbers), then by the second key. */
function sortedByName(list, second) {
  const collator = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true });
  return [...list].sort((a, b) => collator.compare(a.name, b.name) || collator.compare(a[second], b[second]));
}

function messageNodes(message) {
  if (!message) return [];
  return [el('p', { className: message.kind, role: message.kind === 'error' ? 'alert' : 'status', textContent: message.text })];
}

const UI_KIND = { light: 'wiz.ui.kind.light', plug: 'wiz.ui.kind.plug' };
const ADD_KIND = { light: 'wiz.add.kind.light', plug: 'wiz.add.kind.plug' };
const kindText = (map, kind) => (map[kind] ? tr(map[kind]) : kind);

class WizPage extends HTMLElement {
  data = null; // {devices}
  message = null; // {kind: 'error' | 'ok', text}
  confirmMAC = null; // MAC waiting for the removal confirmation

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
    this.timer = setInterval(() => this.refresh(true), REFRESH_MS);
  }

  disconnectedCallback() {
    clearInterval(this.timer);
  }

  async refresh(quiet = false) {
    try {
      this.data = await call('list');
      if (!quiet) this.message = this.message && this.message.kind === 'ok' ? this.message : null;
    } catch (e) {
      if (!quiet) this.message = { kind: 'error', text: `${tr('wiz.ui.error')}: ${errorText(e)}` };
    }
    this.render();
  }

  render() {
    const parts = [el('style', { textContent: style }), ...messageNodes(this.message)];
    if (this.data) parts.push(this.table(sortedByName(this.data.devices, 'mac')));
    parts.push(el('p', {}, button(tr('wiz.ui.refresh'), () => this.refresh())));
    this.shadowRoot.replaceChildren(...parts);
  }

  table(list) {
    if (list.length === 0) return el('p', { className: 'meta', textContent: tr('wiz.ui.empty') });
    const th = (k) => el('th', { textContent: tr(k) });
    const rows = list.map((d) => {
      const online = d.online === null ? tr('wiz.ui.online.unknown') : tr(d.online ? 'wiz.ui.online.yes' : 'wiz.ui.online.no');
      return el('tr', {}, el('td', { textContent: d.name }), el('td', { textContent: d.ip }),
        el('td', { textContent: kindText(UI_KIND, d.kind) }), el('td', { textContent: d.module }),
        el('td', { textContent: online }), el('td', { className: 'actions' }, ...this.actionsOf(d)));
    });
    return el('div', { className: 'table-wrap' }, el('table', {},
      el('thead', {}, el('tr', {}, th('wiz.ui.col.name'), th('wiz.ui.col.ip'), th('wiz.ui.col.kind'), th('wiz.ui.col.model'),
        th('wiz.ui.col.online'), el('th'))),
      el('tbody', {}, ...rows)));
  }

  actionsOf(d) {
    if (this.confirmMAC === d.mac) {
      return [el('span', { textContent: tr('wiz.ui.remove_confirm', { name: d.name }) }),
        button(tr('wiz.ui.remove_yes'), () => this.remove(d), 'danger'),
        button(tr('wiz.ui.remove_no'), () => { this.confirmMAC = null; this.render(); })];
    }
    return [button(tr('wiz.ui.remove'), () => { this.confirmMAC = d.mac; this.render(); })];
  }

  async remove(d) {
    this.confirmMAC = null;
    this.message = null;
    try {
      await call('remove', { mac: d.mac });
      this.message = { kind: 'ok', text: tr('wiz.ui.removed', { name: d.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    await this.refresh(true);
  }
}

if (!customElements.get('wiz-page')) customElements.define('wiz-page', WizPage);

/**
 * The "Gerät hinzufügen" dialog: searches the network at once, lists what
 * answered with one "Hinzufügen" button per device and "Alle hinzufügen".
 * An IP address can be entered by hand as a fallback. No <form>: the sandbox
 * frame does not allow submitting, so buttons and Enter call the methods.
 */
class WizAddPage extends HTMLElement {
  found = null; // null: not searched yet; else the devices of the last search
  scanning = false;
  adding = new Set(); // MACs being added
  addingAll = false;
  message = null;
  values = { ip: '', name: '' };
  shown = {};
  manualBusy = false;
  detailsOpen = false;

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    this.render();
    await this.scan();
  }

  get busy() {
    return this.scanning || this.addingAll || this.adding.size > 0 || this.manualBusy;
  }

  async scan() {
    if (this.busy) return;
    this.message = null;
    this.scanning = true;
    this.render();
    try {
      const res = await call('scan');
      this.found = res.found || [];
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.scanning = false;
    this.render();
  }

  markAdded(macs) {
    for (const d of this.found || []) if (macs.includes(d.mac)) d.added = true;
  }

  async addOne(d) {
    if (this.busy) return;
    this.message = null;
    this.adding.add(d.mac);
    this.render();
    try {
      const added = await call('add', { mac: d.mac, ip: d.ip });
      this.markAdded([d.mac]);
      this.message = { kind: 'ok', text: tr('wiz.add.success', { name: added.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.adding.delete(d.mac);
    this.render();
  }

  async addAll() {
    if (this.busy) return;
    const todo = (this.found || []).filter((d) => !d.added);
    if (todo.length === 0) return;
    this.message = null;
    this.addingAll = true;
    this.render();
    try {
      const res = await call('add_all', { devices: todo.map((d) => ({ mac: d.mac, ip: d.ip })) });
      this.markAdded((res.added || []).map((d) => d.mac));
      const failed = res.failed || [];
      if (failed.length === 0) {
        this.message = { kind: 'ok', text: tr('wiz.add.success_all', { count: (res.added || []).length }) };
      } else {
        const first = failed[0].code ? lookup(`wiz.err.${failed[0].code}`) : undefined;
        this.message = { kind: 'error', text: `${tr('wiz.add.partial', { count: failed.length, ips: failed.map((f) => f.ip).join(', ') })}${first ? ` ${first}` : ''}` };
      }
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.addingAll = false;
    this.render();
  }

  async addManual() {
    if (this.busy) return;
    this.message = null;
    this.shown = validate(this.values);
    if (Object.keys(this.shown).length > 0) {
      this.detailsOpen = true;
      this.message = { kind: 'error', text: tr('wiz.add.fix') };
      this.render();
      return;
    }
    this.manualBusy = true;
    this.render();
    try {
      const added = await call('add', { ip: this.values.ip.trim(), name: this.values.name.trim() });
      this.markAdded([added.mac]);
      this.message = { kind: 'ok', text: tr('wiz.add.success', { name: added.name }) };
      this.values = { ip: '', name: '' };
      this.shown = {};
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.manualBusy = false;
    this.render();
  }

  field(name, labelKey, props = {}) {
    const id = `f-${name}`;
    const input = el('input', { id, type: 'text', value: this.values[name], autocomplete: 'off', spellcheck: false, ...props });
    input.disabled = this.busy;
    const err = this.shown[name];
    if (err) input.setAttribute('aria-invalid', 'true');
    const kids = [el('span', { className: 'meta', textContent: tr(labelKey) }), input];
    if (err) kids.push(el('span', { className: 'error', role: 'alert', textContent: err }));
    input.addEventListener('input', () => {
      this.values[name] = input.value;
      // Live: update this field's message without rebuilding (keeps the focus).
      const msg = validate(this.values)[name];
      this.shown[name] = msg;
      if (msg) input.setAttribute('aria-invalid', 'true');
      else input.removeAttribute('aria-invalid');
      let note = input.parentNode.querySelector('.error');
      if (msg) {
        if (!note) { note = el('span', { className: 'error', role: 'alert' }); input.parentNode.append(note); }
        note.textContent = msg;
      } else if (note) note.remove();
    });
    input.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); this.addManual(); }
    });
    return el('label', { className: 'field', htmlFor: id }, ...kids);
  }

  list() {
    if (this.found === null) return [];
    if (this.found.length === 0) return [el('p', { className: 'meta', textContent: tr('wiz.add.none') })];
    const th = (k) => el('th', { textContent: tr(k) });
    const rows = sortedByName(this.found, 'ip').map((d) => {
      const cell = d.added
        ? el('span', { className: 'meta', textContent: tr('wiz.add.already') })
        : button(tr(this.adding.has(d.mac) ? 'wiz.add.adding' : 'wiz.add.add'), () => this.addOne(d), 'primary');
      if (!d.added) cell.disabled = this.busy;
      return el('tr', {}, el('td', { textContent: d.name }), el('td', { textContent: d.ip }),
        el('td', { textContent: kindText(ADD_KIND, d.kind) }), el('td', { textContent: d.module }), el('td', { className: 'actions' }, cell));
    });
    const open = this.found.filter((d) => !d.added).length;
    const all = button(tr(this.addingAll ? 'wiz.add.adding' : 'wiz.add.add_all'), () => this.addAll(), 'primary');
    all.disabled = this.busy || open === 0;
    return [el('p', { className: 'meta', textContent: tr('wiz.add.found', { count: this.found.length }) }),
      el('div', { className: 'table-wrap' }, el('table', {},
        el('thead', {}, el('tr', {}, th('wiz.add.col.name'), th('wiz.add.col.ip'), th('wiz.add.col.kind'), th('wiz.add.col.model'), el('th'))),
        el('tbody', {}, ...rows))),
      el('p', {}, all)];
  }

  render() {
    const scan = button(tr(this.scanning ? 'wiz.add.scanning' : 'wiz.add.scan'), () => this.scan(), this.found === null ? 'primary' : '');
    scan.disabled = this.busy;
    const manual = button(tr(this.manualBusy ? 'wiz.add.adding' : 'wiz.add.manual'), () => this.addManual());
    manual.disabled = this.busy;
    const details = el('details', { open: this.detailsOpen },
      el('summary', { textContent: tr('wiz.add.more') }),
      el('p', { className: 'meta', textContent: tr('wiz.add.more_intro') }),
      this.field('ip', 'wiz.add.ip', { placeholder: '192.168.1.20', inputMode: 'decimal' }),
      this.field('name', 'wiz.add.name', { maxLength: 200, placeholder: tr('wiz.add.name_placeholder') }),
      el('div', { className: 'row' }, manual));
    details.addEventListener('toggle', () => { this.detailsOpen = details.open; });
    this.shadowRoot.replaceChildren(el('style', { textContent: style }), ...messageNodes(this.message),
      el('p', { className: 'meta', textContent: tr('wiz.add.intro') }),
      el('div', { className: 'row' }, scan), ...this.list(), details);
  }
}

if (!customElements.get('wiz-add-page')) customElements.define('wiz-add-page', WizAddPage);
