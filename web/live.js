'use strict';

// A live session stays tied to its initial window, even if the console target changes.
const studio = (() => {
  const source = $('source');
  let stream = {}, watcher = {}, handsfree = false, connected = false;
  let changing = false, queued = null, revision = 0;
  let timer, after = 0, pulling = false, taskKey = '';
  let lastIssue = '';
  const time = ms => new Date(ms).toLocaleTimeString();
  const named = w => w.title+' · '+w.app;
  const active = () => !!stream.active;
  const setBadge = (id,on,text='On') => {
    $(id).classList.toggle('on',on);
    $(id).textContent = on ? text : 'Off';
  };
  function message(error='') {
    announce('liveError',error);
    $('liveError').hidden = !error;
    if (error) status('Live session needs attention','error');
  }
  function windows(list) {
    const selected = active() ? stream.id : source.value || target.value;
    source.replaceChildren(new Option('Choose a window',''));
    for (const win of list) {
      const option = new Option(named(win),win.id);
      option.dataset.title = win.title;
      source.add(option);
    }
    source.value = selected;
    if (source.selectedIndex < 0) source.selectedIndex = 0;
    controls();
  }
  function show() {
    if(currentPage==='live' && !active() && !source.value && target.value) source.value = target.value;
    controls();
    schedule();
  }
  function controls() {
    const on = active();
    const locked = offline || changing || busy || !!pending || voiceActive || voiceChanging;
    const watching = !!watcher.active;
    const model = provider.vendor!=='offline';
    const badges = [on && 'Live',watching && 'AI',handsfree && 'Mic',connected && 'MCP'].filter(Boolean);
    $('assistant').disabled = offline || changing || busy || !!pending || voiceChanging || listening || handsfree || on;
    $('running').textContent = badges.join(' · ');
    $('running').hidden = !badges.length;
    $('running').disabled = busy || !!pending;
    $('live').classList.toggle('active',!!badges.length);
    $('settings').disabled = locked || watching || connected;
    $('rescan').disabled = source.disabled = $('fps').disabled = locked || on;
    $('streamButton').disabled = locked || (!on && !source.value);
    $('streamButton').classList.toggle('end',on);
    $('streamButton').textContent = on ? 'Stop stream' : 'Start stream';
    $('monitor').classList.toggle('active',on);
    $('indicator').textContent = on ? 'Live' : 'Idle';
    $('changes').textContent = (stream.changed || 0)+' changes';
    $('updated').textContent = stream.captured ? time(stream.captured) : '';
    $('stageTitle').textContent = on ? 'Connecting to window…' : 'No screen shared';
    $('stageDetail').textContent = on ? stream.title : 'Choose a window to preview it here.';
    const vendor = names[provider.vendor];
    announce('sharing', [
      watching ? 'Sharing changed frames with '+vendor+'.' : '',
      connected ? 'MCP grants are active. Review permissions below.' : ''
    ].filter(Boolean).join(' ') || 'Frames stay on this device until you enable sharing.');
    setBadge('watchBadge',watching,(watcher.count || 0)+' / 60');
    setBadge('bridgeBadge',connected);
    setBadge('voiceBadge',handsfree);
    $('chooseModel').hidden = !(!model && !watching);
    $('chooseModel').disabled = locked || connected;
    $('watchForm').hidden = !model && !watching;
    $('watchHint').hidden = model || watching;
    $('watchHint').textContent = connected ? 'Disconnect MCP before changing the model.' : 'Choose a vision model to track changes in your window.';
    $('watchTerms').textContent = 'Share changed frames and your goal with '+vendor+' up to once every 5 seconds, for up to 60 requests. Fees may apply.';
    $('watchButton').disabled = locked || !on;
    $('watchButton').textContent = watching ? 'Update goal' : 'Share with '+vendor;
    $('unwatch').hidden = !watching;
    $('unwatch').disabled = locked;
    $('listenButton').textContent = handsfree ? 'Stop listening' : 'Start listening';
    $('listenButton').disabled = locked;
    $('listenButton').classList.toggle('end',handsfree);
    $('revokeAll').hidden = !connected;
    $('bridgeButton').disabled = locked || !on;

    $('clientMode').disabled = locked;
    $('autosubmit').disabled = locked;
    $('mic').disabled = locked || handsfree;
    $('submit').disabled = locked || (listening && !handsfree);
    $('voiceHint').textContent = handsfree ? 'Listening for “Lilly” or “OpenDive” on this PC. Say “Lilly stop” to interrupt.' :
      'Say “Lilly” or “OpenDive” followed by a command. Speech recognition runs on this PC.';
  }
  function clearImage() {
    clearTimeout(timer);
    after = 0;
    $('frame').hidden = true;
    $('frame').removeAttribute('src');
    $('waiting').hidden = false;
  }
  function reset() {
    revision++;
    stream = watcher = {};
    handsfree = connected = changing = false;
    renderGrants([]);
    queued = null;
    lastIssue = '';
    clearImage();
    $('insight').textContent = '';
    $('response').hidden = true;
    $('autosubmit').checked = false;
    message();
    controls();
  }
  function schedule(ms=0) {
    clearTimeout(timer);
    if (active() && currentPage==='live' && !pulling && !offline && !document.hidden)
      timer = setTimeout(readFrame,ms);
  }
  async function readFrame() {
    if (!active() || offline || currentPage!=='live' || pulling) return;
    pulling = true;
    const attempt = revision;
    const then = performance.now();
    let interval = 1000/(stream.fps || 2);
    try {
      const data = await api('frame',{after},5000);
      if (attempt !== revision || !active()) return;
      const next = data.stream;
      if (!next?.active || next.id!==stream.id) {
        clearImage();
        if(next?.error) message(next.error);
        return;
      }
      if (data.image && data.image.startsWith('data:image/jpeg;base64,') && next.seq > after) {
        const frame = new Image();
        frame.src = data.image;
        await frame.decode();
        if (attempt!==revision || !active()) return;
        $('frame').src = frame.src;
        $('waiting').hidden = true;
        $('frame').hidden = false;
        after = next.seq;
      }
      stream = next;
      $('changes').textContent = (next.changed || 0)+' changes';
      $('updated').textContent = next.captured ? time(next.captured) : '';
    } catch(error) {
      if (attempt===revision) {message(error.message);interval=2500;clearImage();}
    } finally {
      pulling = false;
      schedule(Math.max(60,interval-(performance.now()-then)));
    }
  }
  document.addEventListener('visibilitychange',()=>schedule());
  async function change(route,payload,apply) {
    if (changing || offline || busy || pending) return;
    changing = true;
    const version = ++revision;
    generation++;
    controls();
    message();
    try {
      const result = await api(route,payload,12000);
      if (version===revision) {apply(result);ready();}
    } catch(error) {
      if (version===revision) message(error.message);
    } finally {
      if (version===revision) {
        changing = false;
        controls();
        schedule();
      }
    }
  }
  $('rescan').onclick = refresh;
  source.onchange = () => {message();controls();};
  $('streamButton').onclick = () => {
    if (active()) return change('unstream',{},()=>{
      stream = watcher = {};
      connected = false;
      queued = null;
      clearImage();
      $('response').hidden = true;
      $('insight').textContent = '';
    });
    const id = source.value, fps = Number($('fps').value);
    if (!id) return;
    change('stream',{id,fps,text:source.selectedOptions[0].dataset.title},()=>{
      stream = {active:true,id,fps,title:source.selectedOptions[0]?.text};
      target.value = id;
      updateTarget();
      resetCard();
    });
  };
  $('chooseModel').onclick = ()=>$('settings').click();
  $('watchForm').onsubmit = e => {
    e.preventDefault();
    const input = $('watchGoal').value.trim();
    if (!active() || !input || provider.vendor==='offline') return;
    change('watch',{goal:input,provider,mode:$('watchGuide').checked ? 'guide':'preview',...preferences()},()=>{
      watcher = {active:true,goal:input};
      $('insight').textContent = 'Waiting for the next observation…';
      $('responseTime').textContent = '';
      $('response').hidden = false;
    });
  };
  $('unwatch').onclick = ()=>change('unwatch',{},()=>{watcher = {};});
  $('listenButton').onclick = () => {
    const enabled = !handsfree;
    change('handsfree',{enabled},()=>{
      handsfree = enabled;
      if (enabled && active()) target.value = stream.id;
      if (!enabled) $('autosubmit').checked = false;
    });
  };
  function hideGrant() {
    $('grantSecret').value = '';
    $('pairOnce').hidden = true;
  }
  $('hideGrant').onclick = hideGrant;
  window.addEventListener('pagehide',hideGrant);
  $('copyGrant').onclick = async () => {
    try { await navigator.clipboard.writeText($('grantSecret').value); hideGrant(); }
    catch { message('Clipboard unavailable. Allow clipboard access or revoke this grant.'); }
  };
  async function revoke(id) {
    hideGrant();
    try {
      await api(id ? 'revoke' : 'connect', id ? {id} : {enabled:false});
      if (!id) queued = null;
    } catch (err) { message(err.message); }
  }
  $('revokeAll').onclick = () => revoke();
  function renderGrants(grants) {
    const list = $('grantList');
    if (!grants.length) hideGrant();
    for (const item of [...list.children]) {
      if (!grants.some(g => g.ID === item.dataset.id)) item.remove();
    }
    for (const g of grants) {
      let row = [...list.children].find(x => x.dataset.id === g.ID);
      if (!row) {
        row = document.createElement('li');
        row.dataset.id = g.ID;
        const button = document.createElement('button');
        button.textContent = 'Revoke '+g.Name;
        button.onclick = () => revoke(g.ID);
        row.append(document.createElement('span'),button);
        list.append(row);
      }
      const rights = [g.Observe && 'images',g.Actions && 'requests ('+g.Mode+')','own results'].filter(Boolean);
      const last = g.Last.startsWith('0001') ? 'unused' : time(g.Last);
      const label = g.Name+' (unverified) · '+g.Window+' · '+rights.join(', ')+' · Last activity '+last+' · Expires '+time(g.Expires);
      if (row.firstChild.textContent !== label) row.firstChild.textContent = label;
    }
  }
  $('bridgeButton').onclick = () => {
    hideGrant();
    change('grant',{id:stream.id,mode:$('clientMode').value,provider,...preferences(),
      text:$('grantName').value.trim(),observe:$('grantImages').checked,actions:$('grantActions').checked},pair=>{
      connected = true;
      $('grantSecret').value = JSON.stringify(pair);
      $('pairOnce').hidden = false;
      $('grantName').value = '';
      $('grantImages').checked = $('grantActions').checked = false;
      $('copyGrant').focus();
    });
  };
  $('compact').onclick = () => {
    const compact = document.body.classList.toggle('compact');
    $('compact').setAttribute('aria-pressed',String(compact));
    buttonText('compact',compact?'Expand':'Compact');
  };
  function assignTarget(id,name) {
    if (![...target.options].some(o=>o.value===id))
      target.add(new Option(name || stream.title || 'Selected window',id));
    target.value = id;
  }
  async function incoming(item) {
    const version = ++generation;
    busy=true;
    client=item;
    goal.value = item.goal;
    assignTarget(item.id);
    $('work').elements.mode.value = item.mode;
    updateControls();
    try {await display(item.review,version);}
    catch(error) { if (version===generation){client=null;fault(error);} }
    finally { if (version===generation){busy=false;updateControls();} }
  }
  function sync(data,current) {
    if (data.client) queued={...data.client, name:data.clientName};
    if (queued && data.reviewPending === false && queued.review.phase !== "done") queued = null;
    if (changing || !current) return;
    if (data.stream) {
      const prev=stream;
      stream=data.stream;
      if (!stream.active && prev.active) {
        revision++;
        clearImage();
        $('response').hidden = true;
        $('insight').textContent = '';
        if (stream.error) {
          source.value = target.value = '';
          queued = null;
          updateTarget();
        }
      } else if (stream.active && !prev.active) {
        if (![...source.options].some(o=>o.value===stream.id)) source.add(new Option(stream.title,stream.id));
        source.value=stream.id;
        $('fps').value=String(stream.fps);
        schedule();
      }
    }
    handsfree=!!data.handsfree;
    connected=!!data.mcp;
    renderGrants(data.grants || []);
    watcher=data.watch || {};
    if (watcher.result && watcher.result!==$('insight').textContent) {
      $('insight').textContent = watcher.result;
      $('response').hidden = false;
      $('responseTime').textContent = time(Date.now());
      if (speak && watcher.active && !handsfree && !busy && !pending)
        api('speak',{text:watcher.result.slice(0,500)}).catch(error=>message(error.message));
    }
    const issue = stream.error || watcher.error || '';
    if (issue!==lastIssue) {message(issue);lastIssue=issue;}
    if (Array.isArray(data.tasks)) {
      const key = JSON.stringify(data.tasks);
      if (taskKey!==key) {
        taskKey = key;
        $('entries').replaceChildren();
        for (const task of [...data.tasks].reverse()) remember(task);
      }
    }
    if (queued && !busy && !pending && !settings.open) {
      const next=queued;
      queued=null;
      incoming(next);
    }
    controls();
  }
  function resetTasks(){taskKey='';}
  return {windows,controls,show,sync,reset,resetTasks,assignTarget,get handsfree(){return handsfree;}};
})();

