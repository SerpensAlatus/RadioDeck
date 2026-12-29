'use strict';

const $ = id => document.getElementById(id);
const defaultWarning = $('modeWarning').textContent;
const modes = {tncRx: 'rx', tncTx: 'tx', tncStandalone: 'standalone'};
const monitored = new Set(['monitor', 'ui', 'control', 'invalid']);
let state, pendingMode, busy = false, offline = true;
for (let i = 0; i < 10; i++) $('channel').add(new Option('Kanal ' + i, i));

function selection() {
  return state.hardware_options.find(h => h.id === $('hardware').value);
}

function showSelection() {
  const h = selection();
  const same = h.id === state.hardware.id;
  $('hardwareHint').textContent = h.unavailable || h.detail;
  $('hardware').disabled = busy;
  $('applyHardware').disabled = busy || !!h.unavailable || (same && state.tnc_state !== 'stopped');
  $('applyHardware').textContent = same && state.tnc_state === 'stopped' ? 'Erneut verbinden' : 'Übernehmen';
}

function cancelConfirmation() {
  $('confirmHardware').hidden = $('confirmMode').hidden = true;
  pendingMode = null;
}

$('hardware').onchange = () => {
  cancelConfirmation();
  showSelection();
};
$('applyHardware').onclick = () => {
  cancelConfirmation();
  const h = selection();
  let warning = 'Zu ' + h.label + ' wechseln? Kanalzustände, Zähler und Verlauf dieser Sitzung werden zurückgesetzt.';
  if (state.tnc_mode === 'standalone' && state.hardware.id === 'pk232') {
    warning += ' Der freigegebene TNC kann weiterhin autonom senden.';
  }
  if (h.id === 'pk232' && h.controls) {
    warning += ' Native Initialisierung setzt XMITOK OFF und prüft HPOLL, MYCALL und MONITOR.';
  }
  $('switchWarning').textContent = warning;
  $('confirmHardware').hidden = false;
};
$('cancelHardware').onclick = () => {
  cancelConfirmation();
  $('hardware').value = state.hardware.id;
  showSelection();
};
$('confirmHardwareSwitch').onclick = () => action('hardware', selection().id, true);

function controls() {
  if (offline) {
    for (const id of [...Object.keys(modes), 'normal','emergency','connect','disconnect','sendButton','applyHardware','confirmSwitch','confirmHardwareSwitch','hardware','plate']) $(id).disabled = true;
    return;
  }
  $('channel').disabled = false;
  for (const id of ['cancelSwitch', 'confirmSwitch', 'cancelHardware', 'confirmHardwareSwitch']) $(id).disabled = busy;
  const canControl = state.hardware.controls && !wolf();
  const native = state.hardware.id === 'pk232' && canControl;
  const armed = native && state.hardware.tx_allowed && state.tnc_state === 'polling' &&
    state.tnc_mode === 'tx' && state.xmitok === 'ON';
  $('tncTx').textContent = native ? (armed ? 'ARMED' : 'ARM') : 'TX ENABLE';
  $('tncRx').textContent = native ? (['stopped','freigegeben'].includes(state.tnc_state) ? 'RX START' : 'DISARM') : 'RX ONLY';
  $('tncModes').hidden = !canControl;
  $('readonlyMode').hidden = canControl;
  $('plate').disabled = busy;
  showSelection();
  for (const [id, mode] of Object.entries(modes)) {
    $(id).disabled = busy || !canControl;
    $(id).classList.toggle('active', canControl && state.tnc_mode === mode);
  }
  if (native) {
    $('tncRx').disabled ||= state.tnc_state === 'opening';
    $('tncTx').disabled ||= !state.hardware.tx_allowed || state.tnc_state !== 'polling' ||
      state.tnc_mode !== 'rx' || state.xmitok !== 'OFF';
    $('tncStandalone').disabled ||= !armed || !!state.hardware.ax25_peer;
    $('tncTx').title = state.hardware.tx_allowed ? 'HF-Sendefreigabe bestätigen' : 'RX-Test · ARM serverseitig gesperrt';
  } else {
    $('tncTx').title = '';
  }
  for (const id of ['connect', 'disconnect', 'sendButton']) {
    $(id).disabled = busy || !canControl || state.tnc_mode !== 'tx' || (native && !armed);
  }
  if (state.hardware.id === 'simulation') {
    const linked = state.channels[+$('channel').value].connected;
    $('connect').disabled ||= linked;
    $('disconnect').disabled ||= !linked;
    $('sendButton').disabled ||= !linked;
  }
  const target = state.hardware.ax25_peer;
  $('peer').disabled = $('message').disabled = !canControl;
  $('peer').readOnly = !!target;
  if (target) {
    const ch = state.channels[+$('channel').value];
    $('connect').disabled ||= ch.state !== 'S01' || state.channels.some(c => c.connected);
    $('disconnect').disabled ||= !ch.state || ch.state === 'S01';
    $('sendButton').disabled ||= !ch.connected || ch.peer.toUpperCase() !== target;
  }
  $('normal').disabled = $('emergency').disabled = busy;
}

