'use strict';

(() => {
  const el=id=>document.getElementById(id);
  const api='/api/mailbox?admin=1';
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
    for(const id of ['bbsNewMail','bbsNewPost','bbsAdminInfo','bbsAdminNews'])
      el(id).disabled=!enabled;
    for(const id of ['bbsAdminInfoForm','bbsAdminNewsForm'])
      for(const b of el(id).querySelectorAll('button')) b.disabled=!enabled;
  }
  async function load(fillProfile=true) {
    try {
      const r=await fetch(api,{cache:'no-store'});
      if(!r.ok) throw new Error(r.status===404?'Mailbox nicht aktiviert.':'Mailbox nicht erreichbar.');
      data=await r.json();enable(true);
      render(fillProfile);el('bbsAdminStatus').textContent='Mailbox verfügbar · '+new Date().toLocaleTimeString();
    }catch(e){data=null;enable(false);el('bbsAdminStatus').textContent=e.message;el('bbsAdminItems').replaceChildren();el('bbsAdminPosts').replaceChildren();}
  }
  async function save(payload) {
    if(pending||!data)return false;
    pending=true;
    try{
      const r=await fetch(api,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(payload)});
      if(!r.ok)throw new Error(await r.text());
      await load(false);
      if(!data)return false;
      el('bbsAdminStatus').textContent='Änderung gespeichert.';if(typeof refreshMailboxAlerts==='function')refreshMailboxAlerts();return true;
    }catch(e){el('bbsAdminStatus').textContent=e.message;return false;}
    finally{pending=false;}
  }
  const timestamp=x=>new Date(x).toLocaleString();
  function render(profile) {
    const items=data.items||[],posts=data.posts||[];
    const boards=[...new Set(posts.map(p=>p.board))].sort();
    el('bbsMailCount').textContent=items.filter(i=>!i.name).length;
    el('bbsFileCount').textContent=items.filter(i=>i.name).length;
    el('bbsBoardCount').textContent=boards.length;
    el('bbsPostCount').textContent=posts.length;
    const filter=el('bbsBoardFilter'), previous=filter.value;
    filter.replaceChildren(new Option('Alle Boards',''),...boards.map(b=>new Option(b,b)));
    filter.value=boards.includes(previous)?previous:'';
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
      if(!item.seen) actions.append(button('Gelesen',async()=>{if(await save({action:'seen',id:item.id})) { if(typeof refreshMailboxAlerts==='function')refreshMailboxAlerts(); }}));
      if(!item.name)actions.append(button('Antworten',()=>openMail(item.from,'Re: '+(item.subject||'Nachricht'))));
      actions.append(button('Löschen',async()=>{if(confirm('Eintrag endgültig löschen?'))await save({action:'delete-item',id:item.id});},'bbs-danger'));
      record.append(main,actions);return record;
    }));
    if(!items.length)el('bbsAdminItems').append(make('p','Keine Nachrichten oder Dateien.','bbs-empty'));
    renderPosts();
  }
  function renderPosts(){
    if(!data)return;
    const filter=el('bbsBoardFilter').value;
    const posts=data.posts.filter(p=>!filter||p.board===filter);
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
    el('bbsTo').value=to;el('bbsSubject').value=subject.slice(0,60);el('bbsMessage').value='';
    el('bbsCompose').hidden=false;el('bbsTo').focus();
  }
  function openPost(post={}){
    editing=post.id||'';el('bbsPostBoard').value=post.board||el('bbsBoardFilter').value||'GENERAL';
    el('bbsPostSubject').value=post.subject||'';el('bbsPostText').value=post.text||'';
    el('bbsPostForm').hidden=false;el('bbsPostSubject').focus();
  }
  el('bbsAdminRefresh').onclick=()=>load();
  el('bbsBoardFilter').onchange=renderPosts;
  el('bbsNewMail').onclick=()=>openMail();
  el('bbsCancelMail').onclick=()=>{el('bbsCompose').hidden=true;};
  el('bbsNewPost').onclick=()=>openPost();
  el('bbsCancelPost').onclick=()=>{el('bbsPostForm').hidden=true;editing='';};
  el('bbsCompose').onsubmit=async e=>{
    e.preventDefault();
    if(await save({action:'message',to:el('bbsTo').value,subject:el('bbsSubject').value,text:el('bbsMessage').value}))el('bbsCompose').hidden=true;
  };
  el('bbsPostForm').onsubmit=async e=>{
    e.preventDefault();
    if(await save({action:'post',id:editing,board:el('bbsPostBoard').value,subject:el('bbsPostSubject').value,text:el('bbsPostText').value}))el('bbsPostForm').hidden=true;
  };
  el('bbsAdminInfoForm').onsubmit=e=>{e.preventDefault();if(confirm('Öffentliche INFO speichern?'))save({action:'info',text:el('bbsAdminInfo').value});};
  el('bbsAdminNewsForm').onsubmit=e=>{e.preventDefault();if(confirm('NEWS für alle BBS-Besucher veröffentlichen?'))save({action:'news',text:el('bbsAdminNews').value});};
  enable(false);pane('mail');
})();
