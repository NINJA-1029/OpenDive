'use strict';

const $ = id => document.getElementById(id);
// Live regions should announce transitions, not identical status polls.
function announce(id, text) {
  const node = $(id);
  if (node.textContent !== text) node.textContent = text;
}
const target = $('window');
const goal = $('prompt');
const settings = $('preferences');
const art = {
  live: 'M9 5h6 M4 9V5h3 M4 15v4h3 M20 9V5h-3 M20 15v4h-3 M9 19h6 M8 12a4 4 0 1 0 8 0a4 4 0 1 0-8 0',
  compact: 'M3 4h18v16H3z M12 11h6v6h-6z',
  link: 'M10 14a5 5 0 0 1 0-7l3-3a5 5 0 0 1 7 7l-2 2 M14 10a5 5 0 0 1 0 7l-3 3a5 5 0 0 1-7-7l2-2',
  file: 'M5 2h9l5 5v15H5z M13 2v6h6 M9 14v2 M12 12v6 M15 14v2',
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

async function api(route, body={}, timeout=90000, signal) {
  let response;
  try {
    const deadline = AbortSignal.timeout(timeout);
    response = await fetch('/api/'+route, {
      method:'POST', cache:'no-store', credentials:'omit', redirect:'error',
      headers:{'Content-Type':'application/json','X-OpenDive':token},
      body:JSON.stringify(body), signal:signal ? AbortSignal.any([signal,deadline]) : deadline
    });
  } catch {
    throw new Error('Cannot reach OpenDive. Reopen the app if the problem persists.');
  }
  const data = await response.json();
  if (data.error?.startsWith('Open Access') && route!=='scope' && !['frame','status'].includes(route)) {
    openAccess().catch(()=>{});
  }
  if (!response.ok || data.error) throw new Error(data.error || 'Request failed.');
  return data;
}

let provider = {vendor:'offline', model:'', endpoint:'', key:''};
let alwaysOnTop = false, requireWake = false, longPause = false;
let speak = false, replyMode = 'spoken';
let voiceActive = false, voiceChanging = false, allowCloud = false, autoFloat = true;
const tag = crypto.randomUUID().replaceAll('-','').slice(0,16);

function voiceUI(state={}) {
  const active = !!state.active;
  const changed = active !== voiceActive;
  voiceActive = active;
  document.body.dataset.voice = active ? state.phase : 'Idle';
  $('assistant').setAttribute('aria-pressed', String(active));
  $('voiceLabel').textContent = active ? 'Stop listening' : 'Start listening';
  $('float').hidden = !active;
  announce('greeting', active ? state.phase+'…' : 'How can I help?');
  $('voiceAnswer').hidden = !state.reply;
  announce('voiceAnswer', state.reply || '');
  const vendor = state.vendor || (allowCloud ? provider.vendor : 'offline');
  const questions = vendor!=='offline';
  const cue = 'Say “Lilly” or “OpenDive” for '+names[vendor]+' questions.';
  $('voiceHintMain').textContent = active ?
    (questions ? cue+' ' : 'Local commands only. ')+'Say “stop listening” to end.' :
    (questions ? 'Local commands run automatically. '+cue :
      'Local commands run automatically. Anyone nearby can speak.');
  if (changed) {
    if (!active) document.title='OpenDive';
    $('work').hidden = active;
    if(active) {resetCard(); status('Voice active · Automatic local commands','busy');}
    else ready();
    updateControls();
  }
}
async function minimizeVoice() {
  try {
    if (document.title==='OpenDive') {
      document.title='OpenDive '+tag;
      await new Promise(resolve=>setTimeout(resolve,120));
    }
    if (voiceActive && !offline) await api('island',{text:tag},4000);
  }
  catch { if(voiceActive && !offline) status('Voice active · Minimize the window to work in another app'); }
  finally {document.title='OpenDive';}
}
$('float').onclick=minimizeVoice;
$('assistant').onclick=async()=>{
  if (voiceChanging || pending || busy || offline) return;
  if (voiceActive) return stop();
  voiceChanging=true;
  const version=++generation;
  updateControls();
  try {
    document.title='OpenDive '+tag;
    await new Promise(resolve=>setTimeout(resolve,120));
    if(version!==generation)return;
    const chosen = allowCloud ? provider : {vendor:'offline'};
    await api('assistant',{mode:replyMode,requireWake,longPause,enabled:true,text:tag,provider:chosen,cloud:allowCloud},5000);
    if(version!==generation)return;
    voiceUI({active:true,phase:'Starting'});
    if (autoFloat) await minimizeVoice();
  } catch (error) {
    if (version===generation) {
      if (error.message.startsWith('Cannot reach') || error instanceof SyntaxError) stop();
      else fault(error);
    }
  }
  finally {document.title='OpenDive';voiceChanging=false;updateControls();}
};
let whisper = 'http://127.0.0.1:8080/v1';
let custom = {instructions:'',speed:'balanced'};
function preferences(){ return custom; }
let client = null;
let currentPage = 'console';
let pending = null;
let busy = false;
let listening = false;
let generation = 0;
let offline = true;
const models = {
  offline:'', responses:'gpt-5.4-mini', codex:'', local:'gemma3:4b', openai:'gpt-5.4-mini',
  anthropic:'claude-sonnet-5-5', gemini:'gemini-3.6-flash', openrouter:'openai/gpt-5.4-mini'
};
const names = {responses:'OpenAI Responses',codex:'Codex CLI',offline:'Offline', local:'Local', openai:'OpenAI', anthropic:'Anthropic',
  gemini:'Gemini', openrouter:'OpenRouter'};
const mode = () => $('work').elements.mode.value;
const labelForMode = {preview:'Preview', guide:'Guide me', drive:'Review step', background:'Review step'};

function status(text, state='ready') {
  if (offline) {
    text = stopping ? 'Stop unconfirmed · Retrying…' : 'Checking microphone status…';
    state = 'error';
  }
  announce('status', text);
  document.body.dataset.state = state;
  document.body.classList.toggle('idle',text==='Ready' || text==='Stopped');
}
function ready() {
  status('Ready');
}
function buttonText(id,text) {
  $(id).lastChild.textContent = text;
}
function updateControls() {
  const locked = busy || !!pending || offline || voiceActive || voiceChanging;
  $('assistant').disabled = busy || !!pending || offline || voiceChanging || listening || studio.handsfree;
  for (const el of $('work').elements) el.disabled = locked;
  $('submit').disabled = locked || (listening && !studio.handsfree);
  $('settings').disabled = locked;
  $('activity').disabled = locked;
  $('live').disabled = locked;
  $('wav').disabled = locked || listening;
  studio.controls();
  $('mic').setAttribute('aria-pressed', String(listening));
  $('mic').title = listening ? 'Stop dictation' : 'Dictate (Ctrl + Alt + Space)';
  $('mic').setAttribute('aria-label',listening ? 'Stop dictation' : 'Dictate');
  $('submit').title = busy ? 'Working…' : labelForMode[mode()];
  $('submit').setAttribute('aria-label',$('submit').title);
  updateTarget();
}
function page(name='console') {
  currentPage = name;
  document.body.dataset.page = name;
  for (const [nav,body] of [['console','home'], ['activity','log'], ['live','studio']]) {
    $(body).hidden = name !== nav;
    if (name === nav) $(nav).setAttribute('aria-current','page');
    else $(nav).removeAttribute('aria-current');
  }
  studio.show();
  if (name==='live' && !offline) refresh();
  if (name==='activity') studio.resetTasks();
}
for (const nav of ['console','activity','live']) $(nav).onclick = () => {
  page(nav);
  if (nav === 'console') {
    if (!$('review').hidden) $('review').focus();
    else (voiceActive ? $('assistant') : goal).focus();
  } else $(nav+'Heading').focus();
};
$('running').onclick = () => {if (!busy && !pending) page('live');};
$('clear').onclick = async () => {
  $('entries').replaceChildren();
  studio.resetTasks();
  try {await api('clear');}
  catch(error) {status(error.message,'error');}
};

function remember(task) {
  const item = document.createElement('li');
  const stamp = document.createElement('small');
  const result = document.createElement('p');
  const title = document.createElement('strong');
  stamp.textContent = [task.source==='mcp'?'MCP':'Desktop', task.mode, task.state,
    task.ms != null ? task.ms+' ms' : ''].filter(Boolean).join('  ·  ');
  title.textContent = task.goal;
  result.textContent = task.result || '';
  item.append(stamp,title,result);
  const log = $('entries');
  log.prepend(item);
  if (log.children.length > 60) log.lastChild.remove();
}

function resetCard() {
  $('review').hidden = true;
  $('redirect').hidden = true;
  $('adjust').open = false;
  $('direction').value = '';
  $('newTarget').replaceChildren();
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

let choosing = false;
function updateTarget() {
  const required = mode()!=='preview' || provider.vendor!=='offline';
  const show = required || choosing || !!target.value;
  if (show && $('targetRow').hidden && !offline && !busy && !pending) refresh();
  $('targetRow').hidden = !show;
  $('pick').hidden = required;
  $('pick').setAttribute('aria-expanded',String(show));
  $('pick').title = show ? 'Remove target' : 'Choose a window';
  $('pick').setAttribute('aria-label',$('pick').title);
}
$('pick').onclick = () => {
  choosing = $('targetRow').hidden;
  if (!choosing) target.value = '';
  updateTarget();
  if (choosing) target.focus();
};
let refreshID = 0;
async function refresh() {
  const id = ++refreshID;
  $('refresh').disabled = true;
  $('rescan').disabled = true;
  try {
    const {windows} = await api('windows');
    if (id!==refreshID || busy || pending || offline || voiceActive) return;
    const previous = target.value;
    target.replaceChildren(new Option('Choose a window',''));
    for (const win of windows || []) {
      target.add(new Option(win.title+' · '+win.app,win.id));
    }
    if (previous) target.value = previous;
    if (target.selectedIndex < 0) target.selectedIndex = 0;
    studio.windows(windows || []);
  } catch (error) { if (id===refreshID && !offline && !voiceActive && !pending && !busy) fault(error); }
  finally { $('refresh').disabled = busy || !!pending || offline; studio.controls(); }
}
$('refresh').onclick = refresh;
$('work').onchange = () => {if (!pending && !busy) { resetCard(); updateControls(); }};
$('work').oninput = () => {if (!pending && !busy) resetCard();};
goal.onkeydown = e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    if (!$('submit').disabled) $('work').requestSubmit();
  }
};