async function action(action, text = '', confirm = false) {
  if (!state || busy || offline) return false;
  const session = state.session;
  busy = true;
  controls();
  cancelConfirmation();
  $('dialogError').textContent = $('actionError').textContent = '';
  try {
    const response = await fetch('/api/action', {
      method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({action, text, confirm, session, channel: +$('channel').value})
    });
    if (response.status === 409 && action === 'tnc-mode' && session === state.session) {
      $('modeWarning').textContent = state.hardware.id === 'pk232'
        ? 'Profilwechsel zu HOST $03 bestätigen? Vorher XMITOK OFF und freie Kanäle prüfen.' : defaultWarning;
      pendingMode = text;
      $('confirmMode').hidden = false;
    } else if (!response.ok) {
      $('actionError').textContent = await response.text();
    }
    if (response.ok && action === 'hardware') $('configDialog').close();
    return response.ok;
  } catch {
    $('actionError').textContent = 'Backend nicht erreichbar. Ergebnis der Aktion unbekannt.';
    return false;
  } finally {
    if (action === 'hardware') $('dialogError').textContent = $('actionError').textContent;
    await refresh();
    busy = false;
    controls();
  }
}

const pad = n => String(n).padStart(2, '0');
const utc = date => date.toISOString().slice(11, 19);
let paused, cleared = 0, receivedAt, socketReady = false;
let chartSecond, lastRX = 0, lastTX = 0;

function wolf() {
  return state.hardware.id === 'digirig' || (state.hardware.id === 'simulation' && $('plate').value === 'digirig');
}

function part(tag, text, cls = '') {
  const item = document.createElement(tag);
  item.textContent = text;
  item.className = cls;
  return item;
}

for (const unit of document.querySelectorAll('.unit')) {
  for (const angle of [26, 61, 8, 39]) {
    const screw = part('i', '', 'screw');
    screw.style.setProperty('--turn', angle + 'deg');
    unit.append(screw);
  }
}

// The encoder and the terminal selector share the same channel.
for (let i = 0; i < 10; i++) {
  const tick = document.createElement('i');
  tick.style.setProperty('--angle', (i * 30 - 135) + 'deg');
  tick.append(part('b', i));
  $('ticks').append(tick);
}
function channelChanged() {
  const ch = +$('channel').value;
  $('displayChannel').textContent = pad(ch);
  $('dial').setAttribute('aria-valuenow', ch);
  $('dial').style.setProperty('--rotation', (ch * 30 - 135) + 'deg');
  [...$('ticks').children].forEach((tick, i) => tick.classList.toggle('selected', ch === i));
  if (state) { controls(); terminal(); }
}

