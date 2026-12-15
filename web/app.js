'use strict';
const $=id=>document.getElementById(id);
const auth=location.hash.slice(1)||sessionStorage.getItem('session');
if(auth){sessionStorage.setItem('session',auth);history.replaceState(null,'',location.pathname)}
let page='auto',group='all',state,rowsByID=new Map(),selected=new Set(),timer,poll,operation=false;
const modal=$('modal');
const fmt=n=>Number(n.toFixed(2)).toLocaleString('en-US',{maximumFractionDigits:2});
const groups={all:'智能推荐',cache:'应用缓存',ai:'AI 工具',worktree:'工作树',deps:'项目依赖',docker:'Docker'};
const textRisk={low:'低风险',review:'建议复核',keep:'建议保留'};
const sum=(list,key)=>list.reduce((total,item)=>total+item[key],0);
const canMove=item=>item.manualAllowed!==true&&item.group!=='worktree'&&item.action==='trash'&&['low','review'].includes(item.risk)&&!item.active&&['safe','deep','manual'].includes(item.profile);
const manualItem=item=>item?.manualAllowed===true&&item.risk==='keep'&&!item.active;
const readyTree=item=>item?.group==='worktree'&&item.treeCheck==='ready'&&item.risk==='review'&&!item.active;
const ignoredTree=item=>item?.group==='worktree'&&item.treeCheck==='ignored'&&!item.active;
const hasArtifacts=item=>item?.group==='worktree'&&item.branch&&item.action==='reveal'&&!item.active&&
 item.artifactCount>0&&item.artifactBytes>0&&['manual','blocked'].includes(item.profile);
