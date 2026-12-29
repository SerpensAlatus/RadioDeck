// Run with node --test webui/terminal.test.cjs. No browser, sockets or hardware.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function element() {
  const classes = new Set();
  return {
    children: [], options: [], dataset: {}, hidden: false,
    style: {setProperty() {}}, addEventListener() {}, setAttribute() {},
    add(o) { this.options.push(o); },
    append(...items) { this.children.push(...items); },
    replaceChildren(...items) { this.children = items; },
    querySelector: element,
    click() { if (!this.disabled) return this.onclick?.(); },
    classList: {
      add(key) { classes.add(key); },
      remove(key) { classes.delete(key); },
      toggle(key, on) { if (on) classes.add(key); else classes.delete(key); },
      contains(key) { return classes.has(key); }
    }
  };
}

test('direct terminal waits for ARM, selects the incoming channel and checks the peer', async () => {
  const elements = {};
  const $ = id => elements[id] ||= element();
  const hardware = {id:'pk232', controls:true, tx_allowed:true, ax25_peer:'TEST-7'};
  const state = {
    hardware, hardware_options:[hardware], session:'abc', mycall:'TEST',
    now:new Date().toISOString(), started:new Date().toISOString(),
    tnc_mode:'rx', tnc_state:'polling', xmitok:'OFF', rx:0, tx:0, events:[],
    channels:Array.from({length:10}, (_,id) => ({id, peer:'', state:'S01', outstanding:0})),
    activity:Array.from({length:60}, () => ({}))
  };
  const requests = [];
  const ctx = vm.createContext({
    document:{getElementById:$, body:element(), createElement:element, querySelectorAll:() => [], addEventListener() {}},
    setInterval() {}, performance, AbortSignal, location:{protocol:'http:', host:'localhost'},
    WebSocket:class {}, Option:class {}, ResizeObserver:class {observe() {}},
    async fetch(url, args) {
      if (url === '/api/action') requests.push(JSON.parse(args.body));
      return {ok:true, status:204, json:async () => structuredClone(state)};
    }
  });
  $('terminalView').hidden = true;
  $('filter').value = 'all';
  vm.runInContext(fs.readFileSync(__dirname + '/app.js','utf8'), ctx);
  const refresh = () => vm.runInContext('refresh()',ctx);
  await refresh();
  assert.equal($('peer').value,'TEST-7');
  assert($('peer').readOnly && $('connect').disabled && $('sendButton').disabled);
  $('tncTx').click();
  assert.equal(requests.length,0);
  assert(!$('confirmMode').hidden);
  state.tnc_mode = 'tx';
  state.xmitok = 'ON';
  await $('confirmSwitch').click();
  assert.equal(requests[0].action,'arm');
  assert(requests[0].confirm && $('tncStandalone').disabled && !$('connect').disabled);
  const ch = state.channels[3];
  Object.assign(ch,{direction:'inbound', connected:true, state:'S05', peer:'TEST-7'});
  state.events.push({time:state.now, text:'Hallo', kind:'rx', channel:3},
    {time:state.now, text:'TNC hat Daten angenommen',kind:'accepted',channel:3});
  hardware.capabilities = {packet_monitor:true, connected_ax25:true, file_transfer:true};
  state.hardware.capabilities = hardware.capabilities;
  await refresh();
  assert(!$('otherChannel').hidden && $('connect').disabled);
  $('otherChannel').click();
  assert.equal($('channel').value,'3');
  assert(!$('terminalView').hidden && $('monitorStatus').textContent.includes('eingehend'));
  assert(!$('sendButton').disabled && !$('disconnect').disabled);
  assert.equal($('terminal').children.length,1);
  assert(!$('bbsUpload').disabled);
  assert($('batteryField').hidden && $('gpsField').hidden);
  $('message').value = 'Antwort';
  await $('send').onsubmit({preventDefault() {}});
  assert.equal(requests[1].channel,3);
  assert.equal(requests[1].action,'send');
  assert.equal(requests[1].text,'Antwort');
  ch.peer = 'OTHER-1';
  await refresh();
  assert($('sendButton').disabled);
  state.hardware.capabilities.mailbox=true;
  await refresh();
  vm.runInContext('mailboxAlerts={mail:2,files:1};renderCallDisplay()',ctx);
  assert.equal($('callLabel').textContent,'YOU HAVE');
  assert.equal($('displayCall').textContent,'MAIL 2');
  vm.runInContext('callAlertUntil=0;renderCallDisplay()',ctx);
  assert.equal($('displayCall').textContent,'FILE 1');
  vm.runInContext('callAlertUntil=0;renderCallDisplay()',ctx);
  assert.equal($('displayCall').textContent,'TEST');
  await $('tncRx').click();
  assert.equal(requests[2].action,'disarm');
});