function tune(value) {
  $('channel').value = String(Math.max(0, Math.min(9, value)));
  channelChanged();
}
function pointDial(e) {
  const rect = $('dial').getBoundingClientRect();
  const x = e.clientX - rect.x - rect.width / 2;
  const y = e.clientY - rect.y - rect.height / 2;
  if (Math.hypot(x, y) < 8) return;
  const angle = Math.atan2(x, -y) * 180 / Math.PI;
  tune(Math.round((angle + 135) / 30));
}
$('dial').onpointerdown = e => {
  $('dial').setPointerCapture(e.pointerId);
  pointDial(e);
};
$('dial').onpointermove = e => {
  if ($('dial').hasPointerCapture(e.pointerId)) pointDial(e);
};
$('dial').onkeydown = e => {
  const ch = +$('channel').value;
  const keys = {ArrowUp: ch + 1, ArrowRight: ch + 1, ArrowDown: ch - 1, ArrowLeft: ch - 1, Home: 0, End: 9};
  if (Object.hasOwn(keys, e.key)) {
    e.preventDefault();
    tune(keys[e.key]);
  }
};
$('dial').addEventListener('wheel', e => {
  e.preventDefault();
  tune(+$('channel').value - Math.sign(e.deltaY));
}, {passive:false});

function appendFrame(span, text) {
  const fields = /^(KISS [0-9]+ · )?([A-Z0-9-]+)>([^\s]+) (\[[^\]]+\] ?)?(.*)$/s.exec(text);
  if (!fields) {
    span.textContent = text;
    return;
  }
  span.append(fields[1] || '', part('em', fields[2]), ' > ', part('span', fields[3], 'address'), '  ',
    part('span', fields[4] || '', 'packetInfo'), fields[5]);
}

// Keep following the newest packet across phone rotation and tab changes,
// unless the operator scrolled back to inspect an earlier frame.
const resizeLogs = new ResizeObserver(entries => {
  for (const {target} of entries) {
    if (target.dataset.follow !== 'false') target.scrollTop = target.scrollHeight;
  }
});
for (const log of [$('monitor'), $('terminal')]) {
  log.onscroll = () => {
    if (log.clientHeight) log.dataset.follow = log.scrollTop + log.clientHeight >= log.scrollHeight - 8;
  };
  resizeLogs.observe(log);
}

function logLines(target, events) {
  const atEnd = target.dataset.follow !== 'false';
  const last = events.at(-1);
  const marker = [events.length, last?.time, last?.text, $('channel').value, $('filter').value].join('/');
  if (target.dataset.marker === marker) return;
  target.dataset.marker = marker;
  const lines = events.map(e => {
    const line = part('div', '', e.kind);
    const value = part('span', '');
    if (monitored.has(e.kind)) appendFrame(value, e.text);
    else value.textContent = e.text;
    const type = e.kind === 'monitor' ? 'MON' : e.kind === 'invalid' ? 'FEHLER' : e.kind.toUpperCase();
    line.append(part('time', utc(new Date(e.time))), part('b', type), value);
    return line;
  });
  const empty = target.id === 'monitor' ? 'Warte auf passende Frames …' : 'Keine Meldungen auf diesem Kanal.';
  target.replaceChildren(...(lines.length ? lines : [part('div', empty, 'empty')]));
  if (atEnd) target.scrollTop = target.scrollHeight;
}