function configureVendor(restore = false) {
  const vendor = $('vendor').value;
  const local = vendor === 'local';
  const remote = vendor !== 'offline';
  const current = restore && vendor === provider.vendor;
  $('online').hidden = !remote;
  $('cloudGroup').hidden = !remote;
  $('cloudVoice').checked = current && allowCloud;
  $('offlineHint').hidden = remote;
  $('model').required = remote && vendor!=='codex';
  $('keyField').hidden = vendor==='codex';
  $('codexHint').hidden = vendor!=='codex';
  $('localHint').hidden = $('server').hidden = !local;
  $('endpoint').required = local;
  $('keyLabel').textContent = local ? 'API key (optional)' : 'API key';
  $('secret').required = remote && !local && vendor!=='codex';
  $('model').value = current ? provider.model : models[vendor];
  $('secret').value = current ? provider.key : '';
  $('endpoint').value = local ? (current && provider.endpoint || 'http://127.0.0.1:11434/v1') : '';
}
function draftProvider() {
  return {vendor:$('vendor').value, model:$('model').value.trim(),
    endpoint:$('endpoint').value.trim(), key:$('secret').value.trim()};
}
let connectionCheck;
function invalidateCheck() {
  connectionCheck?.abort();
  connectionCheck = null;
  $('testProvider').disabled = false;
  announce('connectionFeedback','');
}
$('vendor').onchange = () => {
  invalidateCheck();
  configureVendor();
};
for (const id of ['model','endpoint','secret']) {
  $(id).oninput = () => {
    invalidateCheck();
    $('cloudVoice').checked = false;
    if (id==='endpoint') $('secret').value = '';
  };
}
$('testProvider').onclick = async () => {
  for (const id of ['model','endpoint','secret']) if (!$(id).reportValidity()) return;
  const check = connectionCheck = new AbortController();
  $('testProvider').disabled = true;
  announce('connectionFeedback','Checking connection…');
  try {
    await api('testProvider',{provider:draftProvider()},25000,check.signal);
    if (!check.signal.aborted) announce('connectionFeedback','Connection verified.');
  } catch (error) {
    if (!check.signal.aborted) announce('connectionFeedback',error.message);
  } finally {
    if (connectionCheck===check) {
      connectionCheck = null;
      $('testProvider').disabled = false;
    }
  }
};
let traySettingsRequested = false, bindRequested = false;
async function bindConsole() {
  bindRequested = true;
  document.title = 'OpenDive '+tag;
  try {
    await new Promise(resolve => setTimeout(resolve, 120));
    if (!offline && !voiceChanging) await api('bind', {text:tag}, 4000);
  } catch {
    // A normal browser tab may not have its own Windows handle.
  } finally {
    if (!voiceChanging) document.title = 'OpenDive';
  }
}
let trayPrefs = {closeToTray:false, startAtLogin:false};
function syncTray(data) {
  if (typeof data.alwaysOnTop === 'boolean' && alwaysOnTop !== data.alwaysOnTop) {
    alwaysOnTop = data.alwaysOnTop;
    $('alwaysOnTop').checked = alwaysOnTop;
  }
  if ((data.trayAvailable || data.access) && !bindRequested) bindConsole();
  $('traySettings').hidden = !data.trayAvailable;
  trayPrefs = {closeToTray:!!data.closeToTray, startAtLogin:!!data.startAtLogin};
  if (data.openSettings) traySettingsRequested = true;
  if (data.locked) {
    traySettingsRequested = false;
    if (settings.open) settings.close();
  }
}

