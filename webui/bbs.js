'use strict';

(() => {
  const el=id=>document.getElementById(id);
  const api='/api/mailbox?admin=1';
  const boardNames=()=>data?[...new Set([...(data.boards||[]),...(data.posts||[]).map(p=>p.board)])].sort():[];
  let data=null, editing='', pending=false;
  const make=(tag,text,cls='')=>{
    const node=document.createElement(tag);node.textContent=text;node.className=cls;return node;
  };
  const button=(label,action,cls='')=>{
    const b=make('button',label,cls);b.type='button';b.onclick=action;return b;
  };
  function pane(name) {
    for(const [key,id] of [['mail','Mail'],['boards','Boards'],['station','Station']]){
      el('bbsAdmin'+id).hidden=key!==name;
      el('bbsPane'+id).classList.toggle('active',key===name);
      el('bbsPane'+id).setAttribute('aria-pressed',String(key===name));
    }
  }
  for(const [key,id] of [['mail','Mail'],['boards','Boards'],['station','Station']])
    el('bbsPane'+id).onclick=()=>pane(key);
  function enable(enabled) {
    for(const id of ['bbsNewMail','bbsNewPost','bbsNewBoard','bbsAdminInfo','bbsAdminNews','bbsSaveBoard','bbsSavePost','bbsSaveMail'])
      el(id).disabled=!enabled;
    for(const id of ['bbsAdminInfoForm','bbsAdminNewsForm'])
      for(const b of el(id).querySelectorAll('button')) b.disabled=!enabled;
  }
  async function load(fillProfile=true) {
    try {
      const r=await fetch(api,{cache:'no-store'});
      if(!r.ok) throw new Error(r.status===404?'Mailbox nicht aktiviert.':'Mailbox nicht erreichbar.');
      data=await r.json();enable(true);
      render(fillProfile);el('bbsAdminStatus').textContent='Mailbox verfügbar · '+new Date().toLocaleTimeString();return true;
    }catch(e){data=null;enable(false);el('bbsAdminStatus').textContent=e.message;el('bbsAdminItems').replaceChildren();el('bbsAdminPosts').replaceChildren();el('bbsBoardCards').replaceChildren();return false;}
  }
  function feedback(id,text='',kind='') {
    const node=el(id);node.textContent=text;node.className='bbs-feedback '+kind;
  }
  async function save(payload,formStatus='bbsBoardFeedback',paneStatus=formStatus) {
    if(pending||!data)return false;
    pending=true;
    for(const id of ['bbsSaveBoard','bbsSavePost','bbsSaveMail'])el(id).disabled=true;
    feedback(formStatus,'Speichere …','pending');
    if(paneStatus!==formStatus)feedback(paneStatus,'');
    let committed=false, responseReceived=false;
    try{
      const r=await fetch(api,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(payload)});
      responseReceived=true;
      if(!r.ok)throw new Error(await r.text()||'HTTP '+r.status);
      committed=true;
      const loaded=await load(false);
      const message=loaded?'Gespeichert ✓':'Gespeichert ✓ · Liste konnte nicht neu geladen werden. Bitte aktualisieren.';
      feedback(formStatus,message,loaded?'success':'pending');
      feedback(paneStatus,message,loaded?'success':'pending');
      el('bbsAdminStatus').textContent=message;
      if(typeof refreshMailboxAlerts==='function')refreshMailboxAlerts();
      return true;
    }catch(e){
      const message=committed?'Gespeichert, aber Aktualisierung fehlgeschlagen: '+e.message:responseReceived?'Nicht gespeichert: '+e.message:'Speicherstatus unbekannt: Verbindung unterbrochen. Bitte zuerst aktualisieren.';
      feedback(formStatus,message,'error');feedback(paneStatus,message,'error');
      el('bbsAdminStatus').textContent=message;return committed;
    }finally{
      pending=false;
      for(const id of ['bbsSaveBoard','bbsSavePost','bbsSaveMail'])el(id).disabled=!data;
    }
  }
  const timestamp=x=>new Date(x).toLocaleString();
  function render(profile) {
    const items=data.items||[],posts=data.posts||[];
    const boards=boardNames();
    el('bbsMailCount').textContent=items.filter(i=>!i.name).length;
    el('bbsFileCount').textContent=items.filter(i=>i.name).length;
    el('bbsBoardCount').textContent=boards.length;
    el('bbsPostCount').textContent=posts.length;
    const filter=el('bbsBoardFilter'), previous=filter.value;
    filter.replaceChildren(new Option('Alle Boards',''),...boards.map(b=>new Option(b,b)));
    filter.value=boards.includes(previous)?previous:'';
    const target=el('bbsPostBoard'), previousTarget=target.value;
    target.replaceChildren(...boards.map(b=>new Option(b,b)));
    target.value=boards.includes(previousTarget)?previousTarget:filter.value||boards[0]||'';
    el('bbsNewPost').disabled=!boards.length;
    if(profile){el('bbsAdminNews').value=data.news||'';el('bbsAdminInfo').value=data.info||'';}
    el('bbsAdminItems').replaceChildren(...items.slice().sort((a,b)=>Date.parse(b.time)-Date.parse(a.time)).map(item=>{
      const record=make('article','','bbs-record');
      const main=make('div','','bbs-record-main');
      main.append(make('small',item.from+(item.to?' → '+item.to:'')+' · '+timestamp(item.time),'bbs-meta'));
      main.append(make('strong',item.name||item.subject||'Nachricht'));
      if(item.name){
        const a=make('a','Datei herunterladen · '+item.size+' B');a.href='/api/mailbox?file='+encodeURIComponent(item.id);a.download=item.name;main.append(a);
      }else main.append(make('p',item.text||''));
      const actions=make('div','','bbs-record-actions');
      if(!item.seen) actions.append(button('Gelesen',async()=>{if(await save({action:'seen',id:item.id},'bbsMailStatus')) { if(typeof refreshMailboxAlerts==='function')refreshMailboxAlerts(); }}));
      if(!item.name)actions.append(button('Antworten',()=>openMail(item.from,'Re: '+(item.subject||'Nachricht'))));
      actions.append(button('Löschen',async()=>{if(confirm('Eintrag endgültig löschen?'))await save({action:'delete-item',id:item.id},'bbsMailStatus');},'bbs-danger'));
      record.append(main,actions);return record;
    }));
    if(!items.length)el('bbsAdminItems').append(make('p','Keine Nachrichten oder Dateien.','bbs-empty'));
    renderPosts();
  }
  function selectBoard(name) {
    el('bbsBoardFilter').value=name;
    renderPosts();
  }
  function renderBoardCards() {
    const selected=el('bbsBoardFilter').value, boards=boardNames();
    const counts=new Map();
    for(const post of data.posts||[])counts.set(post.board,(counts.get(post.board)||0)+1);
    el('bbsBoardCards').replaceChildren(...boards.map(name=>{
      const card=make('div','','bbs-board-card'+(selected===name?' selected':''));
      const open=button(name,()=>selectBoard(name),'bbs-board-open');
      open.append(make('small',(counts.get(name)||0)+' Beiträge'));
      open.setAttribute('aria-pressed',String(selected===name));
      const actions=make('div','','bbs-board-actions');
      actions.append(button('+ Beitrag',()=>{selectBoard(name);openPost();}));
      const remove=button('Löschen',async()=>{
        if(confirm('Leeres Board '+name+' löschen?'))await save({action:'delete-board',board:name});
      },'bbs-danger');
      remove.disabled=!!counts.get(name);
      remove.title=remove.disabled?'Zuerst Beiträge löschen oder verschieben':'Leeres Board löschen';
      actions.append(remove);card.append(open,actions);return card;
    }));
    if(!boards.length)el('bbsBoardCards').append(make('p','Noch keine Boards. Erstelle zuerst ein Board, zum Beispiel ALL.','bbs-empty'));
  }
  function renderPosts(){
    if(!data)return;
    renderBoardCards();
    const filter=el('bbsBoardFilter').value;
    const posts=(data.posts||[]).filter(p=>!filter||p.board===filter);
    el('bbsAdminPosts').replaceChildren(...posts.slice().reverse().map(post=>{
      const record=make('article','','bbs-record');
      const main=make('div','','bbs-record-main');
      main.append(make('small',post.board+' · '+timestamp(post.time),'bbs-meta'),make('strong',post.subject),make('p',post.text));
      const actions=make('div','','bbs-record-actions');
      actions.append(button('Bearbeiten',()=>openPost(post)),button('Löschen',async()=>{if(confirm('Öffentliches Bulletin löschen?'))await save({action:'delete-post',id:post.id});},'bbs-danger'));
      record.append(main,actions);return record;
    }));
    if(!posts.length)el('bbsAdminPosts').append(make('p','Noch keine öffentlichen Beiträge.','bbs-empty'));
  }
  function openMail(to='',subject=''){
    el('bbsTo').value=to;el('bbsSubject').value=Array.from(subject).slice(0,100).join('');el('bbsMessage').value='';
    feedback('bbsMailFeedback');el('bbsCompose').hidden=false;el('bbsTo').focus();
  }
  function openPost(post={}){
    if(!boardNames().length){feedback('bbsBoardFeedback','Bitte zuerst ein Board erstellen.','error');return;}
    editing=post.id||'';el('bbsPostBoard').value=post.board||el('bbsBoardFilter').value||boardNames()[0];
    feedback('bbsPostFeedback');
    el('bbsPostSubject').value=post.subject||'';el('bbsPostText').value=post.text||'';
    el('bbsPostForm').hidden=false;el('bbsPostSubject').focus();
  }
  el('bbsAdminRefresh').onclick=()=>load();
  el('bbsBoardFilter').onchange=renderPosts;
  el('bbsNewMail').onclick=()=>openMail();
  el('bbsCancelMail').onclick=()=>{el('bbsCompose').hidden=true;};
  el('bbsNewBoard').onclick=()=>{el('bbsBoardName').value='';feedback('bbsBoardFormFeedback');el('bbsBoardForm').hidden=false;el('bbsBoardName').focus();};
  el('bbsCancelBoard').onclick=()=>{el('bbsBoardForm').hidden=true;};
  el('bbsBoardForm').onsubmit=async e=>{
    e.preventDefault();
    const name=el('bbsBoardName').value.trim().toUpperCase();
    if(await save({action:'create-board',board:name},'bbsBoardFormFeedback','bbsBoardFeedback')){
      el('bbsBoardForm').hidden=true;
      if(data){selectBoard(name);feedback('bbsBoardFeedback','Board '+name+' gespeichert ✓','success');}
      el('bbsBoardFeedback').scrollIntoView?.({block:'nearest'});
    }
  };
  el('bbsNewPost').onclick=()=>openPost();
  el('bbsCancelPost').onclick=()=>{el('bbsPostForm').hidden=true;editing='';};
  el('bbsCompose').onsubmit=async e=>{
    e.preventDefault();
    if(await save({action:'message',to:el('bbsTo').value,subject:el('bbsSubject').value,text:el('bbsMessage').value},'bbsMailFeedback','bbsMailStatus')){el('bbsCompose').hidden=true;el('bbsMailStatus').scrollIntoView?.({block:'nearest'});}
  };
  el('bbsPostForm').onsubmit=async e=>{
    e.preventDefault();
    const board=el('bbsPostBoard').value;
    if(await save({action:'post',id:editing,board,subject:el('bbsPostSubject').value,text:el('bbsPostText').value},'bbsPostFeedback','bbsBoardFeedback')){el('bbsPostForm').hidden=true;if(data)selectBoard(board);el('bbsBoardFeedback').scrollIntoView?.({block:'nearest'});}
  };
  el('bbsAdminInfoForm').onsubmit=e=>{e.preventDefault();if(confirm('Öffentliche INFO speichern?'))save({action:'info',text:el('bbsAdminInfo').value});};
  el('bbsAdminNewsForm').onsubmit=e=>{e.preventDefault();if(confirm('NEWS für alle BBS-Besucher veröffentlichen?'))save({action:'news',text:el('bbsAdminNews').value});};
  enable(false);pane('mail');
})();