function terminal() {
  if (!state) return;
  const channel = +$('channel').value;
  const ch = state.channels[channel];
  const direction = ch.direction === 'inbound' ? 'eingehend' : ch.direction === 'outbound' ? 'ausgehend' : '';
  const active = state.channels.find(c => c.connected && (c.id !== channel || $('terminalView').hidden));
  $('otherChannel').hidden = !active || !state.hardware.ax25_peer || offline;
  if (!$('otherChannel').hidden) {
    $('otherChannel').textContent = 'Kanal ' + active.id + ' · ' + active.peer + ' öffnen';
    $('otherChannel').onclick = () => { tune(active.id); viewTerminal(true); };
  }
  $('link').textContent = offline ? 'Unbekannt' : state.hardware.id === 'simulation'
    ? (ch.connected ? 'Simuliert · ' + ch.peer : 'Getrennt')
    : (ch.state && ch.state !== 'unbekannt' ? [ch.state, ch.connected ? 'Verbunden' : ch.state === 'S01' ? 'Getrennt' : 'Übergang',
      direction, ch.peer, 'offen ' + ch.outstanding].filter(Boolean).join(' · ') : 'Unbekannt');
  if (!$('terminalView').hidden) {
    logLines($('terminal'), state.events.filter(e =>
      (e.channel === channel || ['system','offline','error','tnc_mode'].includes(e.kind)) && !monitored.has(e.kind)));
    $('monitorStatus').textContent = 'CH ' + pad(channel) + ' · ' + $('link').textContent;
    $('monitorStatus').classList.toggle('hold', offline);
    $('lastPacket').textContent = '';
    return;
  }
  const filter = $('filter').value;
  const frames = (paused || state.events).filter(e =>
    monitored.has(e.kind) && Date.parse(e.time) > cleared && (filter === 'all' || filter === e.kind));
  logLines($('monitor'), frames);
  $('monitorStatus').textContent = (paused ? 'Pausiert' : offline ? 'Offline' : 'Live') + ' · ' + frames.length + ' Frames';
  $('monitorStatus').classList.toggle('hold', !!paused || offline);
  $('lastPacket').textContent = frames.length ? 'Letzter Frame ' + utc(new Date(frames.at(-1).time)) + ' UTC' : '';
}

function setPaused(snapshot) {
  paused = snapshot;
  const label = paused ? 'Monitor fortsetzen' : 'Monitor anhalten';
  $('pause').title = label;
  $('pause').setAttribute('aria-label', label);
  $('pause').setAttribute('aria-pressed', !!paused);
  $('pause').classList.toggle('active', !!paused);
  $('pause').querySelector('use').setAttribute('href', paused ? '#playIcon' : '#pauseIcon');
  terminal();
}

function viewTerminal(on) {
  $('monitor').hidden = on;
  $('terminalView').hidden = !on;
  for (const id of ['pause', 'clear', 'filter']) $(id).hidden = on;
  for (const [tab, active] of [['terminalTab', on], ['monitorTab', !on]]) {
    $(tab).classList.toggle('active', active);
    $(tab).setAttribute('aria-pressed', active);
  }
  terminal();
  $('follow').click();
}
$('monitorTab').onclick = () => viewTerminal(false);
$('terminalTab').onclick = () => viewTerminal(true);
$('filter').onchange = terminal;
$('pause').onclick = () => setPaused(paused ? null : state?.events);
$('clear').onclick = () => {
  cleared = Date.parse((paused || state?.events)?.at(-1)?.time) || 0;
  terminal();
};
$('follow').onclick = () => {
  const target = $('monitor').hidden ? $('terminal') : $('monitor');
  target.dataset.follow = 'true';
  target.scrollTop = target.scrollHeight;
};
$('maximize').onclick = () => {
  const large = $('monitorUnit').classList.toggle('large');
  $('maximize').setAttribute('aria-pressed', large);
  $('maximize').title = large ? 'Ansicht verkleinern' : 'Ansicht vergrößern';
  $('maximize').setAttribute('aria-label', $('maximize').title);
  $('follow').click();
};
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && $('monitorUnit').classList.contains('large')) $('maximize').click();
});

function lamp(id, active, title) {
  $(id).classList.toggle('on', !!active && !offline);
  $(id).title = title;
  $(id).setAttribute('aria-label', title + (offline ? ' · offline' : active ? ' · an' : ' · aus'));
}

