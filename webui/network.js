'use strict';

(() => {
  const el = id => document.getElementById(id);
  const form = el('remoteForm');
  const kinds = {axip: 'AXIP', axudp: 'AXUDP', radio: 'Funk', netrom: 'NET/ROM'};
  const states = {idle: 'Getrennt', connecting: 'Verbinde …', connected: 'Verbunden', waiting: 'Wiederverbindung', stopped: 'Beendet'};
  let status, editing, timer, serial = 0, pending = false;

  function view(name) {
    const network = name === 'network';
    el('stationView').hidden = name !== 'station';
    el('networkView').hidden = !network;
    el('bbsView').hidden = name !== 'bbs';
    for (const [tab, active] of [['stationTab', name === 'station'], ['networkTab', network], ['bbsTab', name === 'bbs']]) {
      el(tab).classList.toggle('active', active);
      el(tab).setAttribute('aria-pressed', String(active));
    }
    clearInterval(timer);
    if (network) {
      request();
      timer = setInterval(() => request(), 2500);
    }
  }
  el('stationTab').onclick = () => view('station');
  el('networkTab').onclick = () => view('network');
  el('bbsTab').onclick = () => { view('bbs'); el('bbsAdminRefresh').click(); };
  el('netRefresh').onclick = () => request({action: 'refresh'});

  async function request(command) {
    if (pending) return false;
    const seq = ++serial;
    if (command) {
      pending = true;
      el('netError').textContent = '';
    }
    try {
      const response = await fetch('/api/network', command ? {
        method: 'POST', headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({revision: status?.revision, ...command})
      } : {cache: 'no-store'});
      if (!response.ok) throw new Error(await response.text());
      const next = await response.json();
      if (seq === serial) render(next);
      return true;
    } catch (error) {
      if (seq !== serial) return false;
      if (!command) {
        el('engineState').textContent = 'Netzwerkstatus nicht verfügbar';
        el('engineState').classList.remove('ready');
        el('remotes').replaceChildren();
        el('netUpdated').textContent = 'Zuletzt geladene Daten';
        el('addRemote').disabled = true;
        status = null;
      }
      el('netError').textContent = error.message;
      return false;
    } finally {
      if (command) pending = false;
    }
  }

  function fields() {
    const kind = el('remoteKind').value;
    for (const [name, shown] of [['port', kind !== 'netrom'], ['host', kind === 'axip' || kind === 'axudp'], ['udp', kind === 'axudp']]) {
      const field = el(name + 'Field');
      field.hidden = !shown;
      field.querySelector('input').disabled = !shown;
    }
  }

  function edit(node = {}) {
    if (!status) return;
    editing = {id: node.id || '', revision: status.revision};
    el('netError').textContent = '';
    el('remoteCall').value = node.call || '';
    el('remoteKind').value = node.kind || 'axudp';
    el('remotePort').value = node.port || 1;
    el('remoteHost').value = node.host || '';
    el('remoteUDP').value = node.udp || 10093;
    el('remoteRetry').checked = node.retry ?? true;
    el('remoteMailbox').value = node.mailbox || '';
    el('remoteConvers').value = node.convers || '';
    el('remoteForward').checked = !!node.forward;
    form.hidden = false;
    fields();
    el('remoteCall').focus();
  }
  el('addRemote').disabled = true;
  el('addRemote').onclick = () => edit();
  el('cancelRemote').onclick = () => { form.hidden = true; };
  el('remoteKind').onchange = fields;
  el('useNode').onclick = () => {
    const call = el('knownNode').value;
    const saved = status?.remotes.find(n => n.kind === 'netrom' && n.call === call);
    edit(saved || {call, kind: 'netrom'});
  };
  form.onsubmit = async event => {
    event.preventDefault();
    const value = id => el(id).disabled ? '' : el(id).value.trim();
    const node = {
      call: value('remoteCall'), kind: value('remoteKind'), port: +value('remotePort'),
      host: value('remoteHost'), udp: +value('remoteUDP'), retry: el('remoteRetry').checked,
      mailbox: value('remoteMailbox'), convers: value('remoteConvers'), forward: el('remoteForward').checked
    };
    if (await request({action: 'save', ...editing, node})) form.hidden = true;
  };

  function element(tag, text, className = '') {
    const item = document.createElement(tag);
    item.textContent = text;
    item.className = className;
    return item;
  }

  function row(n) {
    const root = element('div', '', 'remote');
    const info = element('div', '');
    info.append(element('strong', n.call), element('span', states[n.state], 'remoteState ' + n.state));
    let path = kinds[n.kind] + (n.port ? ' · Port ' + n.port : ' · dynamische Route');
    if (n.host) path += ' · ' + n.host + (n.udp ? ':' + n.udp : '');
    info.append(element('p', path));
    const details = [n.retry ? 'Wiederverbinden aktiv' : 'Einmalig'];
    if (n.next) details.push('Nächster Versuch ' + new Date(n.next).toLocaleTimeString());
    if (n.mailbox) details.push('Mailbox ' + n.mailbox);
    if (n.convers) details.push('Convers ' + n.convers);
    if (n.forward) details.push('Weiterleitung vorgemerkt');
    info.append(element('small', details.join(' · ')));
    if (n.error) info.append(element('p', n.error, 'invalid'));
    const actions = element('div', '', 'row');
    function button(text, fn, disabled = false) {
      const b = element('button', text);
      b.disabled = disabled;
      b.onclick = fn;
      actions.append(b);
    }
    const rev = status.revision;
    const send = action => request({action, id: n.id, revision: rev, confirm: action === 'connect'});
    if (['connected', 'waiting', 'connecting'].includes(n.state)) {
      button(n.state === 'connected' ? 'Trennen' : 'Abbrechen', () => send('disconnect'));
    } else {
      button('Verbinden', () => {
        let prompt = n.call + ' über ' + path + ' verbinden?';
        if (!status.demo && (n.kind === 'radio' || n.kind === 'netrom')) prompt += ' LinBPQ kann unabhängig vom lokalen TNC-Modus HF aussenden.';
        if (n.retry) prompt += ' Bei Abbruch wird die Verbindung bis zum manuellen Trennen erneut versucht.';
        if (window.confirm(prompt)) return send('connect');
      }, !status.allow_connect);
      button('Bearbeiten', () => edit(n));
      button('Löschen', () => { if (window.confirm(n.call + ' über ' + path + ' löschen?')) return send('delete'); });
    }
    root.append(info, actions);
    return root;
  }

  function render(next) {
    const changed = !status || next.revision !== status.revision ||
      JSON.stringify(next.remotes) !== JSON.stringify(status.remotes);
    if (!status) el('netError').textContent = '';
    status = next;
    el('addRemote').disabled = false;
    el('netRefresh').disabled = !next.enabled;
    el('engineState').textContent = next.demo ? 'Simuliertes Netz' : !next.enabled ? 'LinBPQ deaktiviert' : next.online ?
      'LinBPQ online · ' + next.tables.local : next.error ? 'LinBPQ offline' : 'LinBPQ wird abgefragt …';
    el('engineState').classList.toggle('ready', next.online);
    el('netUpdated').textContent = next.updated ?
      (next.online ? 'Stand ' : 'Letzter Stand ') + new Date(next.updated).toLocaleString() : '';
    el('engineHint').textContent = next.demo ? 'Demo · Alle Verbindungen und Änderungen bleiben im Arbeitsspeicher. Keine Verbindung zu LinBPQ oder Funkgeräten.' : !next.enabled ?
      'Lokale Node-Verwaltung. Für Live-Daten LinBPQ über -linbpq-fbb anbinden.' :
      [next.error, next.allow_connect ?
        'LinBPQ arbeitet unabhängig von der Hardwareauswahl. Auch im Simulator sind echte Verbindungen möglich.' :
        'Nur Anzeige. Ausgehende Verbindungen erfordern -linbpq-connect.'].filter(Boolean).join(' · ');
    el('remoteCount').textContent = next.remotes.length;
    if (changed) {
      const rows = next.remotes.map(row);
      el('remotes').replaceChildren(...(rows.length ? rows : [element('p', 'Noch keine Nodes gespeichert.', 'muted')]));
      const mapped = next.remotes.filter(n => n.map);
      el('maps').hidden = !mapped.length;
      el('mapLines').textContent = mapped.map(n => '; Port ' + n.port + '\n' + n.map).join('\n');
    }
    const known = el('knownNode');
    const names = (next.tables.nodes || []).join(' ').split(/\s+/)
      .filter(name => /^(?:[A-Z0-9]{1,6}:)?[A-Z0-9]{1,6}(?:-(?:[0-9]|1[0-5]))?$/.test(name));
    el('discovery').hidden = !next.online || !names.length;
    const list = names.join(' ');
    if (known.dataset.list !== list) {
      known.dataset.list = list;
      const previous = known.value;
      known.replaceChildren(...names.map(name => new Option(name, name.split(':').pop())));
      if (previous && [...known.options].some(o => o.value === previous)) known.value = previous;
    }
    for (const key of ['nodes', 'routes', 'ports', 'links', 'users']) {
      const lines = next.tables[key] || [];
      const target = el('net' + key[0].toUpperCase() + key.slice(1));
      const text = lines.join('\n') || (next.updated ? 'Keine Einträge' : 'Keine Daten');
      if (text !== target.textContent) target.textContent = text;
    }
  }
})();