let preferenceWarning = '';
function populateSettings() {
  $('closeToTray').checked = trayPrefs.closeToTray;
  $('startAtLogin').checked = trayPrefs.startAtLogin;
  $('vendor').value = provider.vendor;
  $('alwaysOnTop').checked = alwaysOnTop;
  $('requireWake').checked = requireWake;
  $('longPause').checked = longPause;
  $('replyMode').value = replyMode;
  $('speak').checked = speak;
  $('autoFloat').checked = autoFloat;
  $('whisper').value = whisper;
  $('speed').value = custom.speed;
  $('instructions').value = custom.instructions;
  configureVendor(true);
  announce('settingsFeedback',preferenceWarning);
}
let settingsOpener;
$('settings').onclick = () => {
  settingsOpener = document.activeElement;
  populateSettings();
  for (const section of settings.querySelectorAll('details')) section.open=false;
  settings.showModal();
};
$('cancel').onclick = () => settings.close();
settings.onclose = () => {
  $('safeReport').value = '';
  $('reportPreview').hidden = true;
  announce('reportStatus','');
  if (!offline && document.activeElement === document.body && settingsOpener?.isConnected) settingsOpener.focus();
  invalidateCheck();
  $('secret').value = '';
  $('instructions').value = '';
};
function lockPreferences(locked) {
  $('saveSettings').disabled = locked;
  $('prefs').inert = locked;
}
$('resetPreferences').onclick = async () => {
  invalidateCheck();
  lockPreferences(true);
  try {
    await api('resetPreferences',{},5000);
    preferenceWarning = '';
    provider = {vendor:'offline',model:'',endpoint:'',key:''};
    custom = {speed:'balanced',instructions:''};
    speak = allowCloud = false;
    autoFloat = true;
    alwaysOnTop = requireWake = longPause = false;
    replyMode = 'spoken';
    whisper = $('whisper').defaultValue;
    populateSettings();
    if (!offline && !voiceActive) {
      voiceUI();
      updateControls();
    }
    announce('settingsFeedback','Preferences reset.');
  } catch (error) {
    announce('settingsFeedback',error.message);
  } finally {
    lockPreferences(false);
  }
};
$('prefs').onsubmit = async e => {
  e.preventDefault();
  if ($('saveSettings').disabled) return;
  invalidateCheck();
  const pickWave = $('wav') === document.activeElement;
  const closeToTray = $('closeToTray').checked;
  const startAtLogin = $('startAtLogin').checked;
  const saveTray = !$('traySettings').hidden &&
    (closeToTray !== trayPrefs.closeToTray || startAtLogin !== trayPrefs.startAtLogin);
  const speed = $('speed').value;
  const minimize = $('autoFloat').checked;
  const saveLocal = speed!==custom.speed || minimize!==autoFloat;
  const options = {alwaysOnTop:$('alwaysOnTop').checked,requireWake:$('requireWake').checked,
    longPause:$('longPause').checked,mode:$('replyMode').value};
  const saveBar = options.alwaysOnTop!==alwaysOnTop || options.requireWake!==requireWake ||
    options.longPause!==longPause || options.mode!==replyMode;
  if (saveTray || saveLocal || saveBar) {
    const version = generation;
    lockPreferences(true);
    try {
      if (saveBar) {
        await api('barOptions',options,5000);
        alwaysOnTop = options.alwaysOnTop;
      }
      if (saveLocal) {
        await api('savePreferences', {speed,autoFloat:minimize}, 5000);
        custom.speed = speed;
        autoFloat = minimize;
        preferenceWarning = '';
      }
      if (saveTray && version===generation && settings.open) {
        await api('tray', {closeToTray,startAtLogin}, 5000);
        trayPrefs = {closeToTray,startAtLogin};
      }
    } catch (error) {
      announce('settingsFeedback',error.message);
      return;
    } finally {
      lockPreferences(false);
    }
    if (version !== generation || !settings.open) return;
  }
  if (granted && (granted.Text || granted.Pixels) && JSON.stringify(provider)!==JSON.stringify(draftProvider())) {
    try {await api('access',{});} catch(e) {announce('settingsFeedback',e.message);return;}
  }
  provider = draftProvider();
  requireWake = $('requireWake').checked;
  longPause = $('longPause').checked;
  replyMode = $('replyMode').value;
  speak = $('speak').checked;
  whisper = $('whisper').value.trim();
  custom.instructions = $('instructions').value.trim();
  studio.controls();
  allowCloud = !$('cloudGroup').hidden && $('cloudVoice').checked;
  voiceUI();
  updateControls();
  settings.close();
  resetCard();
  ready();
  if (pickWave) {
    page();
    $('wavFile').click();
  }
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
  const context = [client ? 'MCP request · '+(client.name || 'Client')+' (unverified)' : '',target.value ? target.selectedOptions[0].text : '',mode(),round ? 'Step '+round : ''].filter(Boolean).join(' · ');
  const position = data.point ? 'Target at '+data.point.x/10+'% from the left and '+data.point.y/10+'% from the top of the selected window.' : '';
  const result = [label, detail, position].filter(Boolean).join('\n');
  $('capture').setAttribute('aria-label', [context, label, position].filter(Boolean).join('. ') || 'Selected window');
  if (phase === 'done') {
    reveal(phase,mode() === 'preview' ? 'Preview' : 'Result',context,result);
    if (image) await inspectImage(image,data.point,version);
    if (version !== generation) return;
    client = null;
    ready();
    if (speak && result && !/^type /i.test(result)) api('speak',{text:result.slice(0,900)}).catch(error => status(error.message,'error'));
    return;
  }
  if (!ticket || !['approve','share'].includes(phase)) throw new Error('Invalid review response.');
  const share = phase === 'share';

  status(share ? 'Review before sharing' : 'Waiting for approval','busy');
  reveal(phase,share ? 'Share this window?' : 'Approve this step?',context,result);
  if (share || image || data.point) await inspectImage(image,data.point,version);
  if (version !== generation) return;
  pending = {ticket,phase};
  $('redirect').hidden = !data.visual || !!client;
  choice('Cancel',dismissReview);
  choice(share ? 'Send to '+(names[client?.vendor || provider.vendor] || 'model') : 'Run step',() => run(true),true);
  $('review').scrollIntoView({block:'start'});
}