function display() {
  const sim = state.hardware.id === 'simulation';
  const dw = wolf();
  const ready = sim || ['polling','push','connected'].includes(state.tnc_state);
  const links = state.channels.filter(ch => ch.connected).length;
  $('tnc').classList.toggle('wolf', dw);
  $('maker').textContent = dw ? 'DigiRig' : 'AEA';
  $('model').replaceChildren(dw ? 'Dire ' : 'PK-232', part('em', dw ? 'Wolf' : 'MBX'));
  $('modelSub').textContent = dw ? 'Software TNC · KISS/TCP' : 'Multimode Data Controller';
  $('hostLamp').textContent = dw ? 'KISS' : 'HOST';
  $('displayCall').textContent = state.mycall || '—';
  $('displayCall').classList.toggle('long', state.mycall.length > 7);
  $('displayMode').textContent = dw ? 'KISS' : 'AX.25';
  $('linkTotal').textContent = !state.hardware.controls || !ready ? '—' : links;
  $('rxTotal').textContent = state.rx.toLocaleString('de-DE');
  $('txTotal').textContent = state.tx.toLocaleString('de-DE');
  lamp('powerLamp', ready, 'Treiber bereit');
  lamp('hostLamp', ready && state.tnc_mode !== 'standalone', dw ? 'KISS verbunden' : 'Host-Sitzung aktiv');
  lamp('linkLamp', links && ready, 'Gemeldete AX.25-Verbindung');
  lamp('queueLamp', ready && state.channels.some(ch => ch.outstanding > 0), 'Ausstehende Pakete');
  lamp('modeLamp', ready && (dw || !state.hardware.controls || state.tnc_mode === 'rx'), 'Nur Empfang in RadioDeck');
  lamp('errorLamp', state.init_error || state.tnc_state === 'stopped', 'Backendfehler');
}

function tick() {
  $('utc').textContent = utc(new Date());
  if (!state || offline) return;
  const elapsed = performance.now() - receivedAt;
  const now = Date.parse(state.now) + elapsed;
  const up = Math.max(0, Math.floor((now - Date.parse(state.started)) / 1000));
  $('uptime').textContent = [Math.floor(up / 3600), Math.floor(up / 60) % 60, up % 60].map(pad).join(':');
  lamp('rxLamp', performance.now() < lastRX, 'Empfangene Frames');
  lamp('txLamp', performance.now() < lastTX, 'TX-Daten im Backend, kein HF-Nachweis');
  const sec = Math.floor(now / 1000);
  if (chartSecond === sec) return;
  chartSecond = sec;
  const samples = Array.from({length:60}, (_, i) => {
    const time = sec - 59 + i;
    const sample = state.activity[time % 60];
    return sample.second === time ? sample : {rx:0, tx:0};
  });
  const count = samples.reduce((sum, p) => sum + p.rx + p.tx, 0);
  $('rate').textContent = count + ' / min';
  const maximum = Math.max(4, ...samples.flatMap(p => [p.rx, p.tx]));
  const path = key => samples.map((p, i) => (i ? 'L' : 'M') + (10*i) + ' ' + (62 - p[key]*58/maximum)).join(' ');
  const rx = path('rx');
  $('rxPath').setAttribute('d', rx);
  $('area').setAttribute('d', rx + ' L590 64 H0 Z');
  $('txPath').setAttribute('d', samples.some(p => p.tx) ? path('tx') : '');
  $('chart').setAttribute('aria-label', count + ' Frames in 60 Sekunden, Skala bis ' + maximum + ' Frames pro Sekunde');
}

function render(next) {
  const h = next.hardware;
  const changed = state?.session !== next.session;
  if (changed) {
    cancelConfirmation();
    $('hardware').replaceChildren(...next.hardware_options.map(item =>
      new Option(item.label + (item.unavailable ? ' · nicht verfügbar' : ''), item.id)));
    $('hardware').value = h.id;
    $('peer').value = h.ax25_peer || '';
    $('message').value = '';
    $('channel').value = '0';
    $('plate').value = h.id === 'digirig' ? 'digirig' : 'pk232';
    cleared = lastRX = lastTX = 0;
    $('monitor').dataset.follow = $('terminal').dataset.follow = 'true';
    setPaused(null);
  }
  receivedAt = performance.now();
  if (!changed && next.rx > state.rx) lastRX = receivedAt + 650;
  if (!changed && next.tx > state.tx) lastTX = receivedAt + 650;
  offline = false;
  state = next;
  chartSecond = null;
  if (changed) channelChanged();
  updatePanel();
  tick();
  terminal();
}

