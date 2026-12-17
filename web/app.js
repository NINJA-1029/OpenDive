'use strict';

const $ = id => document.getElementById(id);
const target = $('window');
const goal = $('prompt');
const settings = $('preferences');
const art = {
  chip: 'M6 5h12a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6z M9 9h6v6H9z M9 2v3m6-3v3m7 4h-3m3 6h-3M9 22v-3m6 3v-3M2 9h3m-3 6h3',
  command: 'M4 4h16a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5z M7 9l3 3-3 3m6 0h4',
  history: 'M3 4v6h6 M3 10a9 9 0 1 1 1 7 M12 7v5l3 2',
  tune: 'M3 7h3m5 0h10M3 17h10m5 0h3 M6 7a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M13 17a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0',
  window: 'M4 4h16a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5z M3 9h18',
  refresh: 'M20 3v6h-6 M20 9a8.5 8.5 0 0 0-16 1 M4 21v-6h6 M4 15a8.5 8.5 0 0 0 16-1',
  mic: 'M9 5a3 3 0 1 1 6 0v6a3 3 0 0 1-6 0z M5 10v1a7 7 0 0 0 14 0v-1 M12 18v4',
  arrow: 'M4 12h16m-7-7 7 7-7 7',
  eye: 'M2 12Q12-3 22 12 12 27 2 12Z M9 12a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
  pointer: 'M4 3l16 7-7 2 5 6-2 2-6-6-2 7z',
  mouse: 'M5 9a7 7 0 1 1 14 0v6a7 7 0 1 1-14 0z M12 6v4',
  layers: 'M2 8l10-5 10 5-10 5z M2 12l10 5 10-5 M2 16l10 5 10-5',
  x: 'M6 6l12 12M6 18 18 6',
  trash: 'M3 6h18M9 6V3h6v3 M6 6l1 15h10l1-15M10 10v7m4-7v7',
  stop: 'M5 5h14v14H5z'
};

function svg(tag, attributes) {
  const node = document.createElementNS('http://www.w3.org/2000/svg',tag);
  for (const [name, value] of Object.entries(attributes)) node.setAttribute(name,value);
  return node;
}

for (const host of document.querySelectorAll('[data-icon]')) {
  const name = host.dataset.icon;
  const icon = svg('svg', {viewBox:'0 0 24 24',fill:name === 'stop' ? 'currentColor' : 'none',
    stroke:'currentColor','stroke-width':'1.8','stroke-linecap':'round',
    'stroke-linejoin':'round','aria-hidden':'true'});
  icon.append(svg('path', {d:art[name]}));
  host.prepend(icon);
}

// Draw one tiny ribbon for the header. No animated canvas or idle render loop.
for (let i=0; i<29; i++) {
  const t=i/28;
  const d='M0 56 C90 '+(8+104*t)+' 110 '+(126-137*t)+' 175 '+(49+14*t)+
    ' S246 '+(-15+144*t)+' 292 '+(60-10*t)+' S355 '+(84-80*t)+' 390 55';
  $('wave').append(svg('path',{d,fill:'none',stroke:'url(#ink)','stroke-width':1.1,opacity:0.59}));
}

const token = location.hash.slice(1) || sessionStorage.getItem('session') || '';
sessionStorage.setItem('session',token);
history.replaceState(null,'',location.pathname);

async function api(route, body={}, timeout=90000) {
  let response;
  try {
    response = await fetch('/api/'+route, {
      method:'POST', cache:'no-store', credentials:'omit', redirect:'error',
      headers:{'Content-Type':'application/json','X-OpenDive':token},
      body:JSON.stringify(body), signal:AbortSignal.timeout(timeout)
    });
  } catch {
    throw new Error('Cannot reach OpenDive. Reopen the app if the problem persists.');
  }
  const data = await response.json();
  if (!response.ok || data.error) throw new Error(data.error || 'Request failed.');
  return data;
}