async function run(advance=false, change='') {
  if (busy || offline || (listening && !advance && !studio.handsfree) || advance !== !!pending) return;
  const version = ++generation;
  const state = pending;
  const payload = advance ? {ticket:state.ticket} : {id:target.value,mode:mode(),goal:goal.value.trim(),provider,...preferences()};
  const windowName = $('newTarget').selectedOptions[0]?.text;
  if (change==='switch') payload.id = $('newTarget').value;
  if (change==='steer') payload.goal = $('direction').value.trim();
  if (change && !payload.id && !payload.goal) return;
  pending = null;
  busy = true;
  updateControls();
  resetCard();
  status(change ? 'Updating plan…' : state?.phase === 'share' ? 'Waiting for model…' : state ? 'Running step…' : 'Preparing command…','busy');
  try {
    const data = await api(change || (advance ? 'advance' : 'start'),payload);
    if (generation === version) {
      if (change==='steer') goal.value=payload.goal;
      if (change==='switch') studio.assignTarget(payload.id,windowName);
      await display(data,version);
    }
  } catch (error) {
    if (generation === version) {client=null; fault(error);}
  } finally {
    if (generation === version) {
      busy = false;
      updateControls();
    }
  }
}
$('work').onsubmit = e => {e.preventDefault(); run();};