const unavailable=()=>operation||state.scanning||state.busy;
let refreshVersion=0,startingBatch=false,followingBatch=false;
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
 if(active.includes('其他分支'))return active;
 if(!/近三天|近 72 小时/.test(active))return active;
 const info=item.context||{},age=Math.floor(Date.now()/1000)-info.lastActive;
 return info.threads>0&&info.lastActive>0&&age>=0&&age<72*3600?active:'上次扫描时已受保护。请重新扫描确认会话状态。'
}
const providers=window.kuriProviders;
const validAI=item=>!!(item.ai&&item.provider&&item.provider!=='rules'&&item.method==='generated');
const summary=item=>validAI(item)?item.ai:(item.impact||item.reason);
const lineFor=item=>summary(item)||item.active;
const trees=()=>state.items.filter(item=>item.group==='worktree'&&item.branch);
const fromCodex=item=>item.group==='worktree'&&item.origin==='Codex';
const cloudBusy=()=>!!state?.analyzing;
const analysisStatus=()=>cloudBusy()?providers.label(state.model)+' 正在总结':'';
let codexOnly=false,treeFilter='all';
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
async function api(route,body,signal){
 const res=await fetch(route,{method:body?'POST':'GET',headers:{'Content-Type':'application/json','X-Kuri':auth},body:body?JSON.stringify(body):undefined,cache:'no-store',signal});
 if(res.status===404)throw Error('会话已失效，请重启栗子');
 const data=await res.json();
 if(!res.ok)throw Error(data.error||'请求失败');
 if(['/api/scan','/api/trash','/api/tree/move','/api/manual/move','/api/organize/move','/api/organize/manual','/api/artifacts/move','/api/force/delete','/api/auto/delete'].includes(route)){
  window.kuriMap?.invalidate();
  window.kuriOrganize?.changed();
  window.kuriRecovery?.invalidate();
  window.autoBoard?.invalidate()
 }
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
 if(!state||next===page&&!path)return;
 if(page==='auto'&&next!=='auto')window.kuriScene?.pause();
 if(page==='map'&&next!=='map')window.kuriMap.close();
 if(page==='organize'&&next!=='organize')window.kuriOrganize.close();
 page=next;
 $('scan').hidden=page==='organize'||page==='auto';

 $('organizeRefresh').hidden=page!=='organize';
 for(const button of document.querySelectorAll('[data-page]')){
  const isActive=button.dataset.page===next;
  button.classList.toggle('active',isActive);button.setAttribute('aria-pressed',isActive);
  $(button.dataset.page+'Page').hidden=!isActive
 }
 window.kuriScene?.navigate(next);
 if(page==='auto')window.autoBoard?.enter();
 if(page==='map')window.kuriMap.open(path);
 if(page==='organize')window.kuriOrganize.open();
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
 if(item.active)return '<span class="badge keep" title="'+esc(activityNote(item))+'">活跃会话</span>';
 if(item.group==='worktree')return readyTree(item)?'<span class="badge review">可核对</span>':'<span class="badge keep">建议保留</span>';
 const title=textRisk[item.risk];
 return '<span class="badge '+item.risk+'">'+title+'</span>'
}
function picked(){return [...selected].map(id=>rowsByID.get(id)).filter(canForce)}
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
 $('gains').textContent=size(uniqueBytes(list));
 $('clear').classList.toggle('on',!!list.length);
 $('clear').disabled=!list.length;
 $('clear').title='清空选择';$('clear').setAttribute('aria-label','清空选择');
 const manual=list.some(i=>!canMove(i));
 $('force').hidden=!list.length;
 $('force').disabled=!list.length||operation||state.scanning||state.busy;
 $('clean').hidden=manual;
 $('plan').disabled=!list.length;$('clean').disabled=!list.length||state.scanning||operation||state.busy;
 $('clean').title=state.scanning?'扫描结束后可复核清理':'逐项确认后移至废纸篓';
 $('choose').disabled=!safe.length||operation||state.scanning;
 $('deep').disabled=!wide.length||operation||state.scanning;
 $('deep').querySelector('span').textContent='预览深度方案'+(wide.length&&!state.scanning?' · '+wide.length:'');
 $('choose').querySelector('span').textContent='稳妥方案'+(safe.length&&!state.scanning?' · '+size(sum(safe,'private')):'');
 $('choose').title='只预览近期未修改的低风险缓存';
 $('deep').title='预览可重建缓存和闲置项目依赖';
 setText($('analysis'),state.analyzing?'正在总结…':'清理建议');
}
function matchesSearch(item){
 const q=$('query').value.trim().toLowerCase();
 return !q||[item.name,item.path,item.branch,item.reason,item.origin,item.purpose,item.ai,item.context?.subject].join(' ').toLowerCase().includes(q)
}
function paint(){
 gauge();
 const treeMode=group==='worktree';
 const whole=treeMode&&treeFilter==='ready';
 $('homePage').classList.toggle('treeView',treeMode);
 $('ordinaryProfiles').hidden=treeMode;
 $('treeProfiles').hidden=$('treeFoot').hidden=!treeMode;
 setText($('metricTitle'),whole?'可核对整树 · 独占空间':treeMode?'工作树内可核对的产物 · 独占空间':'深度清理预计可释放');
 setText($('targetHeading'),treeMode?'工作树与用途':'清理目标与用途');
 setText($('riskHeading'),treeMode?'整树状态':'清理建议');
 setText($('amountHeading'),whole?'整树独占':treeMode?'产物独占':'独占空间');
 setText($('actionHeading'),treeMode?'单独操作':'单项操作');
 const gain=$('sort').querySelector('[value="gain"]');
 setText(gain,whole?'独占最大':treeMode?'产物最大':'释放最多');
 setText($('sortText'),$('sort').selectedOptions[0].textContent);
 const usable=deep();
 const scope=treeMode?trees().filter(it=>(!codexOnly||fromCodex(it))&&matchesSearch(it)):[];
 const files=scope.filter(hasArtifacts),ready=scope.filter(readyTree);
 const amount=size(whole?sum(ready,'private'):treeMode?sum(files,'artifactBytes'):sum(usable,'private')).split(' ');
 render('reclaim',state.scanning?'扫描中<small> …</small>':amount[0]+' <small>'+amount[1]+'</small>');
 const reviewed=usable.filter(validAI).length;
 const treeHint=whole?ready.length+' 棵工作树　·　逐棵确认，保留分支':sum(files,'artifactCount')+' 个候选文件　·　未计入深度方案';
 const individual=state.items.filter(manualItem).length;
 const locked=state.items.filter(item=>item.profile==='blocked'&&!manualItem(item)).length;
 const regularHint=[
  analysisStatus()||(reviewed?'AI 已总结 '+reviewed+' 项':'本机评估完成'),
  individual?individual+' 项可手动移除':'',locked+' 项建议保留'
 ].filter(Boolean).join('　·　');
 setText($('sub'),state.scanning?'正在检查磁盘占用与 Git 状态':state.error||(treeMode?treeHint:regularHint));
 if(treeMode){
  for(const [id,type,label,count] of [['filterArtifacts','artifacts','可整理产物',files.length],['filterReady','ready','可核对整树',ready.length]]){
   const button=$(id);
   setText(button.querySelector('span'),label+' · '+count+' 棵');
   button.setAttribute('aria-pressed',treeFilter===type);
   button.disabled=!count&&treeFilter!==type
  }
 }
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
 if(group==='worktree'){
  if(hasArtifacts(item))return 1e4+Math.log2(1+(item.artifactBytes||0));
  if(readyTree(item))return 1e3+Math.log2(1+item.private);
 }
 if(manualItem(item))return Math.log2(1+item.private/1e6)*4.5;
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
  const fixed=JSON.stringify([item.name,item.path,item.active,item.reason,item.risk,item.size,item.private,item.unknown,item.group,item.branch,item.icon,item.origin,item.project,item.purpose,item.source,item.context?.source,item.context?.purpose,when(item),state.scanning,canMove(item),selected.has(item.id),group==='worktree',treeFilter,item.treeCheck,item.artifactBytes,item.artifactCount,state.busy,item.manualAllowed]);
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
let visibleScan=[];
function table(){
 const search=$('query').value.trim().toLowerCase(),sort=$('sort').value;
 const gain=item=>group==='worktree'?(treeFilter==='ready'?item.private:hasArtifacts(item)?item.artifactBytes||0:0):(canMove(item)||manualItem(item)?item.private:0);
 const cmp={smart:(a,b)=>priority(b)-priority(a),old:(a,b)=>(a.modified||Infinity)-(b.modified||Infinity),size:(a,b)=>b.size-a.size,gain:(a,b)=>gain(b)-gain(a)}[sort];
 const matches=item=>group!=='worktree'||((!codexOnly||fromCodex(item))&&(treeFilter==='all'||(treeFilter==='ready'?readyTree(item):hasArtifacts(item))));
 const list=state.items.filter(item=>(group==='all'||item.group===group)&&matches(item)&&matchesSearch(item)).sort((a,b)=>cmp(a,b)||b.private-a.private||a.id.localeCompare(b.id));
 $('contextBar').hidden=group!=='worktree';
 if(group==='worktree'){
  const real=list.filter(it=>it.branch);
  const activeFilter={all:'全部工作树',ready:'可核对整树',artifacts:'可整理产物'}[treeFilter];
  render('contextBar','<button id="codexOnly" aria-pressed="'+codexOnly+'">'+ico('codex')+' 只看 Codex</button><span>'+activeFilter+' · '+real.length+' 棵　·　'+real.filter(item=>item.changed||item.untracked).length+' 棵有改动</span>'+
    (treeFilter!=='all'||codexOnly||search?'<button id="resetTrees">清除筛选</button>':'')+'<span class="spacer"></span><span class="treeHint">保留整树时，也可单独核对产物</span>');
 }
 $('dockerNote').hidden=group!=='docker';
 $('dockerSummary').textContent=state.docker;
 visibleScan=list.filter(canForce);
 const matchesCount=visibleScan.filter(i=>selected.has(i.id)).length;
 const master=$('pickVisible'),full=!!matchesCount&&matchesCount===visibleScan.length;
 master.disabled=operation||state.scanning||state.busy||!visibleScan.length;
 master.classList.toggle('on',!!matchesCount);
 master.setAttribute('aria-pressed',full?'true':matchesCount?'mixed':'false');
 master.title=(full?'取消选择':'全选当前筛选下的')+visibleScan.length+' 项';
 master.innerHTML=matchesCount?ico(full?'check':'minus'):'';
 renderRows(list)
}
function treeAction(item){
 const disabled=state.scanning||state.busy?' disabled':'';
 const button=(kind,label)=>'<button data-tree="'+kind+'" class="treeButton"'+disabled+'>'+label+'</button>';
 const files=hasArtifacts(item)?button('files','整理产物'):'';
 const tree=readyTree(item)?button('ready','核对整树'):ignoredTree(item)&&!files?button('ignored','查看忽略项'):'';
 return '<span class="treeActions">'+(files+tree||'<button class="treeWhy" data-tree="detail">查看原因'+ico('next')+'</button>')+'</span>'
}
function rowHTML(item){
  const on=selected.has(item.id),eligible=canForce(item);
  const label=labels(item);
  const icon=eligible?'<button class="pick '+(on?'on':'')+'" data-select="'+item.id+'" aria-label="选择 '+esc(label)+'" aria-pressed="'+on+'" '+(state.scanning?'disabled':'')+'>'+(on?ico('check'):'')+'</button>':'<span class="hint" title="引擎统计，不对应单独的可删除对象">'+ico('info')+'</span>';
  const marker=localUse(item).marker;
  const tag=marker?'<em class="guess">'+marker+'</em>':'';
  const treeID=item.group==='worktree'&&item.branch?'<em class="treeID">'+esc(treeName(item))+'</em>':'';
  const suggestion=badge(item);
  const analyze=item.group==='worktree'?'<span class="right">'+ico('next')+'</span>':
   '<button class="analyzeButton" data-analyze title="核对用途和移除影响，启用 API 后发送去标识信息" aria-label="AI 分析 '+esc(label)+'">'+ico('spark')+' AI 分析</button>';
  const actions=manualItem(item)?'<span class="singleActions">'+analyze+'<button class="manualLink" data-manual aria-label="手动移除 '+esc(label)+'" title="核对目录及影响，单独确认后才移到废纸篓" '+(state.busy||state.scanning?'disabled':'')+'>'+ico('trash')+'手动移除</button></span>':analyze;
  const tail=group==='worktree'
   ?'<span class="artifactSize">'+(treeFilter==='ready'?size(item.private):hasArtifacts(item)?size(item.artifactBytes)+'<small>'+item.artifactCount+' 个文件</small>':'—')+'</span>'+treeAction(item)
   :'<span class="save '+((!eligible&&!manualItem(item))||!item.private?'zero':'')+'">'+(item.group!=='docker'&&item.size&&!item.unknown?size(item.private):'—')+'</span>'+actions;
  return '<div role="button" tabindex="0" class="cols row '+(on?'chosen':'')+'" data-id="'+item.id+'" title="'+esc(short(item.path)+' · '+(activityNote(item)||item.reason))+'">'+icon+
  '<span class="name">'+appIcon(item.icon)+'<span class="nametext"><strong>'+treeID+tag+esc(label)+'</strong><small class="brief"><b class="aiTag">'+ico('spark')+' AI</b><span></span></small></span></span>'+
  '<span class="ago">'+when(item)+'</span>'+suggestion+'<span class="alloc">'+size(item.size)+'</span>'+tail+'</div>'
}
async function refresh(){
 clearTimeout(poll);
 const version=++refreshVersion;
 try{
  const next=await api('/api/state');
  if(version!==refreshVersion)return;
  state=next;
  if(cloudBusy())followingBatch=true;
  else if(followingBatch&&!startingBatch){
   followingBatch=false;
   toast(state.cloudError||'批量总结已完成，共 '+state.items.filter(validAI).length+' 项有 AI 摘要')
  }
  rowsByID=new Map(state.items.map(item=>[item.id,item]));
  selected=new Set(picked().map(item=>item.id));
  paint();window.kuriOrganize?.observe();window.autoBoard?.observe(state)
 }catch(error){if(version===refreshVersion)toast(error.message)}
 if(version===refreshVersion&&(!state||state.scanning||state.busy||state.analyzing||followingBatch))poll=setTimeout(refresh,850);
}
function toggle(id){
 if(selected.has(id))selected.delete(id);
 else if(canForce(rowsByID.get(id)))selected.add(id);
 selection();table()
}
function show(title,body,buttons=[]){
 modal.classList.remove('wide','artifactModal');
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
 return validAI(item)?providers.label(item.provider)+' · AI 摘要':'本机规则'
}
function summaryPanel(item,review=false){
 return '<div class="ai" data-live="'+esc(item.id)+'"><div class="aihead">'+ico('spark')+'<span data-label>'+esc(aiLabel(item))+'</span>'+
  (review?'<span class="spacer"></span><button class="mini" id="ask">AI 服务设置</button>':'')+
  '</div><p data-summary'+(review?' id="opinion"':'')+'>'+esc(summary(item))+'</p></div>'
}
function localFacts(item){
 const {purpose,source,marker}=localUse(item);
 const project=item.project&&projectItem(item)?item.project+' · ':'';
 return '<div class="localFacts">'+(item.owner?'<div><b>来源项目</b>'+esc(item.owner)+'</div>':'')+'<div><b>本机用途</b>'+(marker?'<em class="guess">'+marker+'</em>':'')+esc(project+purpose)+'</div>'+
  '<div><b>判断依据</b>'+esc(source)+'</div>'+
  (item.impact?'<div><b>清理影响</b>'+esc(item.impact)+'</div>':'')+'</div>'
}
function coverage(){
 const nonempty=state.items.filter(item=>item.size>0);
 const count=nonempty.filter(validAI).length;
 const mode=providers.configured()?'已启用 '+providers.label():'未启用 API · 使用基础规则';
 return '<div class="aihead">'+ico('spark')+esc(mode)+'</div>'+
  '<p>'+count+' 项已有 API 摘要缓存，'+(nonempty.length-count)+' 项使用规则说明。自动清理在启用自动分析后调用 API。</p>'+
  (state.analyzing?'<p>'+esc(analysisStatus())+'</p>':'')+
  (state.cloudError&&!cloudBusy()?'<p class="confirmtext">'+esc(state.cloudError)+'</p>':'')
}
// Update only the live text. A cloud review, keyboard focus, active selection
// and consent checkbox must survive changes in other summaries.
function syncDialog(){
 const body=$('modalBody');
 if(!body.querySelector('[data-live],#coverage'))return;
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
 setText($('planCoverage'),count?'AI 已总结 '+count+' 项':'基础规则');
 if($('coverage'))render('coverage',coverage());

 if(body.scrollTop!==scroll)body.scrollTop=scroll
}
function analysisView(){
 const all=state.items;
 const candidates=deep();
 const largest=[...candidates].sort((a,b)=>b.private-a.private)[0];
 const projects=trees(),codex=projects.filter(fromCodex);
 const deps=all.filter(it=>it.group==='deps'&&it.path.endsWith('/node_modules'));
 const kpis=[['稳妥方案',low()],['深度方案',candidates],['关联活跃会话',all.filter(it=>it.active&&it.action==='trash')]];
 const top=largest?'其中 '+esc(largest.name)+' 占 '+size(largest.private)+'，'+esc(largest.impact)+'。':'';
 const risk=projects.filter(it=>it.changed||it.untracked);
 const memo=projects.filter(it=>it.context?.threads>0);
 show('清理建议','<div class="summary">'+kpis.map(([label,items])=>'<div><span>'+label+'</span><b>'+size(sum(items,'private'))+'</b></div>').join('')+'</div>'+
  '<div class="ai" id="coverage">'+coverage()+'</div>'+
  '<div id="cleanupRoutes">'+
   '<button data-route="log">废纸篓与恢复记录<span>核对仍占空间的项目 '+ico('next')+'</span></button>'+
   '<button data-route="artifacts">工作树内的可核对产物<span>'+size(sum(projects.filter(hasArtifacts),'artifactBytes'))+' · 保留代码 '+ico('next')+'</span></button>'+
   '<button data-route="manual">单独确认的应用与依赖<span>'+all.filter(manualItem).length+' 项 · 逐项查看 '+ico('next')+'</span></button>'+
   '<button data-route="organize">临时目录与工作树<span>按来源和用途归类 '+ico('next')+'</span></button>'+
   '<button data-route="docker">Docker 与 Kiri<span>具名卷可单独核对 '+ico('next')+'</span></button></div>'+
  '<h3>先看大额可重建项目</h3><p>深度方案包含稳妥方案。'+top+' 清理不会自动执行。</p>'+
  '<h3>工作树里也有独立的数据</h3><p>共有 '+projects.length+' 棵工作树，'+risk.length+' 棵有未提交或未跟踪内容。'+codex.length+' 棵来自 Codex 工作目录。全部工作树中，'+memo.length+' 棵匹配到 Codex 会话，'+(projects.length-memo.length)+' 棵未关联。未关联不代表闲置。</p>'+
  '<h3>共享依赖容易高估</h3><p>'+deps.length+' 个依赖目录合计 '+size(sum(deps,'size'))+'，独占 '+size(sum(deps,'private'))+'。工作树的总占用已经包含这些子项，深度方案只累计可重建的独占部分。</p>'+
  '<h3>最近一次扫描</h3><p>'+(state.finished?dateTime(state.finished)+' · '+fmt((state.durationMs||0)/1000)+' 秒 · 复用 '+(state.reused||0)+' 项。':'首次扫描中。')+esc(state.docker)+'。按住 Option 点重新扫描可强制全量检查。</p>',[['返回',closeDialog],['AI 服务设置',()=>settings()],['查看工作树',()=>{closeDialog();$('query').value='';$('groups').querySelector('[data-group="worktree"]').click()},'mini','git']])
 $('cleanupRoutes').onclick=e=>{
  const route=e.target.closest('[data-route]')?.dataset.route;if(!route)return;
  if(route==='manual')return manualOverview();
  closeDialog();
  if(route==='log'||route==='organize')return switchPage(route);
  $('query').value='';
  $('groups').querySelector('[data-group="'+(route==='docker'?'docker':'worktree')+'"]').click();
  $('query').value='';codexOnly=false;treeFilter=route==='artifacts'?'artifacts':'all';paint()
 }
}
function manualOverview(){
 const list=state.items.filter(manualItem).sort((a,b)=>b.private-a.private);
 show('单独确认的应用与依赖','<p>按独占空间排序。每项需要单独核对用途和目录名，不计入深度方案。</p><div id="cleanupRoutes">'+
  (list.map(i=>'<button data-inspect="'+esc(i.id)+'">'+esc(i.name)+'<span>'+size(i.private)+' '+ico('next')+'</span></button>').join('')||'<p>当前没有可单独确认的目录。</p>')+
  '</div>',[['返回建议',analysisView]]);
 $('cleanupRoutes').onclick=e=>{const id=e.target.closest('[data-inspect]')?.dataset.inspect;if(id)detail(id)}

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
function settings(next){return providers.open(next)}
async function runBatch(payload){
 if(startingBatch||cloudBusy()||unavailable())return toast('请等待本次扫描、分析或清理结束。');
 startingBatch=true;
 try{
  await api('/api/summarize',payload);
  followingBatch=true
 }catch(error){toast(error.message);return}
 finally{startingBatch=false}
 await refresh()
}
function explain(){
 if(group==='worktree')return show('如何核对工作树','<h3>整理产物</h3><p>只列出 .local 下由 Git 忽略、至少 72 小时未修改、已分配空间至少 1 MB 且测得独占空间的候选文件。按类型和元数据识别，未查看文件内容。压缩包、日志和实验结果可能是唯一副本。</p><h3>核对整树</h3><p>满足 Git 登记、合入、未修改和忽略项检查后，才能单独确认移走整个工作目录。当前筛选范围内的独占量单独统计，不与普通清理方案相加。</p><h3>清理后</h3><p>项目先进入废纸篓，栗子不会自动清空。请确认工作成果完整，再决定是否清空废纸篓。</p>',[['知道了',closeDialog,'gold']]);
 show('如何判断可释放空间','<h3>目录占用与独占空间</h3><p>macOS 的 APFS 允许多个目录共享数据块。栗子仅累加方案内项目的独占字节。共享块、未知量、整个工作树和 Docker 内部用量不计入。</p><h3>稳妥和深度</h3><p>稳妥方案包含至少 7 天未修改的低风险缓存。深度方案额外列出近期可重建缓存和至少 7 天未改动、独占不少于 10 MB 的项目依赖。建议保留的项目也能手动选择并强制删除。</p><h3>移到废纸篓后</h3><p>清空废纸篓才会真正释放空间。请先确认软件和项目工作正常。清理后应用可能重新创建缓存。</p><p>扫描范围为当前用户的常见开发目录、应用缓存及本机容器引擎。容量采用十进制 GB。</p>',[['知道了',closeDialog,'gold']])
}
function detail(id,report=null,review=null){
 if(review){
  const snapshot=rowsByID.get(id);
  if(!snapshot||review.itemID!==id||review.kind!=='protected')return;
  report={...snapshot,reason:review.reason||snapshot.reason,ai:review.ai||'',provider:review.provider||'rules',method:review.ai?'generated':'rules'};
 }
 const item=report||rowsByID.get(id);if(!item)return;
 const engine=item.group==='docker'&&!item.path.endsWith('/data.img');
 const actions=engine?[['关闭',closeDialog]]:[['访达定位',()=>api('/api/reveal',{id}),'mini','folder']];
 if(item.group!=='docker'&&page!=='map')actions.push(['空间地图',()=>{closeDialog();switchPage('map',item.path)},'mini','map']);
 if(canMove(item))actions.push([selected.has(id)?'取消选择':'加入清单',()=>{toggle(id);closeDialog()},'gold','check']);
 if(ignoredTree(item))actions.push(['查看忽略项',()=>treePreview(item),'mini','git']);
 if(readyTree(item))actions.push(['核对整树',()=>treePreview(item),hasArtifacts(item)?'mini':'gold','git']);
 if(hasArtifacts(item))actions.push(['整理产物',()=>artifactPreview(item),'gold','package']);
 if(manualItem(item))actions.push(['手动移除',()=>manualCheck(item,report),'mini manualAction','trash']);
 if(!review&&canForce(item))actions.push(['强制删除',()=>previewForced([item]),'mini forceButton','trash']);
 if(review){
  actions.splice(0,actions.length,['返回审核',closeDialog]);
  if(canForce(item))actions.push(['强制删除',()=>previewForced([item]),'mini forceButton','trash']);
  if(!engine)actions.push(['在扫描明细中核对',()=>{closeDialog();switchPage('home');detail(id)},'mini','disk']);
 }
 const treeStatus=item.group==='worktree'?'<section class="treeStatus"><div>'+badge(item)+'<strong>'+(readyTree(item)?'可单独核对整棵工作树':ignoredTree(item)?'须先检查 Git 忽略项':'建议保留，可手动强制删除')+'</strong></div>'+
   (item.active?'<p class="confirmtext">'+esc(activityNote(item))+'</p>':'')+
   '<p>'+esc(item.reason||'请重新扫描确认当前 Git 状态。')+'</p>'+
    (hasArtifacts(item)?'<p class="fileHint">可单独整理 '+item.artifactCount+' 个产物，独占 '+size(item.artifactBytes)+'。仅核对 .local 中的候选文件。</p>':
     item.active&&item.artifactCount?'<p class="fileHint">.local 下有 '+item.artifactCount+' 个文件符合大小和时间条件，独占 '+size(item.artifactBytes)+'。当前受保护，未计入可整理产物。</p>':'')+'</section>':'';
 const value=(label,value)=>'<div><span>'+label+'</span><b>'+esc(value)+'</b></div>';
 const note=report?'<div class="ai reportEvidence"><div class="aihead">'+ico(validAI(item)?'spark':'info')+esc(aiLabel(item))+
   '<span class="spacer"></span><button class="mini" id="ask">AI 服务设置</button></div>'+
   '<p id="opinion">'+esc(item.ai||summary(item))+'</p><p class="reportNote">'+(validAI(item)?'基于去标识的用途、文件类型和状态分析，权限由本机核对。':'当前显示本机规则说明。')+'</p></div>':summaryPanel(item,true);
 show(review?'仅分析 · 不计入清单':report?'分析结果':'项目详情','<div class="rowtop">'+appIcon(item.icon)+'<strong>'+esc(item.name)+'</strong><span class="spacer"></span>'+
  '<button class="analyzeButton" id="analyzeTarget" title="启用 API 后发送去标识信息">'+ico('spark')+(report?' 重新分析':' AI 分析')+'</button></div><div class="path">'+(engine?'容器引擎内部资源 · 用量与宿主磁盘不可相加':esc(item.path))+'</div>'+
 '<div class="summary">'+value(engine?'引擎统计':'目录占用',size(item.size))+value('独占空间',engine?'未测量':size(item.private))+value('最近修改',when(item))+'</div>'+
 (report?note+treeStatus:treeStatus+note)+
 (item.warning?'<p class="confirmtext">'+esc(item.warning)+'</p>':'')+
 (item.active?'<div class="unlockInfo"><strong>如何重新核对</strong><p>'+esc(unlockAdvice(item))+'</p></div>':'')+
 (manualItem(item)?'<p class="manualNote">仅允许单项核对。手动移除会将整个目录移至废纸篓，不加入批量清单。</p>':'')+
 (report&&item.files?'<p>本机检查了 '+Number(item.files).toLocaleString('zh-CN')+' 个文件。</p>':'')+contextPanel(item)+
 (treeStatus?'':badge(item)+(item.active?'<p class="confirmtext">'+esc(activityNote(item))+'</p>':'')+
 (item.reason?'<p>'+esc(item.reason)+'</p>':''))+
 (item.unknown?'<p>其中 '+size(item.unknown)+' 无法确定独占量，未计入预计释放。</p>':''),actions);
 if(report||actions.length>3||manualItem(item))modal.classList.add('wide');
 $('analyzeTarget').onclick=()=>analyzeTarget(item);
 $('ask').onclick=()=>settings(()=>detail(id,report,review));
}
function unlockAdvice(item){
 const reason=String(item.active);
 if(reason.includes('置顶'))return '先确认关联会话不再使用此目录，取消置顶后重新扫描。';
 if(reason.includes('会话'))return '相关会话结束后，等待最近活动超过 72 小时再重新扫描。';
 return '检查关联会话。需要移除时可在扫描明细中勾选并强制删除。'
}
async function analyzeTarget(item){
 if(operation)return;
 const {id,path}=item;
 const payload=providers.payload();
 if(!payload)return settings(()=>{if(rowsByID.has(id))detail(id)});
 show('正在请求 '+providers.label(),'<div class="localCheck" role="status">'+ico('spark')+'<strong>'+esc(item.name)+'</strong></div>'+
  '<p>仅发送去标识的用途、类型、时间与容量区间、状态等信息。不会删除文件。</p>',[['关闭',closeDialog]]);
 const marker=$('modalBody').firstElementChild;
 try{
  const data=await api('/api/analyze',{id,...payload});
  // A closed or replaced dialog belongs to another interaction. Do not
  // overwrite it, and never merge a previous cloud summary into this report.
  if(!modal.open||!marker.isConnected)return;
  const current=rowsByID.get(id);
  if(!current||current.path!==path)throw Error('目录已变化，请重新扫描。');
  detail(id,{...current,...data,id,path,manualAllowed:current.manualAllowed,
   ai:data.ai||'',provider:data.provider||'rules',method:data.method||'rules',
   active:data.active||current.active,parts:data.parts||[]})
 }catch(error){
  if(modal.open&&marker.isConnected)show('未完成分析','<p>'+esc(error.message)+'</p>',[
   ['关闭',closeDialog],['返回详情',()=>detail(id)],['重新分析',()=>analyzeTarget(item),'gold','spark']])
 }
}

async function manualCheck(item,report){
 const {id,path}=item;
 const current=()=>manualItem(rowsByID.get(id))&&rowsByID.get(id).path===path;
 if(unavailable())return feedback('请等待当前扫描或整理结束。');
 if(!current())return feedback('此项目已受保护或发生变化，请重新扫描。');
 const back=()=>detail(id,report);
 operation=true;
 $('closeModal').disabled=true;
 show('核对整个目录','<p>正在核对目录和文件身份，尚未移动任何文件。</p>');
 let preview;
 try{
  preview=await api('/api/manual/check',{id});
  if(!current()||!preview?.ticket||preview.id!==id||preview.path!==path||!preview.basename||
     preview.basename!==path.split('/').at(-1))throw Error('目录信息不一致，请重新扫描并核对。')
 }catch(error){
  show('暂时无法移除','<p>'+esc(error.message)+'</p><p>'+esc(unlockAdvice(item))+'</p>',[['关闭',closeDialog],['返回查看',back,'gold']]);
  return
 }finally{operation=false;$('closeModal').disabled=false}
 if(!preview.models?.length)return manualConfirm(item,report,preview,back);
 const choose=()=>{
  const options=[...preview.models,preview];
  show('选择要移除的模型','<div class="path">'+esc(path)+'</div>'+
   '<p>可单独移走一个模型的全部版本。请选择范围，下一步再确认目录名。</p>'+
   '<div class="modelOptions">'+options.map((p,n)=>{
    const all=p===preview;
    const note=all?'包括全部模型和其他文件':'请确认其他任务不再依赖此模型';
    return '<button data-model="'+n+'" class="'+(all?'allModels':'')+'">'+appIcon(item.icon)+
     '<span><b>'+esc(all?'移除整个模型库':p.basename)+'</b><small>'+note+'</small></span>'+
     '<span>独占 '+size(p.private)+'</span>'+ico('next')+'</button>'
   }).join('')+'</div>',[['返回查看',back],['访达定位',()=>api('/api/reveal',{id}),'mini','folder']]);
  modal.classList.add('wide');
  for(const b of modal.querySelectorAll('[data-model]')){
   b.onclick=()=>manualConfirm(item,report,options[Number(b.dataset.model)],choose)
  }
 };
 choose()
}
function manualConfirm(item,report,preview,back){
 const {id,path,basename}=preview;
 const singleModel=path!==item.path;
 const current=()=>manualItem(rowsByID.get(id))&&rowsByID.get(id).path===item.path;
 const basis=report||rowsByID.get(id);
 const evidence=basis.ai||basis.reason||basis.impact;
 const description=validAI(basis)?aiLabel(basis):'本机规则';
 const facts=[['目录占用',size(preview.size)],['独占空间',size(preview.private)],['目录内文件',Number(preview.files).toLocaleString('zh-CN')],['最近修改',preview.modified?dateTime(preview.modified):'—']];
 const warning=preview.warning||'目录可能含有唯一副本。请确认已有备份，且所有依赖它的应用都已退出。';
 show(singleModel?'手动移除单个模型':'手动移除整个目录',
  '<div class="rowtop">'+appIcon(item.icon)+'<strong>'+esc(preview.name)+'</strong>'+badge(item)+'</div>'+
  '<div class="path manualPath"><bdi>'+esc(path)+'</bdi></div>'+
  '<div class="summary manualStats">'+facts.map(([label,value])=>'<div><span>'+label+'</span><b>'+esc(value)+'</b></div>').join('')+'</div>'+
  (singleModel?'':'<div class="ai"><div class="aihead">'+ico(validAI(basis)?'spark':'info')+esc(description)+'</div><p>'+esc(evidence)+'</p></div>')+
  '<div class="manualRisk"><strong>'+(singleModel?'仅将此模型目录移至废纸篓':'将整个目录及其全部内容移至废纸篓')+'</strong>'+
  '<p>'+esc(singleModel?preview.impact:report?.impact||preview.impact||item.impact)+'</p><p>'+esc(warning)+'</p>'+
  '<p>清空废纸篓后，无法通过栗子恢复。</p></div>'+
  '<label class="manualLabel" for="manualName">请输入完整目录名 <bdi>'+esc(basename)+'</bdi> 确认</label>'+
  '<input id="manualName" type="text" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" aria-describedby="manualTip">'+
  '<small id="manualTip" role="status">需完全一致，区分大小写和空格。</small>',
  [['返回查看',back],['访达定位',()=>api('/api/reveal',{path}),'mini','folder'],['移至废纸篓',move,'gold','trash']]);
 modal.classList.add('wide');
 const submit=$('modalFoot').lastElementChild,field=$('manualName');
 submit.disabled=true;
 function compare(){
  const match=field.value===basename;
  submit.disabled=!match;
  field.setAttribute('aria-invalid',!!field.value&&!match);
  setText($('manualTip'),match?'目录名一致。点击后会再次核对目录状态。':field.value?'目录名不一致，请检查大小写和空格。':'需完全一致，区分大小写和空格。')
 }
 field.oninput=e=>{if(e.isComposing){submit.disabled=true;return}compare()};
 field.oncompositionend=compare;
 async function move(){
  if(operation||submit.disabled||!field.isConnected||field.value!==basename)return;
  if(unavailable()||!current())return feedback('项目已变化或任务进行中，请稍后重新核对。');
  const name=field.value;
  operation=true;$('closeModal').disabled=true;
  show('正在重新核对目录','<p>路径或文件发生变化时将停止移动。</p>');
  const buttons=[['清理记录',()=>{closeDialog();switchPage('log')}],['完成',closeDialog,'gold']];
  try{
   const result=await api('/api/manual/move',{id,path,confirm:preview.ticket,name});
   if(result?.ok!==true)throw Error('未收到移动结果，请核对原目录和清理记录。');
   show('整个目录已移至废纸篓','<div class="path">'+esc(path)+'</div>'+
    '<p>请先检查相关应用。清空废纸篓前，可从清理记录尝试恢复到原位置。</p>',buttons)
  }catch(error){
   show('未确认移除成功','<p>'+esc(error.message)+'</p><p>请核对清理记录与原目录，再决定是否重试。</p>',buttons)
  }finally{
   operation=false;$('closeModal').disabled=false;await refresh()
  }
 }
}

async function treePreview(item){
 const current=rowsByID.get(item.id);
 if(unavailable())return feedback('请等待当前任务结束');
 if(!current||current.path!==item.path||(!readyTree(current)&&!ignoredTree(current)))return feedback('工作树状态已变化，请重新查看详情');
 item=current;
 operation=true;
 show('正在核对工作树','<p>正在确认登记、提交、分支合并情况和被忽略的本地项目。</p>');
 $('closeModal').disabled=true;
 let preview;
 try{preview=await api('/api/tree/check',{id:item.id})}
 catch(error){show('暂时保留这棵工作树','<p>'+esc(error.message)+'</p>',[['返回详情',()=>detail(item.id),'gold']]);return}
 finally{operation=false;$('closeModal').disabled=false}
 const code=(preview.head||'').slice(0,8);
 const list=(preview.ignored||[]).map(path=>'<div>'+esc(path)+'</div>').join('');
 const actions=[['返回详情',()=>detail(item.id)],['访达定位',()=>api('/api/reveal',{id:item.id}),'mini','folder']];
 const body='<div class="path">'+esc(item.path)+'</div><p>分支　'+esc(item.branch)+'　·　提交 '+esc(code)+'</p>'+
  summaryPanel(rowsByID.get(item.id)||item)+localFacts(item)+
  '<h3>Git 忽略项 · '+preview.count+'</h3>'+(list?'<div class="path">'+list+'</div>':'<p>未发现被忽略的文件。</p>');
 if(!readyTree(item)||!preview.movable||!preview.ticket){
  if(hasArtifacts(item))actions.push(['整理产物',()=>artifactPreview(item),'gold','package']);
  show('建议保留工作树',body+'<p class="confirmtext">当前不移动整棵工作树。'+esc(item.reason||'请先在访达中核对 Git 忽略项。')+'</p>',actions);return
 }
 actions.push(['移至废纸篓',async()=>{
  if(operation||!$('consent')?.checked)return;
  if(unavailable()||!readyTree(rowsByID.get(item.id))||rowsByID.get(item.id).path!==item.path)return feedback('工作树状态已变化，请重新核对');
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
// Artifact tickets and selections stay inside this dialog. They never enter
// the ordinary cleanup set, or the separate whole-worktree confirmation.
async function artifactPreview(item){
 if(unavailable())return feedback('请等待当前任务结束');
 const current=rowsByID.get(item.id);
 if(!hasArtifacts(current)||current.path!==item.path)return feedback('产物状态已变化，请重新扫描');
 operation=true;
 show('正在核对本地产物','<p>正在检查文件状态和独占空间，不读取文件内容。</p>');
 $('closeModal').disabled=true;
 let preview;
 try{
  preview=await api('/api/artifacts/check',{id:item.id});
  const files=preview.files||[];
  if(!files.length)throw Error('目前没有可单独整理的文件。请重新扫描查看最新结果。');
  const ids=new Set();
  for(const file of files){
   if(!file.id||ids.has(file.id)||!file.relative?.startsWith('.local/')||file.relative.split('/').some(part=>!part||part==='.'||part==='..'))throw Error('核对清单无效，请重新检查工作树。');
   ids.add(file.id)
  }
  if(!preview.ticket)throw Error('未取得本次核对凭据，请重试。')
 }catch(error){
  show('暂时保留本地产物','<p>'+esc(error.message)+'</p>',[['关闭',closeDialog],['返回详情',()=>detail(item.id),'gold']]);
  return
 }finally{operation=false;$('closeModal').disabled=false}
 const files=preview.files.sort((a,b)=>b.private-a.private||a.relative.localeCompare(b.relative));
 const choices=new Set(),kinds=new Map();
 files.forEach((file,index)=>{
  if(!kinds.has(file.kind))kinds.set(file.kind,[]);
  kinds.get(file.kind).push(index)
 });
 const categories=[...kinds];
 const total=sum(files,'private');
 const valid=()=>{
  const latest=rowsByID.get(item.id);
  return !unavailable()&&hasArtifacts(latest)&&latest.path===item.path
 };
 function fileRow(index,confirming){
  const file=files[index];
  const title=esc(file.relative);
  const body='<span class="artifactText"><bdi>'+title+'</bdi><small>'+esc(file.kind)+'　·　'+
   (file.modified?'修改于 '+dateTime(file.modified):'修改时间未知')+'　·　占用 '+size(file.size)+'</small>'+
   '<span>'+esc(file.reason)+'</span></span><strong>独占 '+size(file.private)+'</strong>';
  return '<div class="artifactRow">'+(confirming?'<div class="fileLine">'+body+'</div>':
   '<label class="fileLine"><input type="checkbox" data-artifact="'+index+'" '+(choices.has(file.id)?'checked':'')+'>'+body+'</label>')+
   '<button class="mini revealArtifact" data-reveal-file="'+index+'" aria-label="访达定位 '+title+'" title="访达定位">'+ico('folder')+'</button></div>'
 }
 function locateFiles(){
  $('artifactFiles').onclick=async event=>{
   const button=event.target.closest('[data-reveal-file]');
   if(!button)return;
   const file=files[Number(button.dataset.revealFile)];
   button.disabled=true;
   try{await api('/api/reveal',{path:item.path+'/'+file.relative})}
   catch(error){if(button.isConnected)feedback(error.message)}
   finally{button.disabled=false}
  }
 }
 function heading(){
  const latest=rowsByID.get(item.id)||item;
  const {source,marker}=localUse(latest);
  return '<div class="artifactHead"><strong>'+(marker?'<em class="guess">'+marker+'</em>':'')+esc(labels(latest))+'</strong><div class="path">'+esc(item.path)+'</div></div>'+
   summaryPanel(latest)+'<p class="artifactSource">工作树用途依据　'+esc(source)+'　·　文件类别与影响来自本机规则</p>'
 }
 function choose(){
  const groups=categories.map(([kind,indexes],i)=>
   '<section class="artifactGroup"><label class="artifactGroupHead"><input type="checkbox" data-kind="'+i+'" aria-label="选择或取消全部'+esc(kind)+'">'+
   '<strong>'+esc(kind)+'</strong><span>'+indexes.length+' 个文件</span><span class="spacer"></span><span>独占 '+size(indexes.reduce((n,index)=>n+files[index].private,0))+'</span></label>'+
   indexes.map(index=>fileRow(index,false)).join('')+'</section>').join('');
  show('整理产物 · '+files.length+' 个文件',heading()+
   '<p>仅在此工作树的 .local 中选取文件，保留源码和目录。按类别勾选前，请核对下方文件与影响。</p>'+
   (categories.length>1?'<div class="jumpKinds">'+categories.map(([kind,indexes],i)=>'<button data-jump="'+i+'">'+esc(kind)+' · '+indexes.length+'</button>').join('')+'</div>':'')+
   '<div id="artifactFiles">'+groups+'</div>',
   [['取消',closeDialog],['下一步',confirmSelection,'gold']]);
  modal.classList.add('artifactModal');
  const counter=document.createElement('div');
  counter.className='artifactCount';counter.setAttribute('aria-live','polite');
  $('modalFoot').prepend(counter);
  const next=$('modalFoot').lastElementChild;
  const box=$('artifactFiles'),members=box.querySelectorAll('[data-artifact]');
  $('modalBody').querySelectorAll('[data-jump]').forEach(button=>{
   button.onclick=()=>box.querySelectorAll('.artifactGroup')[Number(button.dataset.jump)].scrollIntoView({block:'start'})
  });
  function recompute(){
   const bytes=files.reduce((n,file)=>n+(choices.has(file.id)?file.private:0),0);
   for(const check of box.querySelectorAll('[data-kind]')){
    const indexes=categories[Number(check.dataset.kind)][1];
    const count=indexes.filter(index=>choices.has(files[index].id)).length;
    check.checked=count===indexes.length;
    check.indeterminate=count>0&&!check.checked
   }
   counter.innerHTML='已选 <b>'+choices.size+'</b> 个，独占 <b>'+size(bytes)+'</b><small>未选 '+(files.length-choices.size)+' 个，独占 '+size(total-bytes)+'</small>';
   next.disabled=!choices.size
  }
  box.onchange=event=>{
   const target=event.target;
   if(!target.matches('[data-kind],[data-artifact]'))return;
   const indexes=target.hasAttribute('data-kind')?categories[Number(target.dataset.kind)][1]:[Number(target.dataset.artifact)];
   for(const index of indexes){
    if(target.checked)choices.add(files[index].id);else choices.delete(files[index].id)
   }
   if(target.hasAttribute('data-kind'))for(const check of members)check.checked=choices.has(files[Number(check.dataset.artifact)].id);
   recompute()
  };
  locateFiles();recompute()
 }
 function confirmSelection(){
  if(!choices.size)return;
  if(!valid())return feedback('工作树状态已变化或正在扫描，请稍后重新核对。');
  const indexes=files.map((_,index)=>index).filter(index=>choices.has(files[index].id));
  const chosen=indexes.map(index=>files[index]);
  const ids=chosen.map(file=>file.id);
  show('确认移走 '+ids.length+' 个产物 · 独占 '+size(sum(chosen,'private')),heading()+
   '<p class="confirmtext">下列文件将移到废纸篓。日志、测试结果或压缩包可能是唯一副本，清空废纸篓后无法通过栗子恢复。请逐项核对。</p>'+
   '<div id="artifactFiles">'+indexes.map(index=>fileRow(index,true)).join('')+'</div>'+
   '<label class="agree fileConsent"><input type="checkbox" id="fileConsent">我已确认不再需要这些文件</label>',
   [['返回选择',choose],['移至废纸篓',()=>move(ids),'gold','trash']]);
  modal.classList.add('artifactModal');
  locateFiles();
  const submit=$('modalFoot').lastElementChild;
  submit.disabled=true;
  $('fileConsent').onchange=event=>submit.disabled=!event.target.checked
 }
 async function move(ids){
  if(operation||!$('fileConsent')?.checked)return;
  if(!valid())return feedback('工作树状态已变化或正在扫描，请稍后重新核对。');
  operation=true;$('closeModal').disabled=true;
  const token={confirm:preview.ticket};
  show('正在逐项核对产物','<progress id="fileProgress" value="0" max="'+ids.length+'"></progress><p id="fileStatus" role="status">已核对 0 / '+ids.length+' 项</p><p>会重新核对文件和 Git 状态。未选择的文件和工作树目录保持原位。</p>',[
   ['完成当前项后停止',async()=>{await api('/api/artifacts/stop',token);stop.disabled=true;stop.textContent='正在停止…'}]
  ]);
  const bar=$('fileProgress'),status=$('fileStatus'),stop=$('modalFoot').lastElementChild;
  let nextPoll,done=false;
  async function progress(){
   try{
    const p=await api('/api/artifacts/status',token);
    bar.value=p.checked;
    setText(status,'已核对 '+p.checked+' / '+ids.length+' 项　·　已移至废纸篓 '+p.moved+' 个文件');
   }catch{}
   if(!done)nextPoll=setTimeout(progress,700)
  }
  nextPoll=setTimeout(progress,400);
  try{
   const result=await api('/api/artifacts/move',{id:item.id,ids,confirm:preview.ticket,path:item.path});

   const failed=result.failed||[];
   const remaining=ids.length-result.moved;
   const title='已移至废纸篓 '+result.moved+' 个文件'+(remaining?' · '+remaining+' 个未完成':'');
   show(title,(result.moved?'<p>工作树已保留。清空废纸篓前，可以从清理记录尝试恢复文件。</p>':'')+
    failed.map(message=>'<p class="confirmtext">'+esc(message)+'</p>').join(''),
    [['清理记录',()=>{closeDialog();switchPage('log')}],['完成',closeDialog,'gold']])
  }catch(error){
   show('未能确认产物整理结果','<p>'+esc(error.message)+'</p><p>请先核对清理记录和原目录，再重新扫描。</p>',
    [['清理记录',()=>{closeDialog();switchPage('log')}],['关闭',closeDialog,'gold']])
  }finally{done=true;clearTimeout(nextPoll);operation=false;$('closeModal').disabled=false;await refresh()}
 }
 choose()
}
function plan(confirming){
 const list=picked().sort((first,second)=>second.private-first.private);
 if(!list.length){closeDialog();return}
 if(list.some(i=>!canMove(i)))return previewForced(list);
 const rows=list.map(item=>'<div class="choice">'+appIcon(item.icon)+'<div class="nametext"><strong>'+esc(item.name)+'</strong><small><bdi>'+esc(short(item.path))+'</bdi></small>'+
  '<div class="choiceSummary" data-live="'+esc(item.id)+'"><em data-label>'+esc(aiLabel(item))+'</em>　<span data-summary>'+esc(summary(item))+'</span></div>'+
  '<details class="verification"'+(projectItem(item)?' open':'')+'><summary>本机依据与清理影响</summary>'+localFacts(item)+'</details></div><b>'+size(item.private)+'</b><button class="link" data-remove="'+item.id+'" aria-label="移出清单">'+ico('close')+'</button></div>').join('');
 const count=list.filter(item=>item.risk==='review').length;
 const buttons=[['返回',closeDialog]];
 if(!state.scanning)buttons.push([confirming?'确认移至废纸篓':'继续确认',confirming?commit:()=>plan(true),'gold','trash']);
 const top=list[0],aiCount=list.filter(validAI).length;
 const deps=list.filter(it=>it.group==='deps').length;
 show((confirming?'确认移至废纸篓':'清理方案')+' · '+list.length+' 项','<div class="ai overview"><div class="aihead">'+ico('spark')+'<span id="planCoverage">'+(aiCount?'AI 已总结 '+aiCount+' 项':'基础规则')+'</span><span class="spacer"></span>预计释放 '+size(sum(list,'private'))+'</div><p>最大项为 '+esc(top.name)+'，占 '+size(top.private)+'。'+(deps?'包含 '+deps+' 个项目依赖目录，构建前需重新安装。':'不含项目依赖。')+'整棵工作树和容器数据不在此清单中。</p></div><p>需自行清空废纸篓后才会释放空间。可逐项移出清单。</p>'+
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
function historyView(){window.kuriRecovery.render()}
function filterTrees(filter){
 treeFilter=treeFilter===filter?'all':filter;
 if(filter==='all'){codexOnly=false;$('query').value=''}
 $('rows').scrollTop=0;
 paint()
}
function init(){
 document.querySelectorAll('[data-icon]').forEach(el=>el.innerHTML=ico(el.dataset.icon));
 document.querySelectorAll('[data-page]').forEach(button=>button.onclick=()=>switchPage(button.dataset.page));
 $('header').onmousedown=event=>{if(event.button===0&&!event.target.closest('button,input'))window.webkit?.messageHandlers?.drag?.postMessage('drag')};
 $('groups').innerHTML=Object.entries(groups).map(([id,name])=>'<button data-group="'+id+'" class="'+(id===group?'active':'')+'">'+name+'</button>').join('');
 const groupViews=new Map();
 $('groups').onclick=e=>{
  const btn=e.target.closest('[data-group]');if(!btn||!state||btn.dataset.group===group)return;
  groupViews.set(group,{treeFilter,codexOnly,query:$('query').value,sort:$('sort').value,scroll:$('rows').scrollTop});
  group=btn.dataset.group;
  const saved=groupViews.get(group);
  treeFilter=saved?.treeFilter||'all';codexOnly=!!saved?.codexOnly;
  $('query').value=saved?.query||'';$('sort').value=saved?.sort||'smart';
  $('groups').querySelectorAll('button').forEach(el=>el.classList.toggle('active',el===btn));
  paint();$('rows').scrollTop=saved?.scroll||0
 };
 $('query').oninput=()=>{if(state){$('rows').scrollTop=0;group==='worktree'?paint():table()}};
 $('sort').onchange=()=>{$('sortText').textContent=$('sort').selectedOptions[0].textContent;$('rows').scrollTop=0;table()};
 $('choose').onclick=()=>preset(low());
 $('deep').onclick=()=>preset(deep());
 $('analysis').onclick=analysisView;
 $('filterArtifacts').onclick=()=>filterTrees('artifacts');
 $('filterReady').onclick=()=>filterTrees('ready');
 $('contextBar').onclick=e=>{
  if(e.target.closest('#codexOnly')){codexOnly=!codexOnly;$('rows').scrollTop=0;paint()}
  else if(e.target.closest('#resetTrees'))filterTrees('all')
 };
 $('force').onclick=()=>previewForced(picked());
 $('pickVisible').onclick=()=>{
  const unpick=visibleScan.every(i=>selected.has(i.id));
  for(const item of visibleScan){if(unpick)selected.delete(item.id);else selected.add(item.id)}
  selection();table()
 };
 $('clear').onclick=()=>{selected.clear();selection();table()};
 $('settings').onclick=()=>settings();$('explain').onclick=explain;
 $('storage').onclick=()=>switchPage('map');$('closeModal').onclick=closeDialog;
 $('retryDocker').onclick=async()=>{
  const btn=$('retryDocker');btn.disabled=true;btn.textContent='正在刷新…';
  try{await api('/api/docker',{});window.autoBoard?.invalidate();await refresh()}catch(err){toast(err.message)}
  finally{btn.disabled=false;btn.textContent='刷新容器统计'}
 };
 modal.oncancel=event=>{if(operation)event.preventDefault()};
 providers.init();
 $('scan').onclick=async event=>{try{await api(state.scanning?'/api/stop':'/api/scan',event.altKey?{confirm:'full'}:{});selected.clear();await refresh()}catch(err){toast(err.message)}};
 $('rows').onclick=e=>{
  const choice=e.target.closest('[data-select]');
  if(choice){toggle(choice.dataset.select);return}
  const row=e.target.closest('[data-id]');
  if(!row)return;
  const item=rowsByID.get(row.dataset.id),action=e.target.closest('[data-tree]')?.dataset.tree;
  if(!item)return;
  if(e.target.closest('[data-analyze]'))return analyzeTarget(item);
  if(e.target.closest('[data-manual]'))return manualCheck(item,null);
  if(action==='files')return artifactPreview(item);
  if(action==='ready'||action==='ignored')return treePreview(item);
  detail(item.id)
 };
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
