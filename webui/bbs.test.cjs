const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');

function element(){
 const classes=new Set();
 return {children:[],textContent:'',value:'',hidden:false,disabled:false,
  append(...items){this.children.push(...items)},
  replaceChildren(...items){this.children=items},
  querySelectorAll(){return []},
  setAttribute(){},focus(){},
  classList:{toggle(name,on){if(on)classes.add(name);else classes.delete(name)}}
 };
}
test('sysop can load, send a stored message, publish a board and update NEWS',async()=>{
 const nodes={};
 const el=id=>nodes[id]||=(element());
 const calls=[];
 const state={items:[],posts:[],info:'Station ABC',news:'Welcome'};
 const ctx=vm.createContext({
  document:{getElementById:el,createElement:element},
  Option:class{constructor(text,value){this.text=text;this.value=value}},
  confirm:()=>true,
  async fetch(url,args){
   if(args?.method==='POST'){
    const v=JSON.parse(args.body);calls.push(v);
    if(v.action==='post')state.posts.push({...v,id:'post-test',time:'2026-12-29T00:00:00Z'});
    if(v.action==='message')state.items.push({...v,id:'item-test',from:'TEST-1',time:'2026-12-29T00:00:00Z'});
    if(v.action==='news')state.news=v.text;
   }
   return {ok:true,json:async()=>structuredClone(state)};
  }
 });
 vm.runInContext(fs.readFileSync(__dirname+'/bbs.js','utf8'),ctx);
 await el('bbsAdminRefresh').onclick();
 assert.equal(el('bbsAdminNews').value,'Welcome');
 assert.equal(el('bbsAdminInfo').value,'Station ABC');
 el('bbsNewMail').onclick();
 el('bbsTo').value='TEST-2';
 el('bbsSubject').value='Testing';
 el('bbsMessage').value='Hello';
 await el('bbsCompose').onsubmit({preventDefault(){}});
 assert.equal(calls.at(-1).action,'message');
 assert.equal(el('bbsMailCount').textContent,1);
 el('bbsPaneBoards').onclick();
 assert(!el('bbsAdminBoards').hidden && el('bbsAdminMail').hidden);
 el('bbsNewPost').onclick();
 el('bbsPostBoard').value='GENERAL';
 el('bbsPostSubject').value='Club meeting';
 el('bbsPostText').value='Tonight';
 await el('bbsPostForm').onsubmit({preventDefault(){}});
 assert.equal(calls.at(-1).action,'post');
 assert.equal(el('bbsPostCount').textContent,1);
 assert.equal(el('bbsBoardCount').textContent,1);
});