function updatePanel() {
  const h = state.hardware;
  const sim = h.id === 'simulation';
  controls();
  display();
  $('version').textContent = 'RadioDeck v' + state.version;
  $('preview').hidden = !sim;
  $('hardwareButton').hidden = sim;
  $('activeHardware').textContent = h.label + (sim ? '' : ' · ' + (state.tnc_state || 'offline'));
  $('driverName').textContent = state.driver;
  $('audio').textContent = h.audio;
  $('ptt').textContent = h.ptt;
  $('mycall').textContent = state.mycall || 'unbekannt';
  $('xmitok').textContent = sim ? 'Simulation' : state.xmitok;
  $('driverLed').textContent = sim ? 'Simulation' : 'TNC ' + (state.tnc_state || 'offline');
  $('driverLed').classList.remove('lost');
  $('driverLed').classList.toggle('ready', !sim && ['polling', 'push', 'connected'].includes(state.tnc_state));
  $('initError').textContent = state.init_error ? h.label + ' · ' + state.init_error : '';
  $('standaloneHelp').hidden = !h.controls || sim || !!h.ax25_peer;
  for (const ch of state.channels) {
    const option = $('channel').options[ch.id];
    const label = 'Kanal ' + ch.id + (h.ax25_peer && ch.connected ? ' · ' + ch.peer : '');
    if (option.textContent !== label) option.textContent = label;
  }
  $('tncConfirmed').textContent = !h.controls ? 'Nur Empfang · keine Sendesteuerung'
    : sim ? (state.demo ? 'Demo · keine HF' : 'Simulation') + (wolf() ? ' · KISS-Vorschau' : ' · ' + state.tnc_mode.toUpperCase())
    : state.tnc_mode === 'standalone' ? 'Schnittstelle freigegeben · TNC nicht überwacht'
    : (state.tnc_mode === 'tx' ? 'ARMED' : state.tnc_mode === 'rx' ? 'DISARMED' : 'Status unbekannt') + ' · XMITOK ' + state.xmitok + (h.tx_allowed ? '' : ' · ARM gesperrt');
  $('tncConfig').textContent = h.id === 'pk232' && h.controls
    ? h.detail + ' · ' + (state.monitor_settings || 'Hostprofil noch nicht bestätigt')
    : h.id === 'pk232'
    ? h.detail + ' · Firmware ' + (state.firmware || 'unbekannt') + ' · ' +
      (state.monitor_settings || 'Monitorparameter nicht verfügbar')
    : h.detail;
  $('message').placeholder = h.ax25_peer ? 'Chatzeile · maximal 255 Byte' : sim ? 'Nachricht im simulierten Kanal' : 'Nachricht';
  $('driverHelp').textContent = sim && wolf() ? 'Virtuelle Dire-Wolf-Frontplatte · nur Empfang. Das Terminal lässt sich mit der PK-232MBX-Frontplatte testen.'
    : !h.controls ? 'Nur Empfang · ' + h.detail
    : h.ax25_peer ? $('tncConfirmed').textContent + ' · ' + (state.monitor_settings || 'Hostprofil ungeprüft')
    : !sim ? $('tncConfirmed').textContent
    : state.tnc_mode === 'tx' ? h.detail
    : 'Zum Verbinden und Senden ist TX ENABLE erforderlich.';
  const emergency = state.mode === 'emergency';
  document.body.classList.toggle('emergency', emergency);
  $('normal').classList.toggle('active', !emergency);
  $('emergency').classList.toggle('active', emergency);
}