async function dismissReview() {
  if (!pending || busy) return;
  const version = ++generation;
  busy = true;
  updateControls();
  try { await api('dismiss'); if(version===generation) {cancelLocal(); ready(); goal.focus();} }
  catch(error) { if(version===generation){cancelLocal(); fault(error);} }
}
function cancelLocal(all=false) {
  if (all) {studio.reset();voiceUI();}
  client = null;
  generation++;
  pending = null;
  listening = busy = false;
  resetCard();
  updateControls();
  if (!offline) status('Stopped');
}
function stop() {
  if (stopping && polling) return;
  stopping = true;
  disconnected('Stopping…');
  poll();
}
$('stop').onclick = stop;
$('dismiss').onclick = () => { if (busy) stop(); else if(pending) dismissReview(); else { resetCard(); ready(); goal.focus(); } };
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && !e.repeat && !settings.open) stop();
});
$('mic').onclick = async () => {
  $('mic').disabled = true;
  const version = generation;
  try { await api('voice'); }
  catch (error) { if (version === generation) fault(error); }
  finally { $('mic').disabled = busy || !!pending || offline; }
};

let failures = 0, stopping = false, polling = false, pollTimer, pollID = 0;
function disconnected(label='Connection lost') {
  offline = true;
  cancelLocal();
  studio.reset();
  if (settings.open) settings.close();
  page();
  document.body.classList.add('disconnected');
  document.body.dataset.voice = 'Unknown';
  announce('greeting', label);
  announce('voiceAnswer', '');
  $('voiceAnswer').hidden = $('float').hidden = true;
  $('voiceHintMain').textContent = 'Microphone and sharing status unknown. Press Esc to stop locally.';
  status();
}
async function poll() {
  clearTimeout(pollTimer);
  polling = true;
  const attempt = ++pollID;
  const version = generation;
  const review = pending;
  try {
    if (voiceChanging && !stopping) return;
    // A Stop acknowledgement alone does not describe capture state.
    if (stopping) await api('stop',{},4000);
    if (version !== generation) return;
    const sent = Date.now();
    const data = await api('status',{},4000);
    if (data.usage) showUsage(data.usage);
    if (data.version) announce('installedVersion',data.version);
    if (version !== generation) return;
    // A suspended tab may deliver an old response before its timeout fires.
    if (Date.now() - sent > 4000) throw new Error('Expired status');
    const capture = [data.assistant?.active, data.listening, data.handsfree, data.stream?.active,
      data.watch?.active, data.mcp];
    if (capture.some(flag => typeof flag !== 'boolean') || (stopping && capture.some(Boolean)))
      throw new Error('Unconfirmed capture state');
    failures = 0;
    granted = data.access;
    if (!data.assistant.active) offeredScreenAccess=false;
    if (granted && !offeredScreenAccess && !granted.Displays?.length &&
        data.assistant.reply?.startsWith('Screen unavailable.') && !settings.open) {
      offeredScreenAccess=true;
      openAccess().catch(()=>{});
    }
    $('quickAccess').textContent=data.paused?'Access paused':'Access';
    $('quickAccess').hidden = $('manageAccess').hidden = !granted;
    syncTray(data);
    if (offline) {
      offline = false;
      document.body.classList.remove('disconnected');
      const stopped = stopping;
      stopping = false;
      status(stopped ? 'Stopped' : 'Ready');
      voiceUI(data.assistant);
      if (voiceActive) status('Voice active · Automatic local commands','busy');
      updateControls();
      if (stopped) { goal.focus(); return; }
    }
    if (review && pending===review && !busy && version===generation && data.reviewPending===false) {
      cancelLocal();
      status('Review ended. Submit again to start a new review.');
    }
    if (data.stopped && !capture.some(Boolean)) {
      cancelLocal(true);
      // A suspended page can receive the lock stop and unlock hint together.
      if (data.pulse) status(data.pulse);
      return;
    }
    studio.sync(data, version===generation);
    if (version!==generation) return;
    if (!voiceChanging) voiceUI(data.assistant);
    const active = !!data.listening;
    if (listening !== active) {
      listening = active;
      if (!busy && !pending) {
        if (active) status('Listening…','busy');
        else ready();
      }
      updateControls();
    }
    if (data.pulse && !busy && !pending) status(data.pulse);
    if (traySettingsRequested && !data.locked && !$('settings').disabled) {
      traySettingsRequested = false;
      if (!settings.open) $('settings').click();
    }
    if (!busy && !pending && !settings.open && !accessPanel.open) {
      if (data.transcript) {
        page();
        resetCard();
        goal.value = data.transcript;
        goal.focus();
        status('Review the transcript and submit when ready');
        if (studio.handsfree && $('autosubmit').checked) run();
      } else if (data.voiceError) fault(new Error(data.voiceError));
    }
  } catch {
    if (version === generation) {
      failures++;
      if (!stopping && failures >= 3) return stop();
      if (!offline || (failures === 1 && !stopping)) disconnected();
    }
  } finally {
    // A manual stop supersedes an outstanding status request.
    if (attempt === pollID) {
      polling = false;
      clearTimeout(pollTimer);
      pollTimer = setTimeout(poll, stopping ? 4000 : voiceActive && !document.hidden ? 300 : 1000);
    }
  }
}