let provider = {vendor:'offline', model:'', endpoint:'', key:''};
let speak = false;
let pending = null;
let busy = false;
let listening = false;
let generation = 0;
let offline = false;
const models = {
  offline:'', local:'gemma3:4b', openai:'gpt-5.4-mini',
  anthropic:'claude-sonnet-5-5', gemini:'gemini-3.6-flash', openrouter:'openai/gpt-5.4-mini'
};
const names = {offline:'Offline', local:'Local', openai:'OpenAI', anthropic:'Anthropic',
  gemini:'Gemini', openrouter:'OpenRouter'};
const mode = () => $('work').elements.mode.value;
const labelForMode = {preview:'Preview', guide:'Guide me', drive:'Review step', background:'Review step'};

function status(text, state='ready') {
  $('status').textContent = text;
  document.body.dataset.state = state;
}
function ready() {
  status(provider.vendor === 'offline' ? 'Ready · Offline commands' : 'Ready · '+names[provider.vendor]);
}
function buttonText(id,text) {
  $(id).lastChild.textContent = text;
}
function updateControls() {
  const locked = busy || !!pending || offline;
  for (const el of $('work').elements) el.disabled = locked;
  $('submit').disabled = locked || listening;
  $('settings').disabled = locked;
  $('activity').disabled = locked;
  $('mic').setAttribute('aria-pressed', String(listening));
  buttonText('mic',listening ? 'Stop listening' : 'Dictate');
  $('micHint').textContent = listening ? 'Listening…' : 'Ctrl + Alt + Space';
  $('submitText').textContent = busy ? 'Working…' : labelForMode[mode()];
}
function page(activity=false) {
  $('log').hidden = !activity;
  $('home').hidden = activity;
  $(activity ? 'activity':'console').setAttribute('aria-current','page');
  $(activity ? 'console':'activity').removeAttribute('aria-current');
}
$('console').onclick = () => page();
$('activity').onclick = () => page(true);
$('clear').onclick = () => $('entries').replaceChildren();

function remember(text) {
  const item = document.createElement('li');
  const stamp = document.createElement('small');
  const result = document.createElement('p');
  const title = document.createElement('strong');
  stamp.textContent = new Date().toLocaleTimeString()+'  ·  '+mode();
  title.textContent = goal.value;
  result.textContent = text;
  item.append(stamp,title,result);
  const log = $('entries');
  log.prepend(item);
  if (log.children.length > 60) log.lastChild.remove();
}

function resetCard() {
  $('review').hidden = true;
  $('inspection').hidden = true;
  $('capture').width = $('capture').height = 1;
  $('viewport').classList.remove('full');
  $('decisions').replaceChildren();
  $('scope').textContent = $('step').textContent = $('prose').textContent = '';
}
function reveal(phase,title,scope,detail) {
  resetCard();
  page();
  const card = $('review');
  card.hidden = false;
  card.dataset.phase = phase;
  $('step').textContent = title;
  $('scope').textContent = scope;
  $('prose').textContent = detail;
  card.focus({preventScroll:true});
  card.scrollIntoView({block:'start'});
}
function fault(error) {
  status('Needs attention','error');
  reveal('error','Couldn’t complete the request','',error.message);
}

async function refresh() {
  const previous = target.value;
  $('refresh').disabled = true;
  try {
    const {windows} = await api('windows');
    if (busy || pending) return;
    target.replaceChildren(new Option('Choose a window',''));
    for (const win of windows || []) {
      target.add(new Option(win.title+' · '+win.app,win.id));
    }
    if (previous) target.value = previous;
    if (target.selectedIndex < 0) target.selectedIndex = 0;
  } catch (error) { fault(error); }
  finally { $('refresh').disabled = busy || !!pending || offline; }
}
$('refresh').onclick = refresh;
$('work').onchange = () => {if (!pending && !busy) { resetCard(); updateControls(); }};
$('work').oninput = () => {if (!pending && !busy) resetCard();};
$('examples').onclick = e => {
  if (e.target.tagName === 'BUTTON') {
    resetCard();
    goal.value = e.target.textContent;
    goal.focus();
  }
};
goal.onkeydown = e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    if (!$('submit').disabled) $('work').requestSubmit();
  }
};

