// The inventory has its own scan lifecycle. Keep temporary-file tickets and
// selections local to this page, separate from the main cleanup plan.
(() => {
 'use strict';
 const root=$('organizePage'),update=$('organizeRefresh');
 const pageSize=50,maxSelect=100;
 const number=n=>Number(n||0).toLocaleString('zh-CN');
 const total=(list,key)=>list.reduce((n,it)=>n+(it[key]||0),0);
 const countOf=(list,noun)=>number(list.length)+' '+noun;
 const isTemp=()=>area==='temp';
 const measured=it=>isTemp()||(!it.main&&!!it.treeID);
 const manual=it=>isTemp()&&it.manual===true&&!it.eligible&&!!it.id;
 const selectable=item=>isTemp()&&!!ticket&&item.eligible&&!item.manual&&!!item.id;
 const selectedFiles=()=>items.filter(it=>chosen.has(it.id)&&selectable(it));
 const current=()=>inventory.groups.find(it=>it.area===area&&it.id===chosenGroup);
 const sourceOf=g=>g.area==='temp'?(g.root||g.subtitle):(g.subtitle||g.root||'');
 const apiPost=(path,body)=>api('/api/organize'+path,body);
 let area='code',scope='',chosenGroup='',ticket='',filter='all',index=0;
 let inventory={groups:[]},items=[],shown=[],chosen=new Set();
 let visible=false,loading=false,detailsError='',scanError='',manualOnly=false;
 let timer,scanVersion=0,itemVersion=0,request,watching,ready=false,dirty=true,lastPoll=0;
 const areas=new Map(),members=new Map(),insights=new Set();

 function mount(){
  root.innerHTML=`
   <div class="org-switch">
    <button data-area="code" aria-pressed="true"></button>
    <div class="org-temp-summary">
     <button data-area="temp" aria-pressed="false"></button>
     <button id="orgShowManual" aria-pressed="false" hidden></button>
    </div>
   </div>
   <div class="org-notice" role="status" hidden></div>
   <div class="org-layout">
    <aside class="org-side">
     <div class="org-filters">
      <div class="org-flex"><h2 id="orgHeading"></h2><span class="spacer"></span><span id="orgPhase" role="status"></span></div>
      <select id="orgRoot" aria-label="按来源目录筛选"></select>
      <label class="search">${ico('search')}<input id="orgQuery" type="search" placeholder="搜索分组或路径" aria-label="搜索分组或路径"></label>
      <label id="orgEligibleGroups" hidden><input type="checkbox" id="orgOnlyEligible">只看可核对的分组<span class="spacer"></span><span id="orgVisibleCount"></span></label>
     </div>
     <div id="orgGroups"></div>
     <div id="orgSources"></div>
    </aside>
    <section class="org-inspector" aria-label="分组明细">
     <div id="orgLead"></div>
     <div id="orgTools" class="org-flex">
      <label class="search">${ico('search')}<input type="search" id="orgFind" aria-label="搜索组内项目"></label>
      <select id="orgFilter" aria-label="筛选组内项目"></select>
      <div class="spacer"></div>
      <label id="orgPageLabel"><input type="checkbox" id="orgPagePick">选择本页可批选项</label>
      <span id="orgMatched"></span>
     </div>
     <div id="orgRows"></div>
     <div class="org-foot org-flex" id="orgFoot">
      <div id="orgSelection" aria-live="polite"></div>
      <button class="link" id="orgClear">清空</button>
      <div class="spacer"></div>
      <button class="mini" id="orgPrev" aria-label="上一页">${ico('next')}</button>
      <span id="orgPaging"></span>
      <button class="mini" id="orgNext" aria-label="下一页">${ico('next')}</button>
      <button class="gold" id="orgReview">预览所选</button>
     </div>
    </section>
   </div>`;
  root.addEventListener('click',click);
  $('orgRoot').onchange=()=>{scope=$('orgRoot').value;chooseGroup('');paint()};
  $('orgQuery').oninput=()=>paintGroups();
  $('orgOnlyEligible').onchange=()=>{
   if(manualOnly){manualOnly=false;filter='all';$('orgFilter').value=filter;index=0}
   paint();paintRows(true)
  };
  $('orgFind').oninput=()=>{index=0;paintRows(true)};
  $('orgFilter').onchange=()=>{
   filter=$('orgFilter').value;
   if(manualOnly&&filter!=='manual'){manualOnly=false;paint()}
   index=0;paintRows(true)
  };
  $('orgPagePick').onchange=e=>togglePage(e.target.checked);
  $('orgRows').onchange=e=>{
   if(!e.target.matches('[data-select-temp]'))return;
   const entry=shown[Number(e.target.dataset.selectTemp)];
   if(!entry||!selectable(entry))return;
   if(e.target.checked&&chosen.size<maxSelect)chosen.add(entry.id);
   else chosen.delete(entry.id);
   if(filter==='selected')paintRows();else paintSelection()
  };
  update.onclick=()=>{
   if(operation||state.scanning||state.busy||watching)return;
   window.autoBoard?.invalidate();changed();check(true)
  }
 }

 function areaSummary(type){
  const temp=type==='temp',groups=inventory.groups.filter(g=>g.area===type);
  const count=total(groups,'count'),eligible=total(groups,'eligible');
  const summary=temp?'系统与用户临时区':'按仓库和目录关联归类';
  const side=temp?number(total(groups,'empty'))+' 个空目录':number(total(groups,'artifacts'))+' 棵有可核对产物';
  const amount=total(groups,'private');
  return '<span class="org-mark">'+ico(temp?'clock':'git')+'</span><span class="org-area-copy">'+
   '<strong>'+(temp?'临时文件':'代码目录')+'</strong><span>'+(groups.length?number(count)+' 项 · '+side:summary)+'</span>'+
   '</span>'+
   '<span class="org-area-value"><strong>'+(groups.length&&(temp||eligible)?size(amount):'—')+'</strong><span>'+
   (temp?'可批选':'可核对整树')+' '+number(eligible)+' 项 · 独占</span></span>'
 }
 function paint(){
  for(const button of root.querySelectorAll('[data-area]')){
   const html=areaSummary(button.dataset.area);
   if(button.__html!==html)button.innerHTML=button.__html=html;
   button.setAttribute('aria-pressed',button.dataset.area===area)
  }
  const temps=inventory.groups.filter(g=>g.area==='temp');
  const individual=total(temps,'manual');
  if(!individual)manualOnly=false;
  const quick=$('orgShowManual');
  quick.hidden=!individual;
  quick.setAttribute('aria-pressed',manualOnly);
  quick.title=manualOnly?'显示全部临时项':'仅查看需单独确认的临时项，不会选中任何文件';
  render('orgShowManual','<span class="org-area-value"><strong>'+size(total(temps,'manualBytes'))+'</strong>'+
   '<span>单独确认 '+number(individual)+' 项 · 独占</span></span>'+ico('next'));
  update.disabled=inventory.scanning||operation||state.scanning||state.busy;
  update.classList.toggle('spin',!!inventory.scanning);
  setText(update.querySelector('span'),inventory.scanning?'正在归类':'刷新归类');
  const note=root.querySelector('.org-notice'),error=scanError||inventory.error;
  note.hidden=!error;setText(note,error||'');
  const groups=inventory.groups.filter(g=>g.area===area);
  const roots=[...new Set(groups.map(sourceOf).filter(Boolean))].sort();
  if(scope&&!roots.includes(scope))scope='';
  setText($('orgHeading'),isTemp()?'临时区分类':'仓库与目录');
  const aiCount=groups.filter(g=>g.ai).length;
  setText($('orgPhase'),inventory.scanning?'扫描中…':countOf(groups,'组'));
  render('orgRoot','<option value="">全部来源'+(isTemp()?' · /tmp 与 $TMPDIR':'')+'</option>'+
   roots.map(path=>'<option value="'+esc(path)+'">'+esc(short(path))+'</option>').join(''));
  $('orgRoot').value=scope;
  render('orgSources','<span>'+ico('spark')+' '+(aiCount?number(aiCount)+' 组有 AI 判断':'本机规则归类')+'</span>'+
   (inventory.finished&&!inventory.scanning?'<span>'+dateTime(inventory.finished)+'</span>':''));
  paintGroups()
 }

 function paintGroups(){
  const q=$('orgQuery').value.trim().toLowerCase();
  $('orgEligibleGroups').hidden=!isTemp();
  const limited=isTemp()&&$('orgOnlyEligible').checked;
  const groups=inventory.groups.filter(g=>g.area===area&&(!manualOnly||g.manual>0)&&(!limited||g.eligible>0||g.manual>0)&&(!scope||sourceOf(g)===scope)&&
   (!q||[g.title,g.subtitle,g.root,g.kind].join(' ').toLowerCase().includes(q)))
   .sort((a,b)=>b.size-a.size||b.count-a.count||a.id.localeCompare(b.id));
  setText($('orgVisibleCount'),countOf(groups,'组'));
  if(!groups.some(g=>g.id===chosenGroup)){
   chooseGroup(groups[0]?.id||'');
   $('orgGroups').scrollTop=0
  }
  const maxBytes=groups[0]?.size||0;
  const markup=groups.map(g=>{
   const width=maxBytes?Math.min(100,Math.max(0,100*g.size/maxBytes)):0;
   return '<button class="org-group" data-org-group="'+esc(g.id)+'" aria-pressed="'+(chosenGroup===g.id)+'">'+
    '<span class="org-flex"><b title="'+esc(g.title)+'">'+esc(g.title)+'</b><strong>'+(g.size?size(g.size):number(g.count)+' 项')+'</strong></span>'+
    '<span class="org-flex org-origin"><span title="'+esc(sourceOf(g))+'">'+esc(short(sourceOf(g)))+'</span><span>'+
    (g.size?number(g.count)+' 项 · ':'')+(g.manual?'单独确认 '+number(g.manual):g.eligible?(isTemp()?'可批选 ':'可核对 ')+number(g.eligible):g.artifacts?'可核对产物':'仅查看')+'</span></span>'+
    '<span class="org-bar"><i style="width:'+width+'%"></i></span></button>'
  }).join('');
  const activeId=document.activeElement?.dataset.orgGroup;
  render('orgGroups',markup||'<div class="org-empty">'+(inventory.scanning?'正在读取目录…':'没有匹配的分组')+'</div>');
  if(activeId&&document.activeElement?.dataset.orgGroup!==activeId){
   for(const button of $('orgGroups').children)if(button.dataset.orgGroup===activeId)button.focus({preventScroll:true})
  }
  const group=current();
  render('orgLead',group?lead(group):'');
  if(group&&insights.has(group.id)){
   $('orgInsight').disabled=true;setText($('orgInsight'),'分析中…')
  }
  $('orgTools').hidden=$('orgFoot').hidden=!group||loading||!!detailsError||inventory.scanning;
  if(!group||loading||detailsError||inventory.scanning)paintRows()
 }

 function lead(g){
  const title=g.title||'未命名分组';
  const source=g.ai?providers.label(g.provider)+' · AI 摘要':'基础规则';
  const hint=isTemp()?(g.empty===g.count?'空目录只计数量，移走前确认没有程序依赖该路径。':
   g.manual?'需单独确认的目录可能包含工作成果，移除前请核实全部内容。':g.eligible?'先检查可批选项，确认相关任务已经结束。':'此组只供查看，先核对保护原因。'):
   g.artifacts?'优先核对构建产物，保留有改动的工作副本。':
   g.eligible?'可逐棵核对工作树，先确认本地改动和忽略项。':'此组只供查看，先核对仓库状态。';
  const stats=[[isTemp()?'临时项占用':'工作树占用',isTemp()||g.size?size(g.size):'—'],
   ['已保护',number(g.protected)+' 项'],isTemp()?['临时项',number(g.count)+' 项']:['活跃会话关联',number(g.active)+' 项'],
   [isTemp()?'可批选':'可核对整树',number(g.eligible)+' 项'+(g.eligible?' · '+size(g.private):'')]];
  const evidence=isTemp()?['空目录 '+number(g.empty)+' 个',g.manual?'单独确认 '+number(g.manual)+' 项 · 独占 '+size(g.manualBytes):''].filter(Boolean):
   ['有改动 '+number(g.dirty)+' 棵','含忽略项 '+number(g.ignored)+' 棵','可核对产物 '+number(g.artifacts)+' 棵'+(g.artifacts?' · '+size(g.artifactBytes):'')];
  const origin=isTemp()&&sourceOf(g)!==g.subtitle&&g.subtitle?sourceOf(g)+' · '+g.subtitle:sourceOf(g);
  return '<div class="org-title org-flex">'+ico(isTemp()?'folder':'git')+'<h2 title="'+esc(title)+'">'+esc(title)+'</h2><span title="'+esc(origin)+'">'+esc(short(origin))+'</span><button id="orgInsight" class="mini org-analyze" title="仅发送通用用途和空间区间">'+ico('spark')+(g.ai?'重新分析':'分析本组')+'</button></div>'+
   '<div class="org-stats">'+stats.map(([k,v])=>'<div><span>'+k+'</span><b>'+v+'</b></div>').join('')+'</div>'+
   '<div class="org-inference '+(g.ai?'model':'')+'"><div class="org-flex">'+ico(g.ai?'spark':'info')+'<strong>'+esc(source)+'</strong><span class="spacer"></span><span>'+evidence.join('　')+'</span></div>'+
   '<p>'+esc(g.ai||g.hint||hint)+'</p>'+
   (g.reason&&g.ai!==g.reason?'<small>本机依据　'+esc(g.reason)+'</small>':'')+'</div>'
 }

 function switchArea(next){
  areas.set(area,{scope,chosenGroup,manualOnly,query:$('orgQuery').value,limited:$('orgOnlyEligible').checked,scroll:$('orgGroups').scrollTop});
  chooseGroup('');
  const saved=areas.get(next);
  area=next;scope=saved?.scope||'';manualOnly=!!saved?.manualOnly;
  $('orgQuery').value=saved?.query||'';
  $('orgOnlyEligible').checked=!!saved?.limited;
  if(saved?.chosenGroup)chooseGroup(saved.chosenGroup);
  paint();
  $('orgGroups').scrollTop=saved?.scroll||0
 }

 // The group ID belongs to a single inventory. Cached data may outlive its
 // ten-minute move ticket. Renew only when the user requests a preview.
 function readMembers(id,entry){
  if(entry.pending)return entry.pending;
  const expires=Date.now()+10*60*1000;
  entry.pending=apiPost('/group',{id}).then(data=>{
   if(entry.data&&(!data.ticket||JSON.stringify(entry.data.items)!==JSON.stringify(data.items||[]))){
    entry.chosen.clear();
    entry.data=null;
    throw Error('分组已变化，请刷新归类后重新选择。')
   }
   entry.data={items:data.items||[],ticket:data.ticket||'',expires};
   return entry.data
  }).finally(()=>{entry.pending=null});
  return entry.pending
 }
 function chooseGroup(id){
  if(id===chosenGroup)return;
  const previous=members.get(chosenGroup);
  if(previous)Object.assign(previous,{index,filter,find:$('orgFind').value,scroll:$('orgRows').scrollTop});
  const entry=members.get(id)||{chosen:new Set()};
  if(id)members.set(id,entry);
  chosenGroup=id;index=entry.index||0;filter=manualOnly?'manual':entry.filter||'all';
  ticket='';items=[];shown=[];chosen=entry.chosen;detailsError='';
  const version=++itemVersion;
  $('orgFind').value=entry.find||'';$('orgFind').placeholder=isTemp()?'搜索临时项':'搜索名称、分支或用途';
  const options=isTemp()?[['eligible','可批选'],['manual','单独确认'],['protected','受保护'],['selected','已选']]:
   [['eligible','可核对整树'],['artifacts','有可整理产物'],['protected','受保护'],['dirty','有改动'],['active','活跃']];
  render('orgFilter','<option value="all">全部项目</option>'+options.map(([id,title])=>'<option value="'+id+'">'+title+'</option>').join(''));
  $('orgFilter').value=filter;
  loading=!!id&&!inventory.scanning;
  if(!loading)return;
  function apply(data){
   items=data.items;ticket=data.ticket;loading=false;
   paintRows();$('orgRows').scrollTop=entry.scroll||0
  }
  if(entry.data&&!entry.pending)return apply(entry.data);
  readMembers(id,entry).then(data=>{
   if(version===itemVersion)apply(data)
  }).catch(error=>{if(version===itemVersion)detailsError=error.message})
   .finally(()=>{
    if(version!==itemVersion)return;
    loading=false;paintGroups()
   })
 }

 function match(it){
  switch(filter){
   case 'eligible':return it.eligible&&(isTemp()||!it.active)&&!it.manual;
   case 'manual':return manual(it);
   case 'protected':return (!isTemp()&&it.active)||(!it.eligible&&!manual(it));
   case 'artifacts':return it.artifactBytes>0&&!it.active;
   case 'active':return it.active;
   case 'dirty':return it.dirty;
   case 'selected':return chosen.has(it.id);
   default:return true
  }
 }
 function row(it,i){
  const temp=isTemp(),can=selectable(it);
  const tree=!temp&&!it.main&&it.treeID?rowsByID.get(it.treeID):null;
  const checkbox=temp?'<input type="checkbox" data-select-temp="'+i+'" aria-label="选择 '+esc(it.name)+'" '+(can?'':'disabled')+'>':'';
  const label=!temp&&it.active?'活跃':manual(it)?'单独确认':!temp&&it.main?'主仓库':it.dirty?'有改动':it.eligible?(temp?'可批选':'可核对整树'):it.treeID?'保留整树':temp?'已保护':'仅查看';
  const status='<span class="badge '+(manual(it)?'org-individual':it.eligible&&(temp||!it.active)?'review':'keep')+'">'+label+'</span>';
  const ref=[it.branch,it.head?.slice(0,8),it.purpose].filter(Boolean).join(' · ');
  const title='<button class="org-inspect" data-org-action="detail" data-pos="'+i+'" title="'+esc(it.path)+'"><bdi>'+esc(it.name||short(it.path))+'</bdi></button>';
  const actions=[];
  const button=(action,title,style='')=>'<button class="mini '+style+'" data-org-action="'+action+'" data-pos="'+i+'">'+title+'</button>';
  if(temp)actions.push(button('analyze',ico('spark')+' AI 分析','org-analyze'));
  if(manual(it))actions.push(button('manual','手动移除','org-review'));
  if(!manual(it)&&(!tree||temp))actions.push(button('reveal',ico('folder')+' 访达'));
  if(tree&&!temp){
   if(!it.active&&!it.main&&it.artifactBytes&&hasArtifacts(tree))actions.push(button('artifacts','整理产物','org-review'));
   if(!it.active&&!it.main&&it.eligible&&readyTree(tree))actions.push(button('tree','核对整树','org-review'));
   actions.push(button('detail','详情'))
  }
  const notes=[ref,it.reason].filter(Boolean).map(value=>'<small>'+esc(value)+'</small>').join('');
  return '<div class="org-row">'+checkbox+'<div class="org-copy"><div class="org-flex">'+title+status+'</div>'+
   '<span class="org-path" title="'+esc(it.path)+'">'+esc(short(it.path))+'</span>'+notes+
   (it.artifactBytes&&!it.active?'<small class="org-artifact">产物独占 '+size(it.artifactBytes)+'</small>':'')+
   '</div><div class="org-bytes">'+(measured(it)?'<b>'+size(it.size)+'</b><span>独占 '+size(it.private)+'</span>':'<span>未计量</span>')+
   '<span>'+when(it)+'</span></div>'+
   (actions.length?'<div class="org-row-actions">'+actions.join('')+'</div>':'')+'</div>'
 }

 function paintRows(reset=false){
  const msg=detailsError|| (inventory.scanning?'正在扫描分组…':loading?'正在加载明细…':!current()?'请选择左侧分组':'');
  if(msg){
   render('orgRows','<div class="org-empty">'+esc(msg)+(detailsError?'<button class="mini" id="orgRetry">重试</button>':'')+'</div>');
   return
  }
  const query=$('orgFind').value.trim().toLowerCase();
  const list=items.filter(it=>match(it)&&(!query||[it.name,it.path,it.kind,it.reason,it.branch,it.purpose,it.head].join(' ').toLowerCase().includes(query)));
  const pages=Math.max(1,Math.ceil(list.length/pageSize));
  index=Math.max(0,Math.min(index,pages-1));
  shown=list.slice(index*pageSize,(index+1)*pageSize);
  setText($('orgMatched'),number(list.length)+' 项');
  setText($('orgPaging'),(index+1)+' / '+pages);
  $('orgPrev').disabled=!index;$('orgNext').disabled=index+1>=pages;
  $('orgPageLabel').hidden=!isTemp()||filter==='manual'||!current()?.eligible;
  render('orgRows',shown.map(row).join('')||'<div class="org-empty">没有匹配的项目</div>');
  if(reset)$('orgRows').scrollTop=0;
  paintSelection()
 }
 function paintSelection(){
  const pick=$('orgPagePick'),set=shown.filter(selectable);
  const included=set.filter(it=>chosen.has(it.id)).length;
  pick.checked=set.length>0&&included===set.length;
  pick.indeterminate=included>0&&!pick.checked;
  pick.disabled=!set.length||(chosen.size===maxSelect&&!included);
  for(const input of $('orgRows').querySelectorAll('[data-select-temp]')){
   const it=shown[Number(input.dataset.selectTemp)];
   input.checked=chosen.has(it.id);
   input.disabled=!selectable(it)||(!input.checked&&chosen.size>=maxSelect)
  }
  $('orgClear').hidden=!chosen.size;
  const single=isTemp()&&!chosen.size&&(filter==='manual'||(!current()?.eligible&&current()?.manual));
  $('orgReview').hidden=!isTemp()||single;
  $('orgReview').disabled=!chosen.size||!ticket||loading||inventory.scanning||operation;
  const selection=(!ticket&&items.some(it=>it.eligible))?'未取得核对凭据，请刷新归类。':
   '已选 '+chosen.size+' / '+maxSelect+' 项 · 独占 '+size(total(selectedFiles(),'private'));
  setText($('orgSelection'),single?'请逐个点击「手动移除」，核对完整路径及目录名。':isTemp()?selection:
   '仅计额外工作树，整树与产物独占量不相加')
 }
 function togglePage(on){
  for(const it of shown.filter(selectable)){
   if(!on)chosen.delete(it.id);
   else if(chosen.size<maxSelect)chosen.add(it.id);
   else if(!chosen.has(it.id)){toast('单次最多核对 100 项，已保留先前选择');break}
  }
  if(filter==='selected')paintRows();else paintSelection()
 }

 async function review(){
  const group=current(),entry=members.get(chosenGroup),version=itemVersion;
  if(operation||state.scanning||state.busy||!isTemp()||!group||!entry?.data||!ticket||entry.pending)return;
  if(Date.now()>=entry.data.expires){
   $('orgReview').disabled=true;
   try{
    const data=await readMembers(group.id,entry);
    if(itemVersion!==version)return;
    ticket=data.ticket;
    if(!visible)return
   }catch(error){
    if(itemVersion===version&&!entry.data)ticket='';
    return toast(error.message)
   }
   finally{if(version===itemVersion)paintSelection()}
  }
  const files=selectedFiles(),confirm=ticket;
  if(!files.length||files.length>maxSelect)return;
  const rows=files.map(it=>'<div class="org-preview-row"><div><bdi>'+esc(it.path)+'</bdi><small>'+esc(it.reason)+'</small></div><span>独占 '+size(it.private)+'</span></div>').join('');
  show('核对 '+files.length+' 个临时项 · 独占 '+size(total(files,'private')),
   '<strong>'+esc(group.title)+'　·　'+esc(sourceOf(group))+'</strong>'+
   '<p class="confirmtext">移动目录会连同内部文件一起移走。临时文件可能用于恢复会话、继续下载或排查问题。请确认相关任务已结束，且没有唯一副本。</p>'+
   rows+'<label class="agree fileConsent"><input type="checkbox" id="orgConsent">我已核对以上所有路径，确认不再需要这些临时项。</label>',
   [['返回选择',closeDialog],['移至废纸篓',async()=>{
    if(operation||!$('orgConsent')?.checked)return;
    if(Date.now()>=entry.data.expires)return feedback('核对已过期，请返回选择并重新预览。');
    if(ticket!==confirm||group.id!==chosenGroup||inventory.scanning||!files.every(selectable))return feedback('分组已更新，请返回重新选择。');
    await moveTemp('/move',{id:group.id,ids:files.map(it=>it.id),confirm})
   },'gold','trash']]);
  modal.classList.add('wide');
  const submit=$('modalFoot').lastElementChild;
  submit.disabled=true;
  $('orgConsent').onchange=e=>submit.disabled=!e.target.checked
 }

 async function moveTemp(endpoint,body){
  if(operation)return;
  operation=true;$('closeModal').disabled=true;
  const count=body.ids.length,token={confirm:body.confirm};
  const batch=endpoint==='/move'&&count>1;
  let finished=false,progressTimer;
  async function requestStop(){
   stop.disabled=true;
   try{
    await apiPost('/stop',token);
    if(!finished)setText(stop,'正在停止…')
   }catch(error){
    if(!finished){stop.disabled=false;feedback(error.message)}
   }
  }
  show(batch?'正在逐项核对临时项':'正在重新核对临时项',
   batch?'<progress id="orgProgress" value="0" max="'+count+'"></progress><p role="status" id="orgProgressLabel">已核对 0 / '+count+' 项</p>':
    '<p>再次检查目录身份和文件变化。其他临时项保持原位。</p>',
   batch?[['完成当前项后停止',requestStop]]:[]);
  const stop=$('modalFoot').lastElementChild;
  async function progress(){
   try{
    const data=await apiPost('/status',token);
    if(finished)return;
    $('orgProgress').value=data.checked;
    setText($('orgProgressLabel'),'已核对 '+data.checked+' / '+count+' 项　·　已移至废纸篓 '+data.moved+' 项');
    if(data.stopping){stop.disabled=true;setText(stop,'正在停止…')}
   }catch{/* Status is optional. Only the move response determines the outcome. */}
   if(!finished)progressTimer=setTimeout(progress,700)
  }
  if(batch)progressTimer=setTimeout(progress,400);
  try{
   const result=await apiPost(endpoint,body);
   const rest=count-result.moved;
   outcome('已移至废纸篓 '+result.moved+' 项'+(rest?' · '+rest+' 项未完成':''),result.failed||[])
  }catch(error){
   outcome('未能确认整理结果',[error.message])
  }finally{
   finished=true;clearTimeout(progressTimer);
   operation=false;$('closeModal').disabled=false;
   refresh()
  }
 }
 function outcome(title,errors){
  show(title,errors.map(error=>'<p class="confirmtext">'+esc(error)+'</p>').join('')+
   '<p>请核对原路径与清理记录。清空废纸篓前，可从清理记录尝试恢复。</p>',
   [['清理记录',()=>{closeDialog();switchPage('log')}],['完成',closeDialog,'gold']])
 }

 // All temporary items can be inspected. Only server-issued tickets can
 // authorize moves; an analysis result cannot change eligibility.
 function reveal(it,group){
  return group.area==='temp'?apiPost('/reveal',{id:group.id,ids:[it.id]}):api('/api/reveal',{path:it.path})
 }
 function localAnalysis(report){
  const ranked=validAI(report);
  return '<div class="ai org-report"><div class="aihead">'+ico(ranked?'spark':'info')+
   (ranked?esc(providers.label(report.provider))+' · AI 摘要':'基础规则')+'</div><p>'+esc(report.ai||report.reason||'用途暂时无法确认。')+
   '</p><p class="reportNote">'+(ranked?'仅发送去标识的用途、时间与容量区间和状态等信息。':'未使用模型结果。')+'</p></div>'
 }
 function inspect(it,group,report=null){
  const source=group.area==='temp'?'临时项':'代码目录';
  const status=!isTemp()?(it.active?'关联活跃会话，仅查看':'普通目录，仅查看'):manual(it)?'需单独确认，不可批量选择':it.eligible?'可批量核对':'受保护，仅查看';
  const warning=report?.warning||it.warning;
  const purpose=report?.purpose||it.purpose;
  const buttons=[['关闭',closeDialog],['访达定位',()=>reveal(it,group),'mini','folder']];
  if(manual(it))buttons.push(['手动移除',()=>previewOne(it,group,report),'mini manualAction','trash']);
  show(report?'临时项分析':source+'详情','<div class="rowtop">'+appIcon('folder')+'<strong>'+esc(it.name)+'</strong><span class="spacer"></span>'+
   (isTemp()?'<button class="analyzeButton" id="orgAnalyze">'+ico('spark')+(report?'重新分析':'AI 分析')+'</button>':'')+'</div>'+
   '<div class="path">'+esc(it.path)+'</div><div class="summary"><div><span>目录占用</span><b>'+(measured(it)?size(it.size):'未计量')+'</b></div>'+
   '<div><span>独占空间</span><b>'+(measured(it)?size(it.private):'—')+'</b></div><div><span>最近修改</span><b>'+when(it)+'</b></div></div>'+
   (report?localAnalysis(report):'')+
   '<h3>'+esc(status)+'</h3>'+
   (purpose?'<p>用途　'+esc(purpose)+'</p>':'')+
   '<p>'+esc(report?.reason||it.reason||'未能确认本项是否可恢复，暂时保留。')+'</p>'+
   (warning?'<p class="confirmtext">'+esc(warning)+'</p>':'')+
   '<h3>'+esc(group.title)+' · '+esc(short(sourceOf(group)))+'</h3><p>'+esc(group.reason)+'</p>'+
   (!report&&group.ai?'<div class="ai"><div class="aihead">'+ico('spark')+' 分组判断 · '+esc(providers.label(group.provider))+'</div><p>'+esc(group.ai)+'</p></div>':''),buttons);
  if(report||manual(it))modal.classList.add('wide');
  if(!isTemp())return;
  const analyze=$('orgAnalyze');
  analyze.onclick=async()=>{
   if(!currentMember(group,it))return feedback('分组已更新，请返回后重新查看。');
   const payload=providers.payload();
   if(!payload)return settings(()=>{if(currentMember(group,it))inspect(it,group)});
   analyze.disabled=true;setText(analyze,'分析中…');
   try{
    const data=await apiPost('/analyze',{id:group.id,ids:[it.id],...payload});
    if(modal.open&&analyze.isConnected&&currentMember(group,it))inspect(it,group,data)
   }catch(error){
    if(modal.open&&analyze.isConnected)feedback(error.message)
   }finally{
    if(analyze.isConnected){analyze.disabled=false;setText(analyze,'AI 分析')}
   }
  }
 }
 function currentMember(group,it){
  return visible&&isTemp()&&!inventory.scanning&&group.id===chosenGroup&&items.includes(it)
 }
 async function previewOne(it,group,report=null){
  if(operation)return;
  if(!currentMember(group,it)||!manual(it))return feedback('该项受保护或已变化，请重新核对。');
  const back=()=>inspect(it,group,report);
  operation=true;$('closeModal').disabled=true;
  show('核对单个临时目录','<p>正在检查目录身份和文件变化，尚未移动任何内容。</p>');
  let preview;
  try{
   preview=await apiPost('/preview',{id:group.id,ids:[it.id]});
   if(!preview?.ticket||preview.path!==it.path||!preview.basename||
      preview.basename!==it.path.split('/').at(-1)||!currentMember(group,it)){
    throw Error('目录信息已变化，请刷新归类后重新核对。')
   }
  }catch(error){
   show('暂时无法移除','<p>'+esc(error.message)+'</p>',[['关闭',closeDialog],['返回详情',back,'gold']]);return
  }finally{operation=false;$('closeModal').disabled=false}
  const {basename,path}=preview,expires=Date.now()+3*60*1000;
  const metrics=[['占用空间',size(preview.size)],['独占空间',size(preview.private)],['目录内文件',number(preview.files)],['最近修改',preview.modified?dateTime(preview.modified):when(it)]];
  show('单独确认移除整个临时目录',
   '<div class="rowtop">'+appIcon('folder')+'<strong>'+esc(preview.name||it.name)+'</strong></div>'+
   '<div class="path manualPath"><bdi>'+esc(path)+'</bdi></div>'+
   '<div class="summary manualStats">'+metrics.map(([label,value])=>'<div><span>'+label+'</span><b>'+esc(value)+'</b></div>').join('')+'</div>'+
   (report?localAnalysis(report):'')+
   '<div class="manualRisk"><strong>将整个目录和其中的文件移至废纸篓</strong><p>'+esc(preview.impact||it.reason)+'</p>'+
   '<p>'+esc(preview.warning||it.warning||'目录可能含有唯一副本，请先核对全部内容并备份。')+'</p>'+
   '<p>清空废纸篓后，无法通过栗子恢复。不处理批选清单中的其他项目。</p></div>'+
   '<label class="manualLabel" for="orgManualName">请输入完整目录名 <bdi>'+esc(basename)+'</bdi> 确认</label>'+
   '<input id="orgManualName" type="text" autocorrect="off" autocapitalize="none" autocomplete="off" spellcheck="false" aria-describedby="orgMatch">'+
   '<small id="orgMatch" role="status">区分大小写及空格，必须完全一致。</small>',
   [['返回详情',back],['访达定位',()=>reveal(it,group),'mini','folder'],['移至废纸篓',execute,'gold','trash']]);
  modal.classList.add('wide');
  const field=$('orgManualName'),submit=$('modalFoot').lastElementChild;
  submit.disabled=true;
  function verify(){
   const match=field.value===basename;
   submit.disabled=!match;
   field.setAttribute('aria-invalid',!!field.value&&!match);
   setText($('orgMatch'),match?'名称一致，提交后将再次核对。':field.value?'名称不一致，请检查大小写和空格。':'区分大小写及空格，必须完全一致。')
  }
  field.oninput=e=>{if(e.isComposing){submit.disabled=true;return}verify()};
  field.oncompositionend=verify;
  async function execute(){
   if(operation||submit.disabled||!field.isConnected||field.value!==basename)return;
   if(Date.now()>=expires)return feedback('核对已过期，请返回详情重新核对。');
   if(!currentMember(group,it)||!manual(it))return feedback('项目已发生变化，请重新核对。');
   await moveTemp('/manual',{id:group.id,ids:[it.id],name:field.value,confirm:preview.ticket,path})
  }
 }

 async function click(event){
  const button=event.target.closest('button');
  if(!button||button.disabled)return;
  const data=button.dataset;
  if(data.area){
   if(area===data.area&&!manualOnly)return;
   if(area===data.area&&manualOnly)return $('orgShowManual').click();
   return switchArea(data.area)
  }
  if(data.orgGroup){chooseGroup(data.orgGroup);paintGroups();return}
  switch(button.id){
   case 'orgInsight':{
    const g=current(),payload=providers.payload();
    if(!g||insights.has(g.id))return;
    if(!payload)return settings();
    insights.add(g.id);button.disabled=true;setText(button,'分析中…');
    try{
     const value=await apiPost('/insight',{id:g.id,...payload});
     if(value.id===g.id)Object.assign(g,value)
    }catch(error){toast(error.message)}
    finally{
     insights.delete(g.id);
     if(current()===g){
      paint();
      $('orgInsight').disabled=false;setText($('orgInsight'),g.ai?'重新分析':'分析本组')
     }
    }
    return
   }
   case 'orgShowManual':{
    if(!isTemp()){switchArea('temp');manualOnly=false}
    manualOnly=!manualOnly;
    area='temp';scope='';$('orgQuery').value='';$('orgFind').value='';$('orgOnlyEligible').checked=false;
    index=0;filter=manualOnly?'manual':'all';$('orgFilter').value=filter;
    paint();paintRows(true);return
   }
   case 'orgRetry':{const id=chosenGroup;chooseGroup('');chooseGroup(id);paintGroups();return}
   case 'orgPrev':index--;paintRows(true);return;
   case 'orgNext':index++;paintRows(true);return;
   case 'orgClear':chosen.clear();paintRows();return;
   case 'orgReview':review();return
  }
  const it=shown[Number(data.pos)];
  if(!it)return;
  if(data.orgAction==='analyze'&&isTemp()){
   inspect(it,current());
   $('orgAnalyze').click();
   return
  }
  if(data.orgAction==='manual'&&manual(it))return previewOne(it,current());
  if(data.orgAction==='reveal'){
   button.disabled=true;
   try{await reveal(it,current())}
   catch(error){toast(error.message)}finally{button.disabled=false}
   return
  }
  if(data.orgAction==='detail'&&(isTemp()||it.main||!it.treeID||!rowsByID.has(it.treeID)))return inspect(it,current());
  const tree=rowsByID.get(it.treeID);
  if(!tree||tree.group!=='worktree'||tree.path!==it.path)return toast('工作树状态已更新，请刷新归类');
  if(data.orgAction==='detail')detail(tree.id);
  if(it.main||it.active)return;
  if(data.orgAction==='tree'&&it.eligible&&readyTree(tree))treePreview(tree);
  if(data.orgAction==='artifacts'&&it.artifactBytes&&hasArtifacts(tree))artifactPreview(tree)
 }

 // Auto review and the inventory page share this read. Switching pages never
 // issues a second scan or cancels a request that another view still needs.
 function read(force=false){
  if(request)return request;
  if(!force&&(ready||lastPoll&&Date.now()-lastPoll<800))return Promise.resolve(inventory);
  const version=scanVersion;
  request=apiPost('',force?{confirm:'refresh'}:{}).then(data=>{
   if(version!==scanVersion)throw Error('归类已更新，请重新核对。');
   inventory={...data,groups:data.groups||[]};
   ready=!data.scanning;lastPoll=Date.now();scanError='';dirty=true;
   return inventory
  }).finally(()=>{if(version===scanVersion)request=null});
  return request
 }
 function changed(){
  clearTimeout(timer);timer=null;
  scanVersion++;itemVersion++;
  request=watching=null;lastPoll=0;ready=false;dirty=true;scanError='';
  members.clear();areas.clear();insights.clear();
  inventory={groups:[],scanning:true};
  if(root.childElementCount){
   chooseGroup('');
   if(visible)paint()
  }
 }
 function check(force=false){
  if(!visible||watching)return;
  clearTimeout(timer);timer=null;
  if(!ready&&(!inventory.scanning||dirty)){inventory.scanning=true;paint();dirty=false}
  if(state.scanning||state.busy||operation)return;
  const version=scanVersion;
  watching=read(force).catch(error=>{
   if(version!==scanVersion)return;
   scanError=error.message;inventory.scanning=false;dirty=true
  }).finally(()=>{
   if(version!==scanVersion)return;
   watching=null;
   if(!visible)return;
   paint();dirty=false;
   if(inventory.scanning)timer=setTimeout(()=>check(false),950)
  })
 }
 function observe(){
  if(!visible||watching)return;
  if(ready||scanError){
   if(dirty){paint();dirty=false}
   update.disabled=operation||state.busy||state.scanning;
   return
  }
  if(!timer)check()
 }
 window.kuriOrganize={
  open(){
   if(!root.childElementCount)mount();
   visible=true;observe()
  },
  close(){visible=false;clearTimeout(timer);timer=null},
  changed,observe,read
 }
})();