document.addEventListener('DOMContentLoaded', async () => {
  disconnected('Connecting…');
  try {
    const saved = await api('preferences',{},3000);
    if (['balanced','fast','deliberate'].includes(saved.speed)) custom.speed = saved.speed;
    if (typeof saved.autoFloat === 'boolean') autoFloat = saved.autoFloat;
  } catch {
    preferenceWarning = 'Saved preferences unavailable. Using defaults for this session.';
  }
  poll();
});
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !polling) poll();
});

// The service applies the tray preference on detach and handles reloads.
window.addEventListener('pagehide', () => {
  fetch('/api/detach', {method:'POST', credentials:'omit', keepalive:true,
    headers:{'Content-Type':'application/json','X-OpenDive':token},body:'{}'}).catch(()=>{});
});

for (const [id, action] of Object.entries({scanAudio:'list', meterAudio:'meter', testAudio:'test', applyAudio:'apply'})) {
  $(id).onclick = async () => {
    const result = $('audioResult');
    result.textContent = action === 'meter' ? 'Listening locally…' : 'Checking Windows audio…';
    $(id).disabled = true;
    try {
      const data = await api('speech-settings', {
        goal:action, id:$('Mic').value, mode:$('Language').value, text:$('Voice').value
      }, 15000);
      if (action === 'list') {
        for (const key of ['Mic','Language','Voice']) {
          const field = $(key), current = field.value;
          field.replaceChildren(new Option('System default',''));
          for (const name of data[key] || []) if (name) field.add(new Option(name,name));
          if (current && !data[key]?.includes(current)) field.add(new Option(current+' (unavailable)',current));
          field.value = current;
        }
      }
      if (action === 'meter') $('peak').value = data.level;
      result.textContent = {list:'Devices refreshed. Apply your selection before listening.',
        test:'Playback finished.', apply:'Devices applied for this run.',
        meter:'Peak level '+Math.round(data.level*100/32768)+'%'}[action];
    } catch (err) { result.textContent = err.message; }
    finally { $(id).disabled = false; }
  };
}