$('settings').onclick = $('hardwareButton').onclick = () => {
  if (state) $('configDialog').showModal();
};
$('configDialog').onclose = cancelConfirmation;
$('closeDialog').onclick = () => $('configDialog').close();
$('plate').onchange = () => { if (state && !offline) { cancelConfirmation(); updatePanel(); } };
// Discard HTTP snapshots that were overtaken by a newer request or live update.
let revision = 0;
async function refresh() {
  const request = ++revision;
  try {
    const response = await fetch('/api/status', {cache: 'no-store', signal: AbortSignal.timeout(8000)});
    if (!response.ok) throw new Error();
    const snapshot = await response.json();
    if (request === revision) render(snapshot);
  } catch {
    if (request !== revision) return;
    offline = true;
    cancelConfirmation();
    controls();
    $('tncConfirmed').textContent = $('driverHelp').textContent = 'Offline · XMITOK unbekannt';
    $('xmitok').textContent = 'unbekannt';
    if (state?.hardware.id === 'pk232') {
      $('tncTx').textContent = 'ARM';
      for (const id of Object.keys(modes)) $(id).classList.remove('active');
    }
    $('driverLed').textContent = 'Offline';
    $('driverLed').classList.add('lost');
    $('connection').textContent = 'Backend offline';
    $('connection').classList.add('lost');
    for (const led of document.querySelectorAll('.lamps span')) lamp(led.id, false, led.title);
    terminal();
    $('driverLed').classList.remove('ready');
  }
}

for (const [id, mode] of Object.entries(modes)) $(id).onclick = () => {
  if (state.hardware.id !== 'pk232') return action('tnc-mode', mode);
  if (mode === 'rx') {
    return state.tnc_state === 'polling' ? action('disarm') : action('tnc-mode', 'rx');
  }
  cancelConfirmation();
  pendingMode = mode === 'tx' ? 'arm' : mode;
  $('modeWarning').textContent = mode === 'tx'
    ? state.hardware.ax25_peer
      ? 'ARM für ' + state.mycall + ' mit ' + state.hardware.ax25_peer + '? Der TNC kann sofort auf Funkanfragen antworten. Nur unter Aufsicht freigeben.'
      : 'ARM für ' + state.mycall + ' bestätigen? XMITOK ON kann sofort autonome HF-Aussendungen auslösen.'
    : 'Standalone bestätigen? XMITOK bleibt ON und der TNC kann ohne Überwachung senden.';
  $('confirmMode').hidden = false;
};
$('confirmSwitch').onclick = () => pendingMode === 'arm' ? action('arm', '', true) : action('tnc-mode', pendingMode, true);
$('cancelSwitch').onclick = cancelConfirmation;
$('normal').onclick = () => action('mode', 'normal');
$('emergency').onclick = () => action('mode', 'emergency');
$('connect').onclick = () => action('connect', $('peer').value);
$('disconnect').onclick = () => action('disconnect');
$('channel').onchange = channelChanged;
$('send').onsubmit = async e => {
  e.preventDefault();
  const message = $('message').value;
  if (await action('send', message) && $('message').value === message) $('message').value = '';
};

function subscribe() {
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/events');
  ws.onopen = () => {
    socketReady = true;
    $('connection').textContent = 'WebSocket verbunden';
    $('connection').classList.remove('lost');
  };
  ws.onmessage = event => {
    revision++;
    render(JSON.parse(event.data));
  };
  ws.onclose = () => {
    socketReady = false;
    $('connection').textContent = 'WebSocket getrennt';
    $('connection').classList.add('lost');
    refresh();
    setTimeout(subscribe, 2000);
  };
}
controls();
refresh();
subscribe();

setInterval(tick, 200);
setInterval(() => {
  if (!socketReady || performance.now() - receivedAt > 12000) refresh();
}, 10000);