function configureVendor() {
  const vendor = $('vendor').value;
  const local = vendor === 'local';
  const remote = vendor !== 'offline';
  const current = vendor === provider.vendor;
  $('online').hidden = !remote;
  $('offlineHint').hidden = remote;
  $('model').required = remote;
  $('server').hidden = !local;
  $('endpoint').required = local;
  $('keyLabel').textContent = local ? 'API key (optional)' : 'API key';
  $('secret').required = remote && !local;
  $('model').value = current ? provider.model : models[vendor];
  $('secret').value = current ? provider.key : '';
  $('endpoint').value = local ? (provider.endpoint || 'http://127.0.0.1:11434/v1') : '';
}
$('vendor').onchange = configureVendor;
$('settings').onclick = () => {
  $('vendor').value = provider.vendor;
  $('speak').checked = speak;
  configureVendor();
  settings.showModal();
};
$('cancel').onclick = () => settings.close();
settings.onclose = () => { $('secret').value = ''; };
$('prefs').onsubmit = e => {
  e.preventDefault();
  provider = {vendor:$('vendor').value, model:$('model').value.trim(),
    endpoint:$('endpoint').value.trim(), key:$('secret').value.trim()};
  speak = $('speak').checked;
  buttonText('engine',names[provider.vendor]);
  settings.close();
  resetCard();
  ready();
};

function choice(text, handler, primary=false) {
  const button = document.createElement('button');
  button.textContent = text;
  button.onclick = handler;
  if (primary) button.className = 'primary';
  $('decisions').append(button);
}

// Render only the local review copy. The server retains the exact original image.
async function inspectImage(source,point,version) {
  if (!source?.startsWith('data:image/jpeg;base64,')) throw new Error('Screenshot unavailable.');
  const frame = new Image();
  frame.src = source;
  await frame.decode();
  if (version !== generation) return;
  const canvas = $('capture');
  const w = canvas.width = frame.naturalWidth;
  const h = canvas.height = frame.naturalHeight;
  const ctx = canvas.getContext('2d');
  ctx.drawImage(frame,0,0);
  let x = w/2;
  let y = h/2;
  if (point) {
    if (![point.x,point.y].every(n => Number.isInteger(n) && n >= 0 && n <= 1000)) {
      throw new Error('Target point outside the screenshot.');
    }
    x = (w-1)*point.x/1000;
    y = (h-1)*point.y/1000;
    const radius = Math.max(12, Math.max(w,h)/55);
    ctx.save();
    ctx.translate(x,y);
    ctx.scale(radius/20,radius/20);
    for (const [width,color] of [[9,'#18223c'],[7,'white'],[4,'#ee1456']]) {
      ctx.lineWidth = width;
      ctx.strokeStyle = color;
      ctx.beginPath();
      ctx.arc(0,0,20,0,2*Math.PI);
      ctx.stroke();
      ctx.beginPath();
      for (let i=0;i<4;i++) {
        ctx.moveTo(0,13);
        ctx.lineTo(0,29);
        ctx.rotate(Math.PI/2);
      }
      ctx.stroke();
    }
    ctx.restore();
  }
  const viewport = $('viewport');
  const zoom = $('zoom');
  const toggle = full => {
    viewport.classList.toggle('full',full);
    zoom.textContent = full ? 'Fit image' : 'Actual size';
    zoom.setAttribute('aria-pressed',String(full));
    if (full) viewport.scrollTo(x-viewport.clientWidth/2,y-viewport.clientHeight/2);
  };
  canvas.onclick = zoom.onclick = () => toggle(!viewport.classList.contains('full'));
  $('imageSize').textContent = w+' × '+h+(point ? '  ·  Ring marks the target' : '');
  $('inspection').hidden = false;
  toggle(false);
}