let currentLimits = '';
const limitKinds = ['session','minute','daily'];
function showUsage(u) {
  $('limitNotice').hidden = !u.warning;
  announce('limitNotice', u.warning);
  const saved = JSON.stringify(u.limits);
  if (currentLimits !== saved) {
    currentLimits = saved;
    for (const key of limitKinds) $(key+'Limit').value = u.limits[key];
  }
  announce('usageSummary', `Session ${u.session} · Last minute ${u.minute} · Today ${u.daily} · Daily reset ${new Date(u.reset).toLocaleString()}`);
  const list = $('providerCounts'), text = JSON.stringify(u.providers);
  if (list.dataset.counts === text) return;
  list.dataset.counts = text;
  list.replaceChildren();
  for (const [vendor,n] of Object.entries(u.providers)) {
    const row = document.createElement('li');
    row.textContent = `${vendor} this session · ${n.Text} text · ${n.Image} image`;
    list.append(row);
  }
}
for (const op of ['saveLimits','resetSession','resetDaily']) {
  $(op).onclick = async () => {
    const limits = {};
    if (op === 'saveLimits') {
      for (const key of limitKinds) {
        const field = $(key+'Limit');
        if (!field.reportValidity() || !field.value) return field.focus();
        limits[key] = Number(field.value);
      }
    } else if (!confirm($(op).textContent+'? This cannot change your provider bill.')) return;
    try {
      await api(op === 'saveLimits' ? 'limits' : op,{limits});
      announce('limitResult','Request counters updated.');
    } catch (error) { announce('limitResult',error.message); }
  };
}

$('makeReport').onclick = async () => {
  try {
    const {report} = await api('report',{},5000);
    if (!settings.open) return;
    $('safeReport').value = report;
    $('reportPreview').hidden = false;
    $('safeReport').focus();
    announce('reportStatus','Report ready for review.');
  } catch { announce('reportStatus','Run OpenDive.exe --diagnostics to inspect local components.'); }
};
$('copyReport').onclick = async () => {
  try {
    await navigator.clipboard.writeText($('safeReport').value);
    announce('reportStatus','Report copied.');
  } catch { announce('reportStatus','Select the preview text and press Ctrl+C to copy.'); }
};

