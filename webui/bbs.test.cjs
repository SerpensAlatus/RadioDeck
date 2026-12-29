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
 const state={items:[],boards:[],posts:[],info:'Station ABC',news:'Welcome'};
 const ctx=vm.createContext({
  document:{getElementById:el,createElement:element},
  Option:class{constructor(text,value){this.text=text;this.value=value}},
  confirm:()=>true,
  async fetch(url,args){
   if(args?.method==='POST'){
    const v=JSON.parse(args.body);calls.push(v);
    if(v.action==='create-board')state.boards.push(v.board);
    if(v.action==='post' && v.subject==='FAIL')return {ok:false,status:400,text:async()=> 'Test storage error'};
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
 el('bbsNewBoard').onclick();
 el('bbsBoardName').value='all';
 await el('bbsBoardForm').onsubmit({preventDefault(){}});
 assert.equal(el('bbsBoardCount').textContent,1);
 assert.equal(el('bbsBoardFilter').value,'ALL');
 assert(el('bbsBoardFeedback').textContent.includes('gespeichert'));
 assert.equal(el('bbsBoardCards').children.length,1);
 el('bbsNewPost').onclick();
 el('bbsPostBoard').value='ALL';
 el('bbsPostSubject').value='FAIL';
 el('bbsPostText').value='Do not lose this draft';
 await el('bbsPostForm').onsubmit({preventDefault(){}});
 assert.equal(el('bbsPostForm').hidden,false);
 assert.equal(el('bbsPostText').value,'Do not lose this draft');
 assert(el('bbsPostFeedback').textContent.includes('Test storage error'));
 el('bbsPostBoard').value='ALL';
 el('bbsPostSubject').value='Club meeting';
 el('bbsPostText').value='Tonight';
 await el('bbsPostForm').onsubmit({preventDefault(){}});
 assert.equal(calls.at(-1).action,'post');
 assert.equal(el('bbsPostCount').textContent,1);
 assert(el('bbsBoardFeedback').textContent.includes('Gespeichert'));
 assert(el('bbsPostForm').hidden);
 assert.equal(el('bbsBoardCount').textContent,1);
});