async function display(data,version) {
  const {phase, label, detail, image, round, ticket} = data;
  const context = [target.value ? target.selectedOptions[0].text : '',mode(),round ? 'Step '+round : ''].filter(Boolean).join(' · ');
  const result = [label, detail].filter(Boolean).join('\n');
  if (phase === 'done') {
    reveal(phase,mode() === 'preview' ? 'Preview' : 'Result',context,result);
    if (image) await inspectImage(image,data.point,version);
    if (version !== generation) return;
    remember(result);
    ready();
    if (speak && result) api('speak',{text:result.slice(0,900)}).catch(error => status(error.message,'error'));
    return;
  }
  if (!ticket || !['approve','share'].includes(phase)) throw new Error('Invalid review response.');
  const share = phase === 'share';

  status(share ? 'Review before sharing' : 'Waiting for approval','busy');
  reveal(phase,share ? 'Share this window?' : 'Approve this step?',context,result);
  if (share || image || data.point) await inspectImage(image,data.point,version);
  if (version !== generation) return;
  pending = {ticket,phase};
  choice('Cancel',stop);
  choice(share ? 'Send to '+names[provider.vendor] : 'Run step',() => run(true),true);
  $('review').scrollIntoView({block:'start'});
}

async function run(advance=false) {
  if (busy || offline || listening || advance !== !!pending) return;
  const version = ++generation;
  const state = pending;
  const payload = advance ? {ticket:state.ticket} : {id:target.value,mode:mode(),goal:goal.value.trim(),provider};
  pending = null;
  busy = true;
  updateControls();
  resetCard();
  status(state?.phase === 'share' ? 'Waiting for model…' : state ? 'Running step…' : 'Preparing command…','busy');
  try {
    const data = await api(advance ? 'advance' : 'start',payload);
    if (generation === version) await display(data,version);
  } catch (error) {
    if (generation === version) fault(error);
  } finally {
    if (generation === version) {
      busy = false;
      updateControls();
    }
  }
}
$('work').onsubmit = e => {e.preventDefault(); run();};

function cancelLocal() {
  generation++;
  pending = null;
  listening = busy = false;
  resetCard();
  updateControls();
  status('Stopped');
}
async function stop() {
  cancelLocal();
  const version = generation;
  busy = true;
  updateControls();
  try { await api('stop',{},5000); }
  catch (error) { if (generation === version) fault(error); }
  finally { if (generation === version) {busy = false; updateControls();} }
}
$('stop').onclick = stop;
$('dismiss').onclick = () => { if (pending || busy) stop(); else { resetCard(); ready(); goal.focus(); } };
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && !settings.open && !e.repeat) stop();
});
$('mic').onclick = async () => {
  $('mic').disabled = true;
  try { await api('voice'); }
  catch (error) { fault(error); }
  finally { $('mic').disabled = busy || !!pending || offline; }
};

let failures = 0;
async function poll() {
  try {
    const data = await api('status',{},4000);
    failures = 0;
    if (data.stopped) cancelLocal();
    const active = !!data.listening;
    if (listening !== active) {
      listening = active;
      if (!busy && !pending) {
        if (active) status('Listening…','busy');
        else ready();
      }
      updateControls();
    }
    if (!busy && !pending && !settings.open) {
      if (data.transcript) {
        page();
        resetCard();
        goal.value = data.transcript;
        goal.focus();
        status('Review the transcript and submit when ready');
      } else if (data.voiceError) fault(new Error(data.voiceError));
    }
  } catch {
    if (++failures >= 3) {
      offline = true;
      cancelLocal();
      status('Disconnected. Reopen OpenDive.','error');
      return;
    }
  }
  setTimeout(poll,1000);
}

updateControls();
ready();
refresh();
poll();

// Stop work when the app window closes. A reload reattaches during the grace period.
window.addEventListener('pagehide', () => {
  fetch('/api/detach', {method:'POST', credentials:'omit', keepalive:true,
    headers:{'Content-Type':'application/json','X-OpenDive':token},body:'{}'}).catch(()=>{});
});