let releaseTag = '';
function clearRelease() {
  releaseTag = '';
  $('stageRelease').hidden = true;
  $('releaseNotes').textContent = '';
  announce('releaseStatus','');
}
$('allowPreview').onchange = clearRelease;
for (const op of ['checkRelease','stageRelease']) {
  $(op).onclick = async () => {
    const preview = $('allowPreview'), staging = op === 'stageRelease';
    if (!staging) clearRelease();
    preview.disabled = $('checkRelease').disabled = $('stageRelease').disabled = true;
    announce('releaseStatus',staging ? 'Verifying the Windows package…' : 'Checking GitHub…');
    try {
      const r = await api(op,{enabled:preview.checked,id:releaseTag},95000);
      if (staging) {
        $('stageRelease').hidden = true;
        $('exitForUpdate').hidden = false;
        announce('releaseStatus','Verified in OpenDive-'+releaseTag+'. Stop and exit before opening the new executable.');
      } else {
        releaseTag = r.Latest;
        $('releaseNotes').textContent = r.Notes;
        $('stageRelease').hidden = !r.CanStage;
        announce('releaseStatus',[r.Channel,r.Latest,r.Status].filter(Boolean).join(' · '));
      }
    } catch (err) { announce('releaseStatus',err.message); }
    finally { preview.disabled = $('checkRelease').disabled = $('stageRelease').disabled = false; }
  };
}
$('exitForUpdate').onclick = async () => {
  try {
    await api('stop',{},6000);
    await api('quit',{},6000);
    window.close();
  } catch { announce('releaseStatus','Confirm OpenDive has exited before opening the new version.'); }
};

const accessPanel = $('accessPanel'), accessForm = $('accessForm');
let granted, offeredScreenAccess = false;
async function openAccess() {
  if (accessPanel.open) return;
  if (!bindRequested && !document.hidden) await bindConsole();
  const current = await api('scope');
  if (accessPanel.open) return;
  for (const box of accessForm.querySelectorAll('input[type=checkbox]')) box.checked = !!current.access[box.name];
  $('extraMask').value=(current.access.Mask || []).join(', ');
  $('privateApps').value=current.access.Private || '';
  const outputs = $('outputs');
  outputs.replaceChildren();
  for (const [idx,d] of (current.displays || []).entries()) {
    const label = document.createElement('label'), box = document.createElement('input');
    label.className='check';
    box.type='checkbox';
    box.value=d.ID;
    box.checked=current.access.Displays?.includes(d.ID) || false;
    label.append(box,'Display '+(idx+1)+' · '+d.W+'×'+d.H+' at ('+d.X+', '+d.Y+') · '+Math.round(d.DPI*100/96)+'%');
    outputs.append(label);
  }
  const boxes=[...outputs.querySelectorAll('input')];
  $('wholeDesktop').checked=!!boxes.length && boxes.every(b=>b.checked);
  $('wholeDesktop').onchange=()=>boxes.forEach(b=>b.checked=$('wholeDesktop').checked);
  outputs.onchange=()=>$('wholeDesktop').checked=boxes.every(b=>b.checked);
  $('accessDest').textContent = provider.vendor==='offline' ? 'No model configured' :
    [names[provider.vendor],provider.model,provider.endpoint].filter(Boolean).join(' · ');
  announce('accessResult',current.paused?'Paused. Review your choices before resuming.':'');
  accessPanel.showModal();
}
for (const id of ['manageAccess','quickAccess']) $(id).onclick = () => openAccess().catch(e=>status(e.message,'error'));
$('accessCancel').onclick = () => accessPanel.close();
async function changeAccess(clear) {
  try {
    const access = {};
    if (!clear) {
      for (const box of accessForm.querySelectorAll('input[name]')) access[box.name] = box.checked;
      const mask=$('extraMask').value.trim();
      if (mask && !/^\d{1,3}(?:\s*,\s*\d{1,3}){3}$/.test(mask)) throw new Error('Enter four percentages separated by commas.');
      access.Mask=mask ? mask.split(',').map(Number) : [];
      access.Private=$('privateApps').value;
      access.Displays=[...$('outputs').querySelectorAll(':checked')].map(b=>b.value);
    }
    await api('access',{access,provider:access.Text?provider:{vendor:'offline'}});
    if (!access.Window) {
      target.replaceChildren(new Option('Choose a window',''));
      studio.windows([]);
    }
    if (access.Window && !voiceActive) refresh();
    accessPanel.close();
    status('Access updated. Start the task when ready.');
  } catch(e) { announce('accessResult',e.message); }
}
accessForm.onsubmit = e => {
  e.preventDefault();
  if (e.isTrusted && e.submitter === document.activeElement) changeAccess(false);
};
$('accessClear').onclick = () => changeAccess(true);

$('snapshot').onclick=async()=>{
  try {announce('accessResult',(await api('snapshot')).text);}
  catch(e){announce('accessResult',e.message);}
};
