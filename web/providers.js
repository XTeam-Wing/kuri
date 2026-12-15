'use strict';

// Provider preferences may survive a restart. The credential never goes to
// the preferences endpoint, a DOM attribute, the URL or browser storage.
window.kuriProviders=(()=>{
 const protocols={responses:'OpenAI Responses',chat:'Chat Completions',anthropic:'Anthropic Messages'};
 const preferences='/api/provider/preferences';
 const presets=new Map();
 let loading,active=null,saved={},testing=false,saving=false;
 const configured=()=>!!active;
 const payload=()=>active?{...active}:null;
 const label=(id=active?.provider)=>presets.get(id)?.name||(!id?'未配置':'API 服务');
 const notes={
  dashscope:'填写在百炼控制台已开通的模型 ID。',
  ark:'填写方舟控制台中的模型 ID 或推理接入点 ID（ep-…）。',
  codex:'使用已开通的 Codex 模型和 OpenAI API Key。栗子不会读取登录凭据。',
  custom:'填写受信任的 HTTPS 地址，可带版本或完整接口路径。测试和分析会将密钥发往该地址。'
 };
 const shortcuts={codex:'Codex',ark:'火山方舟',custom:'自定义 API',dashscope:'阿里云百炼',anthropic:'Anthropic',minimax:'MiniMax','minimax-intl':'MiniMax 国际版'};
 const marks={codex:'codex',minimax:'minimax','minimax-intl':'minimax',custom:'terminal',ark:'spark',deepseek:'cache',dashscope:'package',anthropic:'spark',openai:'wand'};
 function init(){
  if(!loading){
   modal.addEventListener('close',()=>{
    if(modal.open)return;
    const form=$('providerForm');
    if(!form)return;
    if($('providerKey'))$('providerKey').value='';
    // Also release form-bound closures while the shared dialog is hidden.
    form.remove();$('modalFoot').replaceChildren()
   });
   loading=Promise.all([api('/api/providers'),api(preferences)]).then(([list,prefs])=>{
    for(const p of list)presets.set(p.id,p);
    saved=prefs||{}
   }).catch(()=>{loading=null})
  }
  return loading
 }
 function problem(data){
  if(!presets.has(data.provider))return '请选择可用的服务。';
  if(data.provider==='custom'){
   let u;
   try{u=new URL(data.baseURL)}catch{return '请输入完整的 API 地址，例如 https://api.example.com/v1。'}
   if(!Object.hasOwn(protocols,data.protocol))return '请选择接口协议。';
   if(u.protocol!=='https:'&&!(u.protocol==='http:'&&['127.0.0.1','[::1]'].includes(u.hostname)))return '仅支持 HTTPS，回环 IP 可使用 HTTP。';
   if(!u.hostname||u.username||u.password||/[?#\\\s]/.test(data.baseURL))return '地址不能包含凭据、空格、查询参数或片段。'
  }
  if(!data.model||/\s/.test(data.model))return data.provider==='ark'?'请填写模型 ID 或推理接入点 ID。':'请填写不含空格的模型 ID。';
  if(!/^[!-~]{8,4096}$/.test(data.key))return '请输入有效的 API Key（至少 8 位，不能有空格）。';
  if(data.model.includes(data.key)||data.baseURL.includes(data.key))return '请从模型或地址中移除密钥。';
  return ''
 }
 async function apply(data){
  if(saving)throw Error('正在保存设置，请稍候。');
  const prefs=data?{provider:data.provider,model:data.model,baseURL:data.baseURL,protocol:data.protocol}:{};
  saving=true;
  try{
   await api(preferences,prefs);
   saved=prefs;
   active=data?{...data}:null
  }finally{saving=false}
 }
 function sidebar(){
  const regions=new Map();
  for(const p of presets.values()){
   const region=p.region||'其他';
   if(!regions.has(region))regions.set(region,[]);
   regions.get(region).push(p)
  }
  return [...regions].map(([region,list])=>'<div class="pv-region">'+esc(region)+'</div>'+
   list.map(p=>'<button data-provider="'+esc(p.id)+'" aria-pressed="false" title="'+esc(p.name)+'">'+
    appIcon(marks[p.id]||'spark')+'<span>'+esc(shortcuts[p.id]||p.name)+'</span>'+
    (active?.provider===p.id?'<i class="pv-dot" aria-label="当前启用"></i>':'')+'</button>').join('')).join('')
 }
 async function open(next,draft){
  if(saving)return toast('正在保存设置，请稍候。');
  if(!presets.size){
   show('AI 服务设置','<p id="pvLoading">正在读取服务预设…</p>');
   const marker=$('pvLoading');
   await init();
   if(!modal.open||!marker.isConnected)return;
   if(!presets.size)return show('AI 服务设置','<p>无法读取服务列表，扫描和清理仍可使用基础规则。</p>',[['关闭',closeDialog],['重试',()=>open(next),'gold']])
  }
  const stored=draft||active||saved;
  let provider=presets.get(stored.provider)||presets.values().next().value;
  show('AI 服务设置','<div id="providerForm"><aside aria-label="服务商">'+sidebar()+'</aside>'+
   '<section class="pv-main"><div class="pv-top"><strong id="pvName"></strong><span id="pvProtocol"></span></div>'+
   '<div id="pvHint"></div>'+
   '<label id="pvProtocolField" hidden>接口协议<select id="providerProtocol">'+
    Object.entries(protocols).map(([id,name])=>'<option value="'+id+'">'+name+'</option>').join('')+
   '</select></label>'+
   '<label>API 地址<input id="providerAddress" type="url" spellcheck="false" autocomplete="off" autocorrect="off" autocapitalize="none" placeholder="https://api.example.com/v1"></label>'+
   '<label><span id="pvModelLabel"></span><input id="providerModel" autocomplete="off" spellcheck="false" autocorrect="off" autocapitalize="none"></label>'+
   '<label>API Key<span class="pv-optional">仅当前窗口有效</span><input id="providerKey" type="password" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false"></label>'+
   '<div class="pv-check"><button id="providerTest" class="mini">测试连接</button><span id="pvStatus" role="status" aria-live="polite"></span></div>'+
   '</section></div>'+
   '<div class="pv-privacy">'+ico('guard')+'<span>仅在你发起分析时发送通用用途和空间区间。文件名、路径和内容留在本机。测试使用固定示例，测试和分析都可能产生费用。</span></div>',[
   [active||saved.provider?'清空配置，使用规则':'仅用基础规则',reset,'mini pv-reset'],
   ['批量总结',confirmBatch,'mini pv-batch','spark'],
   ['当前窗口启用',enable,'gold']
  ]);
  modal.classList.add('wide');
  const form=$('providerForm'),model=$('providerModel'),address=$('providerAddress'),key=$('providerKey');
  const protocol=$('providerProtocol'),status=$('pvStatus'),test=$('providerTest');
  const [resetBtn,batchBtn,enableBtn]=$('modalFoot').children;
  const live=()=>modal.open&&form.isConnected;
  let revision=0;
  const matches=()=>active?.provider===provider.id&&(provider.id!=='custom'||(active.baseURL===address.value.trim()&&active.protocol===protocol.value));
  function read(){
   const custom=provider.id==='custom';
   return {provider:provider.id,model:model.value.trim(),baseURL:custom?address.value.trim():'',protocol:custom?protocol.value:'',
    key:key.value.trim()||(matches()?active.key:'')}
  }
  function message(text,style=''){
   status.textContent=text;status.className=style
  }
  function update(){
   revision++;
   key.placeholder=matches()?'已启用，输入新密钥可替换':'输入该服务的 API Key';
   test.disabled=testing||saving;
   batchBtn.disabled=enableBtn.disabled=resetBtn.disabled=saving;
   message(matches()?'已启用此服务，密钥仅保留在当前窗口。':active?'切换服务需要重新填写密钥。':'未启用时只用基础规则。')
  }
  function select(p){
   provider=p;
   const current=p.id===stored.provider?stored:{};
   const custom=p.id==='custom',ark=p.id==='ark';
   for(const button of form.querySelectorAll('[data-provider]'))button.setAttribute('aria-pressed',button.dataset.provider===p.id);
   $('pvName').textContent=p.name;
   $('pvProtocol').textContent=custom?'自定义':protocols[p.protocol];
   $('pvHint').textContent=notes[p.id]||'可使用预设模型，也可填写账户已开通的模型 ID。';
   $('pvProtocolField').hidden=!custom;
   $('pvModelLabel').textContent=ark?'模型 ID 或推理接入点 ID':'模型 ID';
   protocol.value=(custom&&current.protocol)||p.protocol||'chat';
   address.readOnly=!custom;
   address.value=custom?(current.baseURL||''):p.baseURL;
   address.title=custom?'':p.baseURL;
   model.value=current.model||p.model||'';
   model.placeholder=ark?'ep-… 或模型 ID':p.id==='codex'?'填写可用的 Codex 模型 ID':'填写可用的模型 ID';
   key.value='';
   update()
  }
  for(const button of form.querySelectorAll('[data-provider]')){
   button.onclick=()=>{if(provider.id!==button.dataset.provider)select(presets.get(button.dataset.provider))}
  }
  address.oninput=protocol.onchange=()=>{key.value='';update()};
  model.oninput=key.oninput=update;
  select(provider);
  if(draft)key.value=draft.key;
  function validate(){
   const data=read(),why=problem(data);
   if(why){message(why,'pv-error');status.scrollIntoView({block:'nearest'});return null}
   return data
  }
  test.onclick=async()=>{
   if(testing||saving)return;
   const data=validate();
   if(!data)return;
   const id=revision;
   testing=true;test.disabled=true;
   message('正在发送固定示例…');
   try{
    await api('/api/provider/test',data);
    if(live()&&id===revision)message('连接成功，服务已响应。','pv-ok')
   }catch(error){
    if(live()&&id===revision)message(error.message,'pv-error')
   }finally{
    testing=false;
    if($('providerTest'))$('providerTest').disabled=saving
   }
  };
  async function reset(){
   if(active||saved.provider)await apply(null);
   if(!live())return;
   key.value='';closeDialog();toast('已切换到基础规则，未启用 API。')
  }
  async function enable(){
   const data=validate();
   if(!data)return;
   await apply(data);
   if(!live())return;
   key.value='';closeDialog();
   if(typeof next==='function')next();else toast('当前窗口已启用 '+label())
  }
  function confirmBatch(){
   const data=validate();
   if(!data)return;
   const endpoint=data.baseURL||provider.baseURL;
   // Keep the draft only until this decision. A closed dialog must not
   // leave an unused key reachable from its button handlers.
   const batch=async()=>{
    if(saving)return;
    await apply(data);
    if(!modal.open||!$('pvConfirm'))return;
    closeDialog();
    await runBatch(data)
   };
   key.value='';
   show('确认批量总结','<div id="providerForm" class="pv-confirm"><strong id="pvConfirm">'+esc(provider.name)+' · '+esc(data.model)+'</strong>'+
    '<div class="path">'+esc(endpoint)+'</div>'+
    '<p>将启用此服务并为扫描结果批量生成摘要。请求只包含通用用途、占用区间和独占区间。相同信息会合并发送。</p>'+
    '<p class="confirmtext">可能产生多次 API 调用，费用由所选服务商按实际用量收取。总结不会移动文件。</p></div>',[
    ['返回设置',()=>open(next,data)],['确认并开始',batch,'gold','spark']
   ])
  }
 }
 return {configured,payload,label,open,init}
})();
