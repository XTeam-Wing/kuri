'use strict';
window.kuriAuto=(()=>{
 const max=1000, chunk=40;
 const root=()=>document.getElementById('autoPage');
 const labels={all:'全部',yes:'推荐清理',maybe:'需复核',manual:'手动删除',hold:'仅分析',picked:'已选'};
 const icons={cache:'cache',artifact:'git',temp:'folder',protected:'guard'};
 const kinds={cache:'缓存',artifact:'工作树产物',temp:'临时项',protected:'受保护'};
 const headings={scanning:'正在扫描',analyzing:'正在分析',ready:'待审核清单',moving:'正在永久删除',done:'处理结果',error:'未能完成'};
 const steps=['扫描','分析','待审核','执行'];
 const index={scanning:0,analyzing:1,ready:2,moving:3,done:4,error:-1};
 const n=x=>Number(x||0).toLocaleString('zh-CN');
 const total=(items,key='private')=>items.reduce((s,r)=>s+Math.max(0,Number(r[key])||0),0);
 function rank(r){
  if(r.kind==='protected'&&r.force===true&&r.itemID&&canForce(rowsByID.get(r.itemID)))return 'manual';
  if(!['cache','artifact','temp'].includes(r.kind)||!r.id||!r.path)return 'hold';
  // An explicit server recommendation is required. Logs and other work
  // products are never preselected, regardless of any AI description.
  if(r.selected!==true)return 'maybe';
  if(r.kind==='artifact'&&!['工具缓存','下载包','下载分片'].includes(r.tag))return 'maybe';
  if(r.kind==='temp'&&!['应用缓存','构建产物'].includes(r.tag))return 'maybe';
  return 'yes'
 }
 const order={yes:0,maybe:1,manual:2,hold:3};
 const checked=new Set(),expanded=new Set();
 let plan={},groups=[],all=[],tab='all',filter='',shown=chunk,ready=false,locked=false;
 const selectedRows=()=>all.filter(r=>checked.has(r.id)&&rank(r)!=='hold');
 // Whole directories are an explicit selection, separate from the
 // ordinary select-all action. In the manual tab users can batch-select them.
 const bulkRows=()=>groups.flatMap(g=>g.items).filter(r=>rank(r)!=='hold'&&(rank(r)!=='manual'||tab==='manual'||tab==='picked'));
 const add=(group)=>group.items.filter(r=>checked.has(r.id));
 function commonFolder(rows){
  let parts=(rows[0].path||'').split('/').slice(0,-1);
  for(const row of rows){
   const p=(row.path||'').split('/');
   let i=0;
   while(i<parts.length&&i<p.length-1&&parts[i]===p[i])i++;
   parts.length=i
  }
  return parts.join('/')
 }
 function collect(rows){
  const byTask=new Map();
  for(const [index,r] of rows.entries()){
   const bucket=rank(r),merge=r.kind==='artifact'||r.kind==='temp';
   // Never combine unrelated projects by name. Without a stable source,
   // only merge like temporary items in the very same physical folder.
   const source=r.itemID||(r.kind==='temp'&&r.owner?JSON.stringify([r.owner,(r.path||'').split('/').slice(0,-1)]):null);
   const key=merge&&source?JSON.stringify([r.kind,bucket,source,r.purpose,r.impact]):JSON.stringify(['row',index]);
   if(!byTask.has(key))byTask.set(key,{key,bucket,items:[]});
   byTask.get(key).items.push(r)
  }
  const result=[...byTask.values()];
  for(const g of result){
   g.items.sort((a,b)=>b.private-a.private);
   const r=g.items[0],multi=g.items.length>1;
   g.name=(multi?r.purpose||kinds[r.kind]:r.name)||r.owner||kinds[r.kind]||'待核对项目';
   g.owner=r.owner&&r.owner!==g.name?r.owner:'';
   g.path=multi?commonFolder(g.items):r.path;
   g.bytes=total(g.items);
   g.allocated=total(g.items,'size');
   g.modified=Math.max(0,...g.items.map(r=>r.modified||0));
  }
  result.sort((a,b)=>order[a.bucket]-order[b.bucket]||b.bytes-a.bytes||b.allocated-a.allocated);
  result.forEach((g,i)=>g.index=i);
  return result
 }
 function mount(){
  root().innerHTML=`
   <div class="au-head">
    <section id="auScene"><div class="sky"></div><div id="auMetric"></div></section>
    <section class="au-flow"><div id="auSteps"></div><div id="auStatus" role="status"></div><div id="auActions"></div></section>
   </div>
   <section class="au-panel">
    <div class="au-tools"><div id="auTabs"></div><label class="search">${ico('search')}<input type="search" id="auSearch" autocomplete="off" placeholder="搜索项目或路径" aria-label="搜索项目或路径"></label></div>
    <div id="auShortcuts" hidden></div>
    <div id="auRows"></div>
   </section>
   <div class="au-foot" id="auFoot"></div>`;
  $('auSearch').oninput=e=>{filter=e.target.value.trim().toLowerCase();shown=chunk;paintList(true);paintTools()};
  root().addEventListener('click',onClick);
  root().addEventListener('change',onChange)
 }
 const action=(name,text,icon='',style='mini',disabled=false)=>'<button class="'+style+'" data-au="'+name+'" '+(disabled?'disabled':'')+'>'+(icon?ico(icon):'')+text+'</button>';
 function paintHead(){
  const {phase,message,completed,total:count,failed,moved}=plan;
  const progress=phase==='scanning'||phase==='analyzing'||phase==='moving';
  const current=index[phase];
  const picks=selectedRows();
  const canReview=all.filter(r=>rank(r)==='maybe'&&!checked.has(r.id)).length;
  const ai=all.filter(r=>r.ai&&r.provider&&r.provider!=='rules').length;
  const value=phase==='done'?n(moved)+' <small>项已永久删除</small>':phase==='error'||phase==='scanning'&&!completed?'—':progress?
   n(completed)+' <small>'+(count?' / '+n(count):'项')+'</small>':size(uniqueBytes(picks)).replace(' ',' <small>')+'</small>';
  const note=ready?'已选 '+n(picks.length)+' 项'+(canReview?' · 另有 '+n(canReview)+' 项需复核':' · 确认后永久删除'):
   phase==='done'?(failed?.length?'未完成 '+n(failed.length)+' 条 · 请核对下方原因':'已删除项无法恢复'):
   phase==='moving'?'已删除 '+n(moved)+' 项 · 完成当前项后可停止':'审核并确认后才会永久删除';
  render('auMetric','<span>'+(ready?'已选项目 · 独占空间':headings[phase]||'自动清理')+'</span><strong>'+value+'</strong><span>'+note+'</span>');
  render('auSteps',steps.map((text,i)=>'<span class="'+(i<current?'past':i===current?'now':'')+'"><b>'+(i<current?ico('check'):i+1)+'</b>'+text+'</span>').join('<i></i>'));
  const fallback=ready?'已选中推荐项，可调整清理范围。':phase==='done'?'本次处理已结束。已删除的项目无法恢复。':phase==='error'?'本次分析未完成，请重新分析。':'正在核对目录与文件身份。';
  render('auStatus','<span>'+esc(message||fallback)+'</span>'+(progress?'<progress aria-label="处理进度" '+(count>0?'max="'+Number(count)+'" value="'+Number(completed||0)+'"':'')+'></progress>':''));
  const modelNote=ai?'AI 已总结 '+n(ai)+' 项':'基础规则';
  render('auActions',(progress||plan.background&&ready?
   action('stop',phase==='moving'?'停止执行':phase==='scanning'?'停止扫描':'停止分析','','mini',locked):
   action('refresh','重新分析','refresh','mini',locked))+
   (!progress?'<button data-au="settings" class="link" title="启用自动分析后按批发送去标识的归类证据，可能产生费用">'+ico('settings')+'AI 服务设置</button>':'')+
   '<span class="au-mode">'+ico(ai?'spark':'guard')+modelNote+'</span>')
 }
 function paintTools(){
  const counts={all:all.length,yes:0,maybe:0,manual:0,hold:0,picked:checked.size};
  for(const r of all)counts[rank(r)]++;
  render('auTabs',Object.keys(labels).filter(k=>ready||k!=='picked').map(k=>
   '<button data-filter="'+k+'" aria-pressed="'+(tab===k)+'">'+labels[k]+' <span>'+n(counts[k])+'</span></button>').join(''));
  const manual=selectedRows().filter(r=>rank(r)==='maybe').length;
  const forced=selectedRows().filter(r=>rank(r)==='manual').length;
  paintShortcuts();
  const notice='<span class="au-warning">'+ico('info')+'确认后永久删除</span>';
  const available=bulkRows();
  const full=available.length>0&&available.every(r=>checked.has(r.id));
  const pick=action('all',(full?'取消全选':tab==='manual'?'全选手动项':tab==='all'&&counts.manual?'全选常规项':'全选可清理项')+' · '+n(available.length),'','link au-select-all',!available.length||locked)+
   (counts.yes?action('recommend','仅选推荐','','link',locked):'')+action('clear','清空选择','','link',!checked.size||locked);
  const selected='<span class="au-sel">已选 <b>'+n(checked.size)+'</b> 项'+(forced?' · 含 '+n(forced)+' 项强删':manual?' · 含 '+n(manual)+' 项需复核':'')+'</span>';

  const note=plan.phase==='done'||plan.phase==='error'?'已删除的项目未经过废纸篓，无法恢复。':
   plan.phase==='moving'?'可停止后续操作，已经删除的项目无法恢复。':'此阶段只分析，不删除。确认后所选项目会永久删除，无法恢复。';
  render('auFoot',ready?pick+notice+'<span class="spacer"></span>'+selected+'<span class="au-gain">'+size(uniqueBytes(selectedRows()))+'</span>'+
   action('confirm',forced?'核对并删除':'一键清理',forced?'trash':'wand',forced?'gold with-force':'gold',!checked.size||!plan.version||plan.expired&&forced!==checked.size||locked):
    '<span class="au-sel">'+note+'</span>'+(plan.phase==='done'||plan.phase==='error'?'<span class="spacer"></span>'+action('log','清理记录','clock','link'):''))
 }
 // Only the server's individually reviewed worktree files qualify. Never
 // infer eligibility from a suffix, a folder prefix or a model response.
 function oldFiles(category){
  const before=Date.now()/1000-7*86400;
  return groups.flatMap(g=>g.items).filter(r=>{
   if(r.kind!=='artifact'||rank(r)!=='maybe'||!(r.modified>0&&r.modified<=before))return false;
   const local=r.path.split('/.local/').at(-1);
   if(/(?:^|[./_ -])(?:logs?|ndjson|jsonl|reports?|junit|test[-_ ]?(?:reports?|results?)|coverage)(?:[./_ -]|$)|日志|测试(?:报告|记录|结果)/i.test(local))return false;
   return category==='downloads'?['下载包','下载分片'].includes(r.tag):r.tag==='压缩包'
  })
 }
 function paintShortcuts(){
  const buttons=[];
  if(ready&&(tab==='all'||tab==='maybe')){
   for(const [key,title] of [['downloads','旧下载'],['archives','旧压缩包']]){
    const files=oldFiles(key);
    if(!files.length)continue;
    const on=files.every(r=>checked.has(r.id));
    buttons.push('<button data-quick="'+key+'" aria-pressed="'+on+'" '+(locked?'disabled':'')+'>'+
     (on?'取消':'选择')+title+' <span>'+n(files.length)+' 项 · '+size(total(files))+'</span></button>')
   }
  }
  $('auShortcuts').hidden=!buttons.length;
  render('auShortcuts',buttons.length?'<span title="仅选当前筛选结果中至少七天未修改的工作树下载包、分片或压缩包，含折叠组。">当前筛选 · ≥ 7 天未修改 · 独占</span>'+
   buttons.join('')+'<button data-au="paths" '+(!checked.size?'disabled':'')+'>查看已选路径'+ico('next')+'</button>':'')
 }
 function selector(g,i=-1){
  if(g.bucket==='hold')return '<span class="au-guard" title="不自动勾选，可在详情核对操作">'+ico('info')+'</span>';
  if(!ready)return '';
  const list=i<0?g.items:[g.items[i]],count=list.filter(r=>checked.has(r.id)).length;
  return '<input class="au-tick" type="checkbox" aria-label="选择 '+esc(i<0?g.name:list[0].name)+'" data-group-index="'+g.index+'" data-entry="'+i+'" '+
   (count===list.length?'checked':count?'data-partial':'')+(locked?' disabled':'')+'>'
 }
 const pathText=path=>path?'<bdi class="au-path" title="'+esc(path)+'">'+esc(short(path))+'</bdi>':'';
 function aiText(r){
  if(!r.ai||r.provider==='rules'||!r.provider)return '';
  return '<div class="au-ai">'+ico('spark')+'<b>'+esc(providers.label(r.provider))+'</b><span>'+esc(r.ai)+'</span></div>'
 }
 function canInspect(g){
  const id=g?.items[0]?.itemID;
  return ready&&!locked&&['manual','hold'].includes(g?.bucket)&&g.items.length===1&&id&&rowsByID.has(id)
 }
 function groupHTML(g){
  const r=g.items[0],multi=g.items.length>1,open=expanded.has(g.key);
  const maybe=g.bucket==='maybe',hold=g.bucket==='hold',manual=g.bucket==='manual';
  const tree=manual&&r.tag==='worktree',volume=manual&&r.tag==='docker';
  const forceButton=manual&&ready?'<button class="au-force" data-force-index="'+g.index+'" '+(locked?'disabled':'')+'>'+(tree?'删除整树':volume?'删除此卷':'强制删除')+'</button>':'';
  const uniqueReason=g.items.every(i=>i.reason===r.reason);
  const why=uniqueReason?r.reason:maybe?'可能包含唯一副本，展开核对每项用途。':'展开查看各项依据。';
  const commonAI=g.items.every(i=>i.ai===r.ai&&i.provider===r.provider);
  const selected=add(g),count=selected.length;
  const tag='<span class="au-tag '+g.bucket+'">'+labels[g.bucket]+'</span>';
  const files=multi?'<button class="au-more" data-expand="'+g.index+'" aria-expanded="'+open+'">'+
   (ready&&!hold?'已选 '+n(count)+' / ':'')+n(g.items.length)+' 项'+(count&&count!==g.items.length?' · 已选 '+size(total(selected)):'')+ico('down')+'</button>':'';
  const contents=[r.purpose,why,r.impact].filter((s,i,a)=>s&&s!==g.name&&a.indexOf(s)===i);
  const detail=multi&&open?'<div class="au-files">'+g.items.map((file,i)=>
   '<div>'+selector(g,i)+'<div><bdi>'+esc(file.name)+'</bdi>'+pathText(file.path)+(!uniqueReason?'<small>'+esc(file.reason)+'</small>':'')+
   (commonAI?'':aiText(file))+'</div><span>'+size(file.private)+'<small>'+when(file)+'</small></span></div>').join('')+'</div>':'';
  return '<article class="au-group '+(count?'au-picked':'')+'"><div class="au-line">'+selector(g)+appIcon(manual?(tree?'git':volume?'docker':'folder'):icons[r.kind]||'guard')+
   '<div class="au-core"><div class="au-title"><strong>'+esc(g.name)+'</strong>'+tag+
   (g.owner?'<span class="au-origin" title="'+esc(g.owner)+'">'+esc(g.owner)+'</span>':'')+files+'</div>'+
   (multi&&g.path?'<div class="au-parent">所在位置 '+pathText(g.path)+'</div>':pathText(g.path))+(contents.length?'<div class="au-reason">'+contents.map(esc).join(' · ')+'</div>':'')+
   (commonAI?aiText(r):'<span class="au-ai">展开查看逐项分析</span>')+'</div>'+
   '<div class="au-amount"><b>'+size(hold||volume?g.allocated:g.bytes)+'</b><span>'+(volume?'引擎统计':hold?'占用 · 不计入':'独占 · 共 '+size(g.allocated))+'</span><span>'+when(g)+'</span>'+
   forceButton+(canInspect(g)?'<button class="au-more" data-inspect-index="'+g.index+'">查看详情'+ico('next')+'</button>':'')+'</div></div>'+detail+'</article>'
 }
 function paintList(reset=false){
  const problems=(plan.failed||[]).map(message=>'<li>'+esc(message)+'</li>').join('');
  const failures=problems?'<details class="au-fail" open><summary>未完成的项目 · '+n(plan.failed.length)+'</summary><ul>'+problems+'</ul></details>':'';
  // Filter before grouping. Selecting a search result must never select
  // hidden siblings from the same checkout or batch of temporary files.
  groups=collect(all.filter(r=>(tab==='all'||(tab==='picked'?checked.has(r.id):rank(r)===tab))&&
    (!filter||[r.owner,r.name,r.path,r.purpose,r.reason].join(' ').toLowerCase().includes(filter))));
  let body=groups.slice(0,shown).map(groupHTML).join('');
  if(!all.length&&plan.phase==='scanning'){
   body='<div class="au-scanning" role="status"><i class="spin">'+ico('refresh')+'</i><strong>正在扫描磁盘</strong>'+
    '<span>正在核对缓存、工作树和临时文件。生成清单后，由你决定删除哪些项目。</span></div>'
  }
  if(groups.length>shown)body+=action('more','再显示 '+Math.min(chunk,groups.length-shown)+' 组','','mini au-next');
  const empty=filter||tab!=='all'?'没有符合条件的项目。':plan.phase==='done'?'本次处理已结束。已删除的项目未经过废纸篓，无法恢复。':
   plan.phase==='error'?'请根据提示重新分析。':plan.phase==='moving'?'正在逐项核对并永久删除，可停止后续操作。':ready?'没有可供审核的项目。':'正在整理清单…';
  render('auRows',failures+(body||'<div class="emptymsg">'+empty+'</div>'));
  for(const checkbox of $('auRows').querySelectorAll('[data-partial]'))checkbox.indeterminate=true;
  if(reset)$('auRows').scrollTop=0
 }
 function paint(reset=false){
  paintHead();paintList(reset);paintTools()
 }
 function choose(items,on){
  if(!ready||locked)return;
  let capped=false;
  for(const r of items){
   if(rank(r)==='hold')continue;
   if(!on)checked.delete(r.id);
   else if(checked.size<max)checked.add(r.id);
   else if(!checked.has(r.id))capped=true
  }
  if(capped){
   $('auRows').__html=null;
   toast('每次最多选择 '+n(max)+' 项。已保留前 '+n(max)+' 项，请核对选择。')
  }
  paint()
 }
 function onChange(e){
  const el=e.target;
  if(!el.matches('.au-tick'))return;
  const g=groups[Number(el.dataset.groupIndex)],i=Number(el.dataset.entry);
  if(!g)return;
  choose(i<0?g.items:[g.items[i]],el.checked)
 }
 function confirmSelection(){
  if(!ready||locked||!plan.version)return;
  const picks=selectedRows(),ids=picks.map(r=>r.id),version=plan.version;
  if(!ids.length||ids.length>max)return;
  const forced=picks.filter(r=>rank(r)==='manual');
  if(forced.length){
   const regular=picks.filter(r=>rank(r)!=='manual');
   if(regular.length&&plan.expired)return toast('常规清单已过期，请重新分析。');
   return previewForced(forced.map(r=>rowsByID.get(r.itemID)),regular,version)
  }
  if(plan.expired)return;
  const manual=picks.filter(r=>rank(r)==='maybe');
  const scope=['cache','artifact','temp'].map(k=>{
   const count=picks.filter(r=>r.kind===k).length;
   return count?kinds[k]+' '+n(count)+' 项':''
  }).filter(Boolean).join(' · ');
  const list=picks.map(r=>'<div class="au-proof"><span><bdi>'+esc(r.name)+'</bdi>'+
   (rank(r)==='maybe'?' <em>需复核</em>':'')+'<bdi class="au-path">'+esc(r.path)+'</bdi>'+
   '<small>'+esc(r.impact||r.reason||r.purpose||'请核对用途与备份。')+'</small></span><b>'+size(r.private)+'</b></div>').join('');
  show('永久删除前，请核对清单','<div id="auConfirm">'+
   '<div class="au-danger-note"><strong>永久删除，不经过废纸篓，无法恢复</strong>'+
   '<div>将删除下列所有已选项目，包括其他筛选下的选择。选中的目录包含其全部内容。</div></div>'+
   '<div class="summary"><div><span>已选项目</span><b>'+n(ids.length)+' 项</b></div><div><span>目录及文件占用</span><b>'+size(total(picks,'size'))+'</b></div><div><span>合计独占</span><b>'+size(total(picks))+'</b></div></div>'+
   '<strong>'+scope+'</strong>'+
   (manual.length?'<p class="confirmtext">含 '+n(manual.length)+' 项主动勾选的复核项，可能包含唯一的日志、压缩包或测试结果。请确认已另行备份。</p>':'')+
   '<p>删除前会核对文件身份与内容变化。已打开的文件可能需等程序关闭后才释放空间。</p>'+list+'</div>',[
   ['返回审核',closeDialog],['永久删除 '+n(ids.length)+' 项',async()=>{
    if(locked||!ready||plan.expired||plan.version!==version||ids.length!==checked.size||ids.some(id=>!checked.has(id)))return feedback('清单已变化，请返回重新核对。');
    closeDialog();await act(()=>autoExecute(ids))
   },'mini au-delete','trash']
  ]);
  modal.classList.add('wide');
  const foot=$('modalFoot');
  foot.firstElementChild.focus({preventScroll:true});
  foot.lastElementChild.onkeydown=event=>{if(event.key==='Enter')event.preventDefault()}
 }
 async function act(handler){
  if(locked)return;
  locked=true;paint();
  try{await handler()}catch(error){feedback(error.message||'未能完成操作，请重新分析。')}
  finally{locked=false;paint()}
 }
 function onClick(e){
  const button=e.target.closest('button');
  if(!button||button.disabled)return;
  if(button.dataset.quick){
   const files=oldFiles(button.dataset.quick);
   return choose(files,!files.every(r=>checked.has(r.id)))
  }
  if(button.dataset.forceIndex!==undefined){
   const g=groups[Number(button.dataset.forceIndex)];
   if(!canInspect(g)||g.bucket!=='manual')return toast('项目已更新，请重新核对。');
   return previewForced([rowsByID.get(g.items[0].itemID)])
  }
  if(button.dataset.inspectIndex!==undefined){
   const g=groups[Number(button.dataset.inspectIndex)];
   if(canInspect(g))detail(g.items[0].itemID,null,g.items[0]);
   else toast('项目已更新，请重新分析。');
   return
  }
  if(button.dataset.filter){tab=button.dataset.filter;shown=chunk;paintList(true);paintTools();return}
  if(button.dataset.expand!==undefined){
   const g=groups[Number(button.dataset.expand)];
   if(!g)return;
   if(expanded.has(g.key))expanded.delete(g.key);else expanded.add(g.key);
   paintList();return
  }
  switch(button.dataset.au){
   case 'all':{
    const available=bulkRows();
    return choose(available,!available.every(r=>checked.has(r.id)))
   }
   case 'recommend':checked.clear();return choose(all.filter(r=>rank(r)==='yes'),true);
   case 'clear':return choose(all,false);
   case 'paths':
    tab='picked';filter='';$('auSearch').value='';shown=chunk;
    paintList(true);
    for(const g of groups)if(g.items.length>1)expanded.add(g.key);
    paintTools();paintList(true);return;
   case 'more':shown+=chunk;return paintList();
   case 'confirm':return confirmSelection();
   case 'refresh':return act(()=>autoRefresh());
   case 'stop':return act(()=>autoStop());
   case 'settings':return settings();
   case 'log':return switchPage('log');

  }
 }
 function update(state){
  if(!state||!root())return;
  if(!$('auRows'))mount();
  const fresh=plan.version!==state.version||(!ready&&state.phase==='ready');
  plan=state;ready=plan.phase==='ready';
  all=Array.isArray(plan.rows)?plan.rows:[];
  if(fresh){
   checked.clear();expanded.clear();filter='';tab='all';shown=chunk;$('auSearch').value='';
   if(ready)for(const r of all)if(rank(r)==='yes'&&checked.size<max)checked.add(r.id);
  }else{
   const ids=new Set(all.filter(r=>rank(r)!=='hold').map(r=>r.id));
   for(const id of checked)if(!ids.has(id))checked.delete(id);
   if(!ready)tab='all'
  }
  paint(fresh)
 }
 return {render:update}
})();