$('steer').onclick=()=>run(true,'steer');
$('switch').onclick=()=>run(true,'switch');
$('adjust').ontoggle=async ()=>{
  if (!$('adjust').open || !pending) return;
  const version=generation;
  $('switch').disabled=true;
  try {
    const {windows}=await api('windows');
    if (version!==generation) return;
    const select=$('newTarget');
    select.replaceChildren(new Option('Choose another window',''));
    for (const win of windows) if (win.id!==target.value)
      select.add(new Option(win.title+' · '+win.app,win.id));
    $('switch').disabled=false;
  } catch (error) {status(error.message,'error');}
};
$('wav').onclick=()=>{
  $('wav').focus();
  $('prefs').requestSubmit();
};
$('wavFile').onchange=async ()=>{
  const file=$('wavFile').files[0];
  $('wavFile').value='';
  if (!file || pending || busy || offline) return;
  const version=++generation;
  busy=true;
  updateControls();
  status('Transcribing with local Whisper…','busy');
  try {
    const result=await fetch('/api/wav',{method:'POST',credentials:'omit',redirect:'error',cache:'no-store',
      headers:{'Content-Type':'audio/wav','X-OpenDive':token,'X-Whisper-Endpoint':whisper},
      body:file, signal:AbortSignal.timeout(90000)});
    const out=await result.json();
    if (version!==generation) return;
    if (!result.ok || out.error) throw new Error(out.error || 'Unable to transcribe this file.');
    resetCard();
    goal.value=out.text;
    goal.focus();
    status('Review your transcript before submitting');
  } catch(error) {if(version===generation) fault(error);}
  finally {if(version===generation){busy=false;updateControls();}}
};
