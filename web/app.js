'use strict';
const $=id=>document.getElementById(id);
const auth=location.hash.slice(1)||sessionStorage.getItem('session');
if(auth){sessionStorage.setItem('session',auth);history.replaceState(null,'',location.pathname)}
let page='home',group='all',state,rowsByID=new Map(),selected=new Set(),key='',timer,poll,operation=false;
const modal=$('modal');
const fmt=n=>Number(n.toFixed(2)).toLocaleString('en-US',{maximumFractionDigits:2});
const groups={all:'智能推荐',cache:'应用缓存',ai:'AI 工具',worktree:'工作树',deps:'项目依赖',docker:'Docker'};
const textRisk={low:'低风险',review:'建议复核',keep:'建议保留'};
const sum=(list,key)=>list.reduce((total,item)=>total+item[key],0);
const canMove=item=>item.action==='trash'&&['low','review'].includes(item.risk)&&!item.active&&['safe','deep','manual'].includes(item.profile);
let refreshVersion=0,startingBatch=false,followingBatch=false,observedCloud=false,batchNote='';
function when(item){
 if(!(item.modified>0))return '—';
 const day=date=>Date.UTC(date.getFullYear(),date.getMonth(),date.getDate());
 const age=(day(new Date())-day(new Date(item.modified*1000)))/86400000;
 return age<0?dateTime(item.modified):age===0?'今天':age===1?'昨天':age+' 天前'
}
const dateTime=seconds=>new Date(seconds*1000).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false});
const projectItem=item=>item.group==='worktree'||(item.group==='deps'&&item.path.endsWith('/node_modules'));
function localUse(item){
 const info=item.context||{},source=item.source||info.source||'目录类型';
 const purpose=item.purpose||info.purpose||'用途待确认';
 const evidence=[source,info.source,info.purpose,purpose].join(' ');
 const unknown=/未能确认|待确认|用途不明|用途不明确|未知|不能确定|未找到可核实/.test(evidence);
 const inferred=projectItem(item)&&!unknown&&/推断|参考|推测/.test(evidence);
 const marker=unknown?'待确认':inferred?'推测':'';
 return {source,purpose,marker}
}
function labels(item){
 if(!projectItem(item)||!item.size)return item.name;
 const {purpose}=localUse(item);
 const project=item.project||(item.group==='deps'?item.path.split('/').at(-3):'');
 return [project,purpose].filter(Boolean).join(' · ')
}
function activityNote(item){
 const active=item.active||'';
 if(!/近三天|近 72 小时/.test(active))return active;
 const info=item.context||{},age=Math.floor(Date.now()/1000)-info.lastActive;
 return info.threads>0&&info.lastActive>0&&age>=0&&age<72*3600?active:'上次扫描时已受保护。请重新扫描确认会话状态。'
}
const modelNames={apple:'Apple 端侧模型',qwen:'本机 Qwen',minimax:'MiniMax'};
const validAI=item=>!!(item.ai&&Object.hasOwn(modelNames,item.provider));
const summary=item=>validAI(item)?item.ai:(item.impact||item.reason);
const lineFor=item=>summary(item)||item.active;
const trees=()=>state.items.filter(item=>item.group==='worktree'&&item.branch);
const fromCodex=item=>item.group==='worktree'&&item.origin==='Codex';
const cloudBusy=()=>state?.analyzing&&(state.model==='minimax'||(followingBatch&&!observedCloud&&!state.cloudError));
const analysisStatus=()=>cloudBusy()?'MiniMax 正在批量总结':state.analyzing?'本机正在生成摘要':'';
let codexOnly=false;
function userHome(){return state?.home||''}
function targetAt(path){return state?.items.find(item=>item.path===path&&item.group!=='docker')}
function openTarget(path){const item=targetAt(path);if(item)detail(item.id);else toast('目标已变化，请重新扫描')}
function short(path){return path?.startsWith(userHome()+'/')?'~'+path.slice(userHome().length):path}
function esc(str){return String(str??'').replace(/[&<>"']/g,ch=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]))}
function size(n){
 if(!n)return '0 B';
 const power=Math.max(0,Math.min(4,Math.floor(Math.log(n)/Math.log(1000))));
 return fmt(n/1000**power)+' '+['B','KB','MB','GB','TB'][power]
}
function toast(msg){
 clearTimeout(timer);$('toast').hidden=false;$('toast').textContent=msg;
 timer=setTimeout(()=>$('toast').hidden=true,4200)
}
async function api(route,body){
 const res=await fetch(route,{method:body?'POST':'GET',headers:{'Content-Type':'application/json','X-Kuri':auth},body:body?JSON.stringify(body):undefined,cache:'no-store'});
 if(res.status===404)throw Error('会话已失效，请重启栗子');
 const data=await res.json();
 if(!res.ok)throw Error(data.error||'请求失败');
 return data;
}
function render(id,html){
 const target=$(id);
 if(target.__html===html)return;
 target.innerHTML=target.__html=html
}
function setText(node,value){
 if(node&&node.textContent!==value)node.textContent=value
}
function switchPage(next,path){
 if(!state)return;
 if(page==='map'&&next!=='map')window.kuriMap.close();
 page=next;
 for(const button of document.querySelectorAll('[data-page]')){
  const isActive=button.dataset.page===next;
  button.classList.toggle('active',isActive);button.setAttribute('aria-pressed',isActive);
  $(button.dataset.page+'Page').hidden=!isActive
 }
 if(page==='map')window.kuriMap.open(path);
 if(page==='log')historyView();
}
function gauge(){
 const used=state.capacity?1-state.free/state.capacity:0;
 $('free').textContent=size(state.free);$('total').textContent=size(state.capacity);
 $('percent').textContent=Math.round(100*used)+'%';
 const parts=[];
 for(let index=0;index<58;index++){
  const progress=index/57;
  const angle=(180+180*progress)*Math.PI/180;
  const active=progress<used;
  const move=(radius)=>[(112+Math.cos(angle)*radius).toFixed(2),(112+Math.sin(angle)*radius).toFixed(2)];
  const color=active?'hsl('+(258+progress*138)+' '+(74+progress*22)+'% '+(74-progress*7)+'%)':'#41434f';
  parts.push('<path d="M'+move(84)+' L'+move(105)+'" stroke="'+color+'" stroke-linecap="round" stroke-width="3.25"/>')
 }
 render('gauge',parts.join(''))
}
function badge(item){
 if(item.active)return '<span class="badge keep" title="'+esc(activityNote(item))+'">已保护</span>';
 const title=item.risk==='review'&&item.group==='worktree'?'待核对':textRisk[item.risk];
 return '<span class="badge '+item.risk+'">'+title+'</span>'
}
function picked(){return [...selected].map(id=>rowsByID.get(id)).filter(item=>item&&canMove(item))}
function low(){return state.items.filter(item=>item.profile==='safe'&&canMove(item)&&item.private>0)}
function deep(){return state.items.filter(item=>['safe','deep'].includes(item.profile)&&canMove(item)&&item.private>0)}
function preset(items){
 if(state.scanning||operation||!items.length)return;
 selected=new Set(items.map(item=>item.id));
 selection();table();plan(false)
}
function selection(){
 const list=picked(), safe=low(),wide=deep();
 $('picked').textContent=list.length;
 $('gains').textContent=size(sum(list,'private'));
 $('clear').classList.toggle('on',!!list.length);
 $('clear').disabled=!list.length;
 $('clear').title='清空选择';$('clear').setAttribute('aria-label','清空选择');
 $('plan').disabled=!list.length;$('clean').disabled=!list.length||state.scanning||operation||state.busy;
 $('clean').title=state.scanning?'扫描结束后可复核清理':'逐项确认后移至废纸篓';
 $('choose').disabled=!safe.length||operation||state.scanning;
 $('deep').disabled=!wide.length||operation||state.scanning;
 $('deep').querySelector('span').textContent='预览深度方案'+(wide.length&&!state.scanning?' · '+wide.length:'');
 $('choose').querySelector('span').textContent='稳妥方案'+(safe.length&&!state.scanning?' · '+size(sum(safe,'private')):'');
 $('choose').title='只预览近期未修改的低风险缓存';
 $('deep').title='预览可重建缓存和闲置项目依赖，保留使用中的目录';
 setText($('analysis'),state.analyzing?'正在总结…':'本机分析');
}
function paint(){
 gauge();
 const usable=deep();
 const amount=size(sum(usable,'private')).split(' ');
 render('reclaim',state.scanning?'扫描中<small> …</small>':amount[0]+' <small>'+amount[1]+'</small>');
 const reviewed=usable.filter(validAI).length;
 setText($('sub'),state.scanning?'正在检查磁盘占用与 Git 状态':state.error||(!state.activityComplete?'占用检测不完整，已暂停批量推荐':(analysisStatus()||(reviewed?'AI 已总结 '+reviewed+' 项清理目标':'本地规则已完成评估'))+'　·　'+state.items.filter(item=>item.profile==='blocked').length+' 项受保护'));
 $('line').hidden=!state.scanning;
 $('scan').querySelector('span').textContent=state.scanning?'停止扫描':'重新扫描';
 $('scan').classList.toggle('spin',state.scanning);$('scan').disabled=operation||state.busy;
 $('scan').title=state.scanning?'停止当前扫描':(state.finished?'上次完成于 '+dateTime(state.finished)+'。':'')+'按住 Option 点击以全量扫描';
 selection();
 table();
 if(modal.open)syncDialog();
 if(page==='log')historyView()
}
function priority(item){
 if(item.active||item.risk==='keep')return -1e3+Math.log2(1+item.size);
 const actual=item.group==='docker'?item.size:item.private;
 const weight=Math.log2(1+actual/1e6);
 const bonus=canMove(item)?12:0;
 return item.score*.42+weight*4.5+bonus+(item.risk==='low'?9:0)-(item.group==='deps'&&item.private<20e6?35:0)
}
// Keep existing row and checkbox nodes while summaries are arriving.
function renderRows(list){
 const box=$('rows');
 if(!list.length){
  render('rows','<div class="emptymsg">'+(state.scanning?'正在读取本机目录…':'当前没有匹配的项目')+'</div>');
  return
 }
 box.__html=null;
 const existing=new Map(Array.from(box.children,node=>[node.dataset.id,node]));
 let cursor=box.firstElementChild;
 for(const item of list){
  let row=existing.get(item.id);
  const fixed=JSON.stringify([item.name,item.path,item.active,item.reason,item.risk,item.size,item.private,item.unknown,item.group,item.branch,item.icon,item.origin,item.project,item.purpose,item.source,item.context?.source,item.context?.purpose,when(item),state.scanning,canMove(item),selected.has(item.id)]);
  if(!row||row.__fixed!==fixed){
   const focus=row?.contains(document.activeElement),pick=focus&&document.activeElement.hasAttribute('data-select');
   const template=document.createElement('template');
   template.innerHTML=rowHTML(item);
   const next=template.content.firstElementChild;
   next.__fixed=fixed;
   if(row){
    if(cursor===row)cursor=next;
    row.replaceWith(next);
    if(focus)((pick&&next.querySelector('[data-select]'))||next).focus({preventScroll:true})
   }
   row=next
  }
  if(row!==cursor)box.insertBefore(row,cursor);
  cursor=row.nextElementSibling;
  existing.delete(item.id);
  const brief=lineFor(item)||short(item.path);
  if(row.__text!==brief||row.__provider!==item.provider||row.__method!==item.method){
   row.__text=brief;row.__provider=item.provider;row.__method=item.method;
   const tag=row.querySelector('.aiTag');
   tag.hidden=!validAI(item);tag.title=aiLabel(item);
   setText(row.querySelector('.brief>span'),brief)
  }
 }
 for(const node of existing.values())node.remove()
}
function table(){
 const search=$('query').value.trim().toLowerCase(),sort=$('sort').value;
 const cmp={smart:(a,b)=>priority(b)-priority(a),old:(a,b)=>(a.modified||Infinity)-(b.modified||Infinity),size:(a,b)=>b.size-a.size,gain:(a,b)=>(canMove(b)?b.private:0)-(canMove(a)?a.private:0)}[sort];
 const list=state.items.filter(item=>(group==='all'||item.group===group)&&!(group==='worktree'&&codexOnly&&!fromCodex(item))&&(!search||[item.name,item.path,item.branch,item.reason,item.origin,item.purpose,item.ai,item.context?.subject].join(' ').toLowerCase().includes(search))).sort((a,b)=>cmp(a,b)||b.private-a.private||a.id.localeCompare(b.id));
 $('contextBar').hidden=group!=='worktree';
 if(group==='worktree'){
  const real=list.filter(it=>it.branch);
  render('contextBar','<button id="codexOnly" aria-pressed="'+codexOnly+'">'+ico('codex')+' 只看 Codex</button><span>'+real.length+' 棵工作树　·　'+real.filter(item=>item.risk==='review'&&!item.active).length+' 棵待核对　·　'+real.filter(item=>item.changed||item.untracked).length+' 棵有改动</span><span class="spacer"></span>点击查看任务来源与清理影响');
 }
 $('dockerNote').hidden=group!=='docker';
 $('dockerSummary').textContent=state.docker;
 renderRows(list)
}
function rowHTML(item){
  const on=selected.has(item.id),eligible=canMove(item);
  const label=labels(item);
  const icon=eligible?'<button class="pick '+(on?'on':'')+'" data-select="'+item.id+'" aria-label="选择 '+esc(label)+'" aria-pressed="'+on+'" '+(state.scanning?'disabled':'')+'>'+(on?ico('check'):'')+'</button>':'<span class="hint" title="仅供检查">'+ico('guard')+'</span>';
  const marker=localUse(item).marker;
  const tag=marker?'<em class="guess">'+marker+'</em>':'';
  const treeID=item.group==='worktree'&&item.branch?'<em class="treeID">'+esc(treeName(item))+'</em>':'';
  return '<div role="button" tabindex="0" class="cols row '+(on?'chosen':'')+'" data-id="'+item.id+'" title="'+esc(short(item.path)+' · '+(activityNote(item)||item.reason))+'">'+icon+
  '<span class="name">'+appIcon(item.icon)+'<span class="nametext"><strong>'+treeID+tag+esc(label)+'</strong><small class="brief"><b class="aiTag">'+ico('spark')+' AI</b><span></span></small></span></span>'+
  '<span class="ago">'+when(item)+'</span>'+badge(item)+'<span class="alloc">'+size(item.size)+'</span><span class="save '+(!eligible||!item.private?'zero':'')+'">'+(item.group!=='docker'&&item.size&&!item.unknown?size(item.private):'—')+'</span><span class="right">'+ico('next')+'</span></div>'
}
async function refresh(){
 clearTimeout(poll);
 const version=++refreshVersion;
 try{
  const next=await api('/api/state');
  if(version!==refreshVersion)return;
  state=next;
  if(cloudBusy()){
   followingBatch=true;
   if(state.model==='minimax')observedCloud=true
  }
  else if(followingBatch&&!startingBatch){
   followingBatch=false;observedCloud=false;
   batchNote=state.cloudError||'批量总结已结束，当前有 '+state.items.filter(item=>validAI(item)&&item.provider==='minimax').length+' 项 MiniMax 摘要。';
   if(!$('batchStatus')||!modal.open)toast(batchNote)
  }
  rowsByID=new Map(state.items.map(item=>[item.id,item]));
  selected=new Set(picked().map(item=>item.id));
  paint()
 }catch(error){if(version===refreshVersion)toast(error.message)}
 if(version===refreshVersion)poll=setTimeout(refresh,state?.scanning||state?.analyzing||followingBatch?850:9000);
}
function toggle(id){
 if(selected.has(id))selected.delete(id);
 else if(canMove(rowsByID.get(id)))selected.add(id);
 selection();table()
}
function show(title,body,buttons=[]){
 modal.classList.remove('wide');
 $('modalHead').querySelector('h2').textContent=title;
 $('modalBody').innerHTML=body;
 $('modalFoot').replaceChildren();
 for(const [name,action,style='mini',icon] of buttons){
  const button=document.createElement('button');button.className=style;
  button.innerHTML=(icon?ico(icon):'')+esc(name);
  button.onclick=async()=>{try{await action()}catch(err){feedback(err.message)}};
  $('modalFoot').append(button)
 }
 if(!modal.open)modal.showModal();
 $('modalBody').scrollTop=0
}
function feedback(text){
 if(!modal.open){toast(text);return}
 let note=$('feedback');
 if(!note){note=document.createElement('p');note.id='feedback';note.className='confirmtext';$('modalBody').append(note)}
 note.textContent=text;note.scrollIntoView({block:'nearest'})
}
function closeDialog(){modal.close()}
function treeName(item){
 const name=item.path.split('/').at(-2)||'';
 return item.origin==='Codex'?'Codex · '+name:item.origin||'Git'
}
function aiLabel(item){
 return validAI(item)?modelNames[item.provider]+(item.method==='extractive'?' · AI 摘选':' · AI 生成'):'本地规则'
}
function summaryPanel(item,review=false){
 return '<div class="ai" data-live="'+esc(item.id)+'"><div class="aihead">'+ico('spark')+'<span data-label>'+esc(aiLabel(item))+'</span>'+
  (review?'<span class="spacer"></span><button class="mini" id="ask">'+(key?'发送并复核':'云端复核设置')+'</button>':'')+
  '</div><p data-summary'+(review?' id="opinion"':'')+'>'+esc(summary(item))+'</p></div>'
}
function localFacts(item){
 const {purpose,source,marker}=localUse(item);
 const project=item.project&&projectItem(item)?item.project+' · ':'';
 return '<div class="localFacts"><div><b>本机用途</b>'+(marker?'<em class="guess">'+marker+'</em>':'')+esc(project+purpose)+'</div>'+
  '<div><b>判断依据</b>'+esc(source)+'</div>'+
  (item.impact?'<div><b>清理影响</b>'+esc(item.impact)+'</div>':'')+'</div>'
}
function coverage(){
 const nonempty=state.items.filter(item=>item.size>0);
 const cloud=nonempty.filter(item=>validAI(item)&&item.provider==='minimax');
 const local=nonempty.filter(item=>validAI(item)&&item.provider!=='minimax');
 const qwen=local.filter(item=>item.provider==='qwen').length;
 const picked=local.filter(item=>item.method==='extractive').length;
 const covered=cloud.length+local.length;
 return '<div class="aihead">'+ico('spark')+' 非空项目 · '+covered+' / '+nonempty.length+' 项有 AI 摘要</div>'+
  '<div class="sourceCounts"><span>MiniMax <b>'+cloud.length+'</b></span><span>本机 AI <b>'+local.length+'</b></span><span>本地规则 <b>'+(nonempty.length-covered)+'</b></span></div>'+
  '<p>本机 Qwen '+qwen+' 项、Apple '+(local.length-qwen)+' 项。共 '+(local.length-picked)+' 项本机生成，'+picked+' 项本机评分摘选。'+
  (state.analyzing?analysisStatus()+'。':'')+'</p>'+
  (state.cloudError&&!cloudBusy()?'<p class="confirmtext">'+esc(state.cloudError)+'</p>':'')
}
// Update only the live text. A cloud review, keyboard focus, active selection
// and consent checkbox must survive changes in other summaries.
function syncDialog(){
 const body=$('modalBody');
 if(!body.querySelector('[data-live],#coverage,#batchStatus'))return;
 const scroll=body.scrollTop;
 const live=body.querySelectorAll('[data-live]');
 let count=0;
 for(const block of live){
  const item=rowsByID.get(block.dataset.live);
  if(!item)continue;
  setText(block.querySelector('[data-label]'),aiLabel(item));
  setText(block.querySelector('[data-summary]'),summary(item));
  if(validAI(item))count++
 }
 setText($('planCoverage'),count?'AI 已总结 '+count+' 项':'本机分析');
 if($('coverage'))render('coverage',coverage());
 if($('batchStatus'))syncBatch();
 if(body.scrollTop!==scroll)body.scrollTop=scroll
}
function analysisView(){
 const all=state.items;
 const candidates=deep();
 const largest=[...candidates].sort((a,b)=>b.private-a.private)[0];
 const projects=trees(),codex=projects.filter(fromCodex);
 const deps=all.filter(it=>it.group==='deps'&&it.path.endsWith('/node_modules'));
 const kpis=[['稳妥方案',low()],['深度方案',candidates],['使用中或关联活跃会话',all.filter(it=>it.active&&it.action==='trash')]];
 const top=largest?'其中 '+esc(largest.name)+' 占 '+size(largest.private)+'，'+esc(largest.impact)+'。':'';
 const risk=projects.filter(it=>it.changed||it.untracked);
 const memo=projects.filter(it=>it.context?.threads>0);
 show('本机分析','<div class="summary">'+kpis.map(([label,items])=>'<div><span>'+label+'</span><b>'+size(sum(items,'private'))+'</b></div>').join('')+'</div>'+
  '<div class="ai" id="coverage">'+coverage()+'</div>'+
  '<h3>先看大额可重建项目</h3><p>深度方案包含稳妥方案。'+top+' 清理不会自动执行。</p>'+
  '<h3>工作树里也有独立的数据</h3><p>共有 '+projects.length+' 棵工作树，'+risk.length+' 棵有未提交或未跟踪内容。'+codex.length+' 棵来自 Codex 工作目录。全部工作树中，'+memo.length+' 棵匹配到 Codex 会话，'+(projects.length-memo.length)+' 棵未关联。未关联不代表闲置。</p>'+
  '<h3>共享依赖容易高估</h3><p>'+deps.length+' 个依赖目录合计 '+size(sum(deps,'size'))+'，独占 '+size(sum(deps,'private'))+'。工作树的总占用已经包含这些子项，深度方案只累计可重建的独占部分。</p>'+
  '<h3>最近一次扫描</h3><p>'+(state.finished?dateTime(state.finished)+' · '+fmt((state.durationMs||0)/1000)+' 秒 · 复用 '+(state.reused||0)+' 项。':'首次扫描中。')+esc(state.docker)+'。按住 Option 点重新扫描可强制全量检查。</p>',[['返回',closeDialog],['查看工作树',()=>{closeDialog();$('query').value='';$('groups').querySelector('[data-group="worktree"]').click()},'mini','git']])
}
function contextPanel(item){
 const info=item.context||{};
 const pieces=(item.parts||[]).filter(it=>it.size);
 const changes=(item.changed||0)+(item.untracked||0);
 const delta=Math.floor(Date.now()/1000)-info.lastActive;
 const recent=info.lastActive>0&&delta>=0&&delta<72*3600;
 const timestamp=info.lastActive>0?'最近活动 '+dateTime(info.lastActive)+(recent?'（近 72 小时）':''):'最近活动时间未知';
 const session=info.threads>0?'已关联 '+info.threads+' 个 Codex 会话，'+timestamp+(info.pinned?' · 有置顶会话':''):'未关联到 Codex 会话，不能据此判断是否闲置。';
 return '<div class="contextText">'+localFacts(item)+
  (item.branch?'<p>分支　'+esc(item.branch)+(info.commit?'　·　'+esc(info.commit):'')+'</p>':'')+
  (projectItem(item)&&item.size?'<p>'+esc(session)+'</p>':'')+
  (changes?'<p class="confirmtext">已修改 '+(item.changed||0)+' 项　·　未跟踪 '+(item.untracked||0)+' 项</p>':'')+
  (pieces.length?'<h3>主要内容</h3>'+pieces.map(piece=>'<div class="piece"><span>'+esc(piece.name)+'</span><span>'+size(piece.size)+'</span><span>独占 '+size(piece.private)+'</span></div>').join(''):'')+'</div>'
}
function syncBatch(){
 const btn=$('summarize'),status=$('batchStatus');
 if(!btn||!modal.open)return;
 const pending=startingBatch||cloudBusy()||followingBatch;
 btn.disabled=pending||state.scanning||state.busy||!state.items.length||$('apiKey').value.trim().length<8;
 setText(btn,pending?'总结中…':'批量总结');
 const error=!pending&&state.cloudError;
 status.classList.toggle('confirmtext',!!error);
 setText(status,pending?'MiniMax 正在批量总结，可关闭设置查看进度。':error||batchNote||
  (state.scanning?'扫描完成后可开始批量总结。':state.analyzing?'开始批量总结后将暂停本机生成。':'批量总结会调用 MiniMax 国内站，按实际用量计费。'))
}
async function summarize(){
 if($('summarize').disabled)return;
 const field=$('apiKey'),value=field.value.trim();
 if(!value||/\s/.test(value)||value.length>4096)return feedback('请输入有效的个人密钥');
 startingBatch=true;batchNote='';syncBatch();
 try{
  await api('/api/summarize',{key:value});
  if(field.value.trim()===value)field.value='';
  followingBatch=true
 }catch(error){
  if(modal.open&&$('apiKey')===field)feedback(error.message);else toast(error.message);
  return
 }finally{startingBatch=false;syncBatch()}
 await refresh()
}
function settings(next){
 show('AI 总结设置','<div class="ai"><div class="aihead">'+ico('guard')+' 新增摘要默认在本机生成</div><p>已生成的摘要从本机缓存读取。新增项目优先使用本机 Qwen。无法使用时保留本地说明。AI 不会更改保护规则或勾选项目。</p></div>'+
  '<h3>MiniMax-M4 · 可选云端分析</h3><p>点击「批量总结」或详情页的「发送并复核」才会请求云端，可能产生费用。仅发送通用用途标签、目录占用区间和独占空间区间，不含路径、文件名、项目、分支或会话信息。</p>'+
  '<div class="keyRow"><input aria-label="MiniMax 个人密钥" id="apiKey" type="password" autocomplete="off" placeholder="输入个人 API Key"><button id="summarize" class="gold" disabled>批量总结</button></div>'+
  '<p id="batchStatus" role="status"></p><p>批量总结仅使用这次输入的密钥。如需单项复核，可为当前窗口暂存密钥，退出后失效。</p>',[
  ['取消',closeDialog],['清除密钥',()=>{key='';closeDialog();toast('本次会话密钥已清除')}],
  ['用于单项复核',()=>{const value=$('apiKey').value.trim();if(value.length<8||value.length>4096||/\s/.test(value))return feedback('请输入有效的个人密钥');key=value;$('apiKey').value='';closeDialog();if(next)next();else toast('当前窗口已配置 AI 复核')},'mini']
 ]);
 $('apiKey').oninput=syncBatch;
 $('summarize').onclick=summarize;
 syncBatch()
}
function explain(){
 show('如何判断可释放空间','<h3>目录占用与独占空间</h3><p>macOS 的 APFS 允许多个目录共享数据块。栗子仅累加方案内项目的独占字节。共享块、未知量、整个工作树和 Docker 内部用量不计入。</p><h3>稳妥和深度</h3><p>稳妥方案包含至少 7 天未修改的低风险缓存。深度方案额外列出近期可重建缓存和至少 7 天未改动、独占不少于 10 MB 的项目依赖。进程占用项会受保护。系统检查可能遗漏短时或后台活动，执行前请关闭相关应用。</p><h3>移到废纸篓后</h3><p>清空废纸篓才会真正释放空间。请先确认软件和项目工作正常。清理后应用可能重新创建缓存。</p><p>扫描范围为当前用户的常见开发目录、应用缓存及本机容器引擎。容量采用十进制 GB。</p>',[['知道了',closeDialog,'gold']])
}
function detail(id){
 const item=rowsByID.get(id);if(!item)return;
 const actions=[['访达定位',()=>api('/api/reveal',{id}),'mini','folder']];
 if(item.group!=='docker'&&page!=='map')actions.push(['空间地图',()=>{closeDialog();switchPage('map',item.path)},'mini','map']);
 if(canMove(item))actions.push([selected.has(id)?'取消选择':'加入清单',()=>{toggle(id);closeDialog()},'gold','check']);
 if(item.group==='worktree'&&item.risk==='review'&&!item.active&&!state.scanning)actions.push(['核对工作树',()=>treePreview(item),'gold','git']);
 const value=(label,value)=>'<div><span>'+label+'</span><b>'+esc(value)+'</b></div>';
 show('项目详情','<div class="rowtop">'+appIcon(item.icon)+'<strong>'+esc(item.name)+'</strong></div><div class="path">'+esc(item.path)+'</div>'+
 '<div class="summary">'+value('目录占用',size(item.size))+value('独占空间',item.group==='docker'?'单独统计':size(item.private))+value('最近修改',when(item))+'</div>'+
 summaryPanel(item,true)+contextPanel(item)+badge(item)+
 (item.active?'<p class="confirmtext">'+esc(activityNote(item))+'</p>':'')+
 (item.reason?'<p>'+esc(item.reason)+'</p>':'')+
 (item.unknown?'<p>其中 '+size(item.unknown)+' 无法确定独占量，未计入预计释放。</p>':'')+
 '<p id="extraReview" hidden></p>',actions);
 const ask=$('ask'),opinion=$('extraReview');
 ask.onclick=async()=>{
  if(!key){settings(()=>detail(id));return}
  ask.disabled=true;opinion.hidden=false;opinion.textContent='正在复核本项…';
  try{const res=await api('/api/review',{id,key});opinion.textContent='MiniMax 复核 · '+res.text}
  catch(err){opinion.textContent=err.message}
  finally{ask.disabled=false}
 };
}
async function treePreview(item){
 if(operation)return;
 operation=true;
 show('正在核对工作树','<p>正在确认登记、提交、分支合并情况和被忽略的本地项目。</p>');
 $('closeModal').disabled=true;
 let preview;
 try{preview=await api('/api/tree/check',{id:item.id})}
 catch(error){show('暂时保留这棵工作树','<p>'+esc(error.message)+'</p>',[['返回详情',()=>detail(item.id),'gold']]);return}
 finally{operation=false;$('closeModal').disabled=false}
 const code=preview.head.slice(0,8);
 const list=(preview.ignored||[]).map(path=>'<div>'+esc(path)+'</div>').join('');
 const actions=[['返回详情',()=>detail(item.id)],['访达定位',()=>api('/api/reveal',{id:item.id}),'mini','folder']];
 const body='<div class="path">'+esc(item.path)+'</div><p>分支　'+esc(item.branch)+'　·　提交 '+esc(code)+'</p>'+
  summaryPanel(rowsByID.get(item.id)||item)+localFacts(item)+
  '<h3>Git 忽略项 · '+preview.count+'</h3>'+(list?'<div class="path">'+list+'</div>':'<p>未发现被忽略的文件。</p>');
 if(!preview.movable){
  show('建议保留工作树',body+'<p class="confirmtext">有无法确认可重建的文件，或忽略项超过 20 条。请先在访达中检查，栗子不会移动此目录。</p>',actions);return
 }
 actions.push(['移至废纸篓',async()=>{
  if(operation||!$('consent')?.checked)return;
  operation=true;$('closeModal').disabled=true;
  show('正在重新验证 Git 状态','<p>状态发生变化时将停止移动。</p>');
  try{
   await api('/api/tree/move',{id:item.id,path:item.path,confirm:preview.ticket});
   await refresh();show('工作树已移至废纸篓','<p>分支已保留。请在清空废纸篓前通过清理记录恢复，避免工作树登记失效。</p>',[['完成',closeDialog,'gold']])
  }catch(error){show('未完成工作树整理','<p>'+esc(error.message)+'</p>',[['返回',closeDialog,'gold']])}
  finally{operation=false;$('closeModal').disabled=false;selection()}
 },'gold','trash']);
 show('单独处理此工作树',body+'<p>将通过 Git 把整棵工作树移到本机废纸篓，保留分支。预计独占 '+size(item.private)+'。在清空废纸篓前，可以从清理记录尝试恢复。</p><label class="agree"><input id="consent" type="checkbox">我已核对上述路径与忽略项，确认没有正在使用的工作。</label>',actions);
 const submit=$('modalFoot').lastElementChild;submit.disabled=true;
 $('consent').onchange=event=>submit.disabled=!event.target.checked
}
function plan(confirming){
 const list=picked().sort((first,second)=>second.private-first.private);
 if(!list.length){closeDialog();return}
 const rows=list.map(item=>'<div class="choice">'+appIcon(item.icon)+'<div class="nametext"><strong>'+esc(item.name)+'</strong><small><bdi>'+esc(short(item.path))+'</bdi></small>'+
  '<div class="choiceSummary" data-live="'+esc(item.id)+'"><em data-label>'+esc(aiLabel(item))+'</em>　<span data-summary>'+esc(summary(item))+'</span></div>'+
  '<details class="verification"'+(projectItem(item)?' open':'')+'><summary>本机依据与清理影响</summary>'+localFacts(item)+'</details></div><b>'+size(item.private)+'</b><button class="link" data-remove="'+item.id+'" aria-label="移出清单">'+ico('close')+'</button></div>').join('');
 const count=list.filter(item=>item.risk==='review').length;
 const buttons=[['返回',closeDialog]];
 if(!state.scanning)buttons.push([confirming?'确认移至废纸篓':'继续确认',confirming?commit:()=>plan(true),'gold','trash']);
 const top=list[0],aiCount=list.filter(validAI).length;
 const deps=list.filter(it=>it.group==='deps').length;
 show((confirming?'确认移至废纸篓':'清理方案')+' · '+list.length+' 项','<div class="ai overview"><div class="aihead">'+ico('spark')+'<span id="planCoverage">'+(aiCount?'AI 已总结 '+aiCount+' 项':'本机分析')+'</span><span class="spacer"></span>预计释放 '+size(sum(list,'private'))+'</div><p>最大项为 '+esc(top.name)+'，占 '+size(top.private)+'。'+(deps?'包含 '+deps+' 个项目依赖目录，构建前需重新安装。':'不含项目依赖。')+'整棵工作树和容器数据不在此清单中。</p></div><p>需自行清空废纸篓后才会释放空间。可逐项移出清单。</p>'+
 (count?'<p class="confirmtext">其中 '+count+' 项需要复核。请先停止相关构建、退出对应应用，确认这些内容可以重新生成。</p>':'')+
 (state.scanning?'<p>扫描完成后再执行清理。</p>':'')+rows,buttons);
 modal.classList.add('wide');
 $('modalBody').querySelectorAll('[data-remove]').forEach(button=>button.onclick=()=>{toggle(button.dataset.remove);plan(confirming)})
}
async function commit(){
 if(operation||state.scanning)return;
 operation=true;
 show('正在核对目录','<p>将跳过内容有变化、路径失效或无法完整读取的项目。</p>');
 $('closeModal').disabled=true;
 try{
  const res=await api('/api/trash',{ids:picked().map(i=>i.id),confirm:'trash'});
  selected.clear();
  show('已移至废纸篓 '+res.moved+' 项','<p>请确认应用运行正常后再自行清空废纸篓。</p>'+res.failed.map(msg=>'<p class="confirmtext">'+esc(msg)+'</p>').join(''),[['查看记录',()=>{closeDialog();switchPage('log')}],['完成',closeDialog,'gold']])
 }catch(error){show('清理未完成','<p>'+esc(error.message)+'</p>',[['返回',closeDialog]])}
 finally{operation=false;$('closeModal').disabled=false;await refresh()}
}
function historyView(){
 render('history',state.history.map(record=>'<div class="historyrow">'+ico('archive')+'<div><b>'+esc(record.name)+'</b><time>'+dateTime(record.when)+'</time><small><bdi>'+esc(record.path)+'</bdi></small></div><span>'+size(record.size)+'</span>'+(record.restored?'<span class="badge low">已恢复</span>':'<button class="mini" data-restore="'+record.id+'">恢复</button>')+'</div>').join('')||
 '<div class="emptymsg"><img src="icon.png" alt=""><strong>还没有清理记录</strong><p>首次清理后，在这里查看和恢复项目。</p><button class="link" id="homeLink">查看智能推荐</button></div>')
}
function init(){
 document.querySelectorAll('[data-icon]').forEach(el=>el.innerHTML=ico(el.dataset.icon));
 document.querySelectorAll('[data-page]').forEach(button=>button.onclick=()=>switchPage(button.dataset.page));
 $('header').onmousedown=event=>{if(event.button===0&&!event.target.closest('button,input'))window.webkit?.messageHandlers?.drag?.postMessage('drag')};
 $('groups').innerHTML=Object.entries(groups).map(([id,name])=>'<button data-group="'+id+'" class="'+(id===group?'active':'')+'">'+name+'</button>').join('');
 $('groups').onclick=e=>{const btn=e.target.closest('[data-group]');if(!btn||!state)return;group=btn.dataset.group;
  $('groups').querySelectorAll('button').forEach(el=>el.classList.toggle('active',el===btn));$('rows').scrollTop=0;table()};
 $('query').oninput=()=>{if(state){$('rows').scrollTop=0;table()}};
 $('sort').onchange=()=>{$('sortText').textContent=$('sort').selectedOptions[0].textContent;$('rows').scrollTop=0;table()};
 $('choose').onclick=()=>preset(low());
 $('deep').onclick=()=>preset(deep());
 $('analysis').onclick=analysisView;
 $('contextBar').onclick=e=>{if(e.target.closest('#codexOnly')){codexOnly=!codexOnly;$('rows').scrollTop=0;table()}};
 $('clear').onclick=()=>{selected.clear();selection();table()};
 $('settings').onclick=()=>settings();$('explain').onclick=explain;
 $('storage').onclick=()=>switchPage('map');$('closeModal').onclick=closeDialog;
 $('retryDocker').onclick=async()=>{
  const btn=$('retryDocker');btn.disabled=true;btn.textContent='正在刷新…';
  try{await api('/api/docker',{});await refresh()}catch(err){toast(err.message)}
  finally{btn.disabled=false;btn.textContent='刷新容器统计'}
 };
 modal.oncancel=event=>{if(operation)event.preventDefault()};
 modal.onclose=()=>{if($('apiKey'))$('apiKey').value=''};
 $('scan').onclick=async event=>{try{await api(state.scanning?'/api/stop':'/api/scan',event.altKey?{confirm:'full'}:{});selected.clear();await refresh()}catch(err){toast(err.message)}};
 $('rows').onclick=e=>{const choice=e.target.closest('[data-select]');if(choice){toggle(choice.dataset.select);return}const row=e.target.closest('[data-id]');if(row)detail(row.dataset.id)};
 $('rows').onkeydown=e=>{if(e.key==='Enter'&&e.target.dataset.id)detail(e.target.dataset.id)};
 $('plan').onclick=()=>plan(false);$('clean').onclick=()=>plan(true);
 $('history').onclick=e=>{
  if(e.target.id==='homeLink')return switchPage('home');
  const id=e.target.dataset.restore;if(!id)return;
  const record=state.history.find(entry=>entry.id===id);
  show('恢复到原位置？','<p>若同名文件夹已被重新创建，栗子将停止恢复。</p><div class="path">'+esc(record.path)+'</div>',[['取消',closeDialog],['恢复',async()=>{await api('/api/restore',{id});closeDialog();toast('已恢复，正在刷新扫描');await api('/api/scan',{});refresh()},'gold']])
 };
 refresh()
}
init();
