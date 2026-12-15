import { api } from '../core/api.js';
import { $, closeDialog, modal, show, toast } from '../core/dom.js';
import { esc } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';

// Provider preferences may survive a restart. The credential never goes to
// the preferences endpoint, a DOM attribute, the URL or browser storage.

const protocols = { responses: 'OpenAI Responses', chat: 'Chat Completions', anthropic: 'Anthropic Messages' };
const preferences = '/api/provider/preferences';
const presets = new Map();
let loading,
  active = null,
  activeList = null,
  saved = {},
  pending = null,
  saving = false;

const configured = () => !!active;

const payload = () => (active ? { ...active } : null);

const label = (id = active?.provider) => presets.get(id)?.name || (!id ? '未配置' : 'API 服务');
const notes = {
  dashscope: '使用百炼 API Key 获取模型列表。',
  ark: '输入方舟 API Key，获取当前账号可见的模型。',
  codex: '使用 OpenAI API Key。请选择支持 Responses 的编程模型。',
  custom: '请核对网关地址。获取模型时会向该服务发送密钥。'
};
const shortcuts = {
  codex: 'Codex',
  ark: '火山方舟',
  custom: '自定义 API',
  dashscope: '阿里云百炼',
  anthropic: 'Anthropic',
  minimax: 'MiniMax',
  'minimax-intl': 'MiniMax 国际版'
};
const marks = {
  codex: 'codex',
  minimax: 'minimax',
  'minimax-intl': 'minimax',
  custom: 'terminal',
  ark: 'spark',
  deepseek: 'cache',
  dashscope: 'package',
  anthropic: 'spark',
  openai: 'wand'
};
let selectMode;

function init(mode) {
  if (mode) selectMode = mode;
  if (!loading) {
    modal.addEventListener('close', () => {
      if (modal.open) return;
      pending?.abort();
      pending = null;
      const form = $('providerForm');
      if (!form) return;
      if ($('providerKey')) $('providerKey').value = '';
      // Also release form-bound closures while the shared dialog is hidden.
      form.remove();
      $('modalFoot').replaceChildren();
    });
    loading = Promise.all([api('/api/providers'), api(preferences)])
      .then(([list, prefs]) => {
        for (const p of list) presets.set(p.id, p);
        saved = prefs || {};
      })
      .catch(() => {
        loading = null;
      });
  }
  return loading;
}

function problem(data, needModel = true) {
  if (!presets.has(data.provider)) return '请选择可用的服务。';
  if (data.provider === 'custom') {
    let u;
    try {
      u = new URL(data.baseURL);
    } catch {
      return '请输入完整的 API 地址，例如 https://api.example.com/v1。';
    }
    if (!Object.hasOwn(protocols, data.protocol)) return '请选择接口协议。';
    if (u.protocol !== 'https:' && !(u.protocol === 'http:' && ['127.0.0.1', '[::1]'].includes(u.hostname)))
      return '仅支持 HTTPS，回环 IP 可使用 HTTP。';
    if (!u.hostname || u.username || u.password || /[?#\\\s]/.test(data.baseURL))
      return '地址不能包含凭据、空格、查询参数或片段。';
  }
  if (!/^[!-~]{8,4096}$/.test(data.key)) return '请输入有效的 API Key（至少 8 位，不能有空格）。';
  if (needModel && (!data.model || /\s/.test(data.model))) return '请选择一个模型或填写有效的 ID。';
  if (data.model?.includes(data.key) || data.baseURL.includes(data.key)) return '请从模型或地址中移除密钥。';
  return '';
}

async function apply(data, list = null) {
  if (saving) throw Error('正在保存设置，请稍候。');
  const prefs = data ? { provider: data.provider, model: data.model, baseURL: data.baseURL, protocol: data.protocol } : {};
  saving = true;
  try {
    await api(preferences, prefs);
    saved = prefs;
    active = data ? { ...data } : null;
    activeList = list;
  } finally {
    saving = false;
  }
}

function sidebar() {
  const regions = new Map();
  for (const p of presets.values()) {
    const region = p.region || '其他';
    if (!regions.has(region)) regions.set(region, []);
    regions.get(region).push(p);
  }
  return [...regions]
    .map(
      ([region, list]) =>
        '<div class="pv-region">' +
        esc(region) +
        '</div>' +
        list
          .map(
            p =>
              '<button data-provider="' +
              esc(p.id) +
              '" aria-pressed="false" title="' +
              esc(p.name) +
              '">' +
              appIcon(marks[p.id] || 'spark') +
              '<span>' +
              esc(shortcuts[p.id] || p.name) +
              '</span>' +
              (active?.provider === p.id ? '<i class="pv-dot" aria-label="当前启用"></i>' : '') +
              '</button>'
          )
          .join('')
    )
    .join('');
}

async function open(next) {
  if (saving) return toast('正在保存设置，请稍候。');
  if (!presets.size) {
    show('AI 服务设置', '<p id="pvLoading">正在读取服务预设…</p>');
    const marker = $('pvLoading');
    await init();
    if (!modal.open || !marker.isConnected) return;
    if (!presets.size)
      return show('AI 服务设置', '<p>无法读取服务列表，扫描和清理仍可使用基础规则。</p>', [
        ['关闭', closeDialog],
        ['重试', () => open(next), 'gold']
      ]);
  }
  const stored = active || saved;
  let provider = presets.get(stored.provider) || presets.values().next().value;
  show(
    'AI 服务设置',
    '<div id="providerForm"><aside aria-label="服务商">' +
      sidebar() +
      '</aside>' +
      '<section class="pv-main"><div class="pv-top"><strong id="pvName"></strong><span id="pvProtocol"></span></div>' +
      '<div id="pvHint"></div>' +
      '<div id="pvCustom" hidden><label id="pvProtocolField">接口协议<select id="providerProtocol">' +
      Object.entries(protocols)
        .map(([id, name]) => '<option value="' + id + '">' + name + '</option>')
        .join('') +
      '</select></label><label>API 地址<input id="providerAddress" type="url" spellcheck="false" autocomplete="off" autocorrect="off" autocapitalize="none" placeholder="https://api.example.com/v1"></label></div>' +
      '<div class="pv-step"><label for="providerKey"><b>1</b>输入 API Key</label><span>仅当前窗口有效</span></div>' +
      '<div class="pv-input"><input id="providerKey" type="password" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" maxlength="4096">' +
      '<button class="mini" id="providerLoad">获取模型</button></div>' +
      '<section id="pvPicker" class="pv-locked">' +
      '<div class="pv-step"><label id="pvModelLabel" for="providerModel"><b>2</b>选择模型</label>' +
      '<button id="providerMode" type="button" hidden>手动填写</button></div>' +
      '<div id="pvAwait">获取模型列表后，在这里选择。</div>' +
      '<input id="providerSearch" type="search" placeholder="搜索模型名称或 ID" autocomplete="off" aria-label="搜索模型" hidden>' +
      '<select id="providerModel" disabled hidden></select>' +
      '<input id="providerManual" aria-label="手动填写模型或接入点 ID" autocomplete="off" spellcheck="false" autocorrect="off" autocapitalize="none" maxlength="256" disabled hidden>' +
      '<div id="pvSource" hidden></div>' +
      '</section>' +
      '<div class="pv-check"><button id="providerTest" class="mini" disabled>测试连接</button><span id="pvStatus" role="status" aria-live="polite"></span></div>' +
      '</section></div>' +
      '<div class="pv-privacy">' +
      ico('guard') +
      '<span>分析只发送去标识的用途、文件类型、容量与时间区间、审核范围及版本状态等信息。自动模式下每次扫描可能产生多次计费请求。审核确认后才永久删除。</span></div>',
    [
      [active || saved.provider ? '清空配置，使用规则' : '仅用基础规则', reset, 'mini pv-reset'],
      ['仅手动调用', enable, 'mini pv-batch'],
      ['启用并自动分析', enableAuto, 'gold', 'spark']
    ]
  );
  modal.classList.add('wide');
  const form = $('providerForm'),
    model = $('providerModel'),
    address = $('providerAddress'),
    key = $('providerKey');
  const protocol = $('providerProtocol'),
    status = $('pvStatus'),
    test = $('providerTest'),
    load = $('providerLoad');
  const manual = $('providerManual'),
    mode = $('providerMode'),
    search = $('providerSearch'),
    source = $('pvSource');
  const [resetBtn, batchBtn, enableBtn] = $('modalFoot').children;
  const live = () => modal.open && form.isConnected;
  let catalog = null,
    byHand = false,
    reuseKey = false,
    revision = 0,
    busy = '';
  function read(includeModel = true) {
    const custom = provider.id === 'custom';
    const result = {
      provider: provider.id,
      baseURL: custom ? address.value.trim() : '',
      protocol: custom ? protocol.value : '',
      key: reuseKey ? active.key : key.value.trim()
    };
    if (includeModel) result.model = byHand ? manual.value.trim() : model.value;
    return result;
  }
  function message(text = '', style = '') {
    status.textContent = text;
    status.className = style;
  }
  function sync() {
    const ready = !!catalog && !busy && !saving && !problem(read());
    key.placeholder = reuseKey ? '已启用，可输入新的 API Key' : '输入该服务的 API Key';
    load.textContent = busy === 'load' ? '获取中…' : catalog ? '刷新列表' : '获取模型';
    load.disabled = !!busy || saving || !!problem(read(false), false);
    test.disabled = batchBtn.disabled = enableBtn.disabled = !ready;
    resetBtn.disabled = saving;
    model.disabled = !catalog || byHand;
    manual.disabled = !catalog || !byHand;
    mode.disabled = !!busy;
    $('pvPicker').classList.toggle('pv-locked', !catalog);
    form.setAttribute('aria-busy', String(!!busy));
  }
  function cancel() {
    revision++;
    pending?.abort();
    pending = null;
    busy = '';
  }
  function clearModels() {
    catalog = null;
    byHand = false;
    search.value = manual.value = '';
    model.replaceChildren();
    manual.hidden = model.hidden = mode.hidden = search.hidden = source.hidden = true;
    $('pvAwait').hidden = false;
    $('pvModelLabel').htmlFor = 'providerModel';
    source.textContent = '';
    message();
    sync();
  }
  function editConnection(clearKey) {
    cancel();
    reuseKey = false;
    if (clearKey) key.value = '';
    clearModels();
    if (key.value) message(problem(read(false), false) || '按回车或点击「获取模型」。');
  }
  function options(selected = '') {
    const needle = search.value.toLowerCase().trim();
    const entries = catalog.models.filter(m => !needle || (m.id + ' ' + (m.name || '')).toLowerCase().includes(needle));
    const first = new Option(entries.length ? '请选择模型' : '没有匹配的模型', '');
    first.disabled = true;
    const nodes = entries.map(m => {
      const title = m.name && m.name !== m.id ? m.name + ' · ' + m.id : m.id;
      return new Option(title, m.id);
    });
    model.replaceChildren(first, ...nodes);
    model.value = entries.some(m => m.id === selected) ? selected : '';
    const count = catalog.models.length;
    const note = catalog.reference ? '参考选项' : count ? '已获取 ' + count + ' 个模型' : '';
    source.textContent = [note, catalog.message].filter(Boolean).join(' · ');
    source.hidden = !source.textContent;
  }
  function picker() {
    const canSwitch =
      catalog.models.length && (catalog.manual || provider.id === 'ark' || provider.id === 'custom' || catalog.partial);
    $('pvAwait').hidden = true;
    mode.hidden = !canSwitch;
    mode.textContent = byHand ? '从列表选择' : provider.id === 'ark' ? '填写接入点 ID' : '手动填写';
    search.hidden = byHand || catalog.models.length <= 12;
    model.hidden = byHand;
    manual.hidden = !byHand;
    $('pvModelLabel').htmlFor = byHand ? 'providerManual' : 'providerModel';
    sync();
  }
  function listReady(list, previous = '', wasManual = false) {
    catalog = list;
    byHand = !list.models.length || wasManual;
    if (byHand) manual.value = previous;
    options(byHand ? '' : previous);
    picker();
    message(byHand ? '填写模型或接入点 ID 后可测试连接。' : previous ? '可更换本次使用的模型。' : '请选择要使用的模型。');
  }
  function select(p, resume = false) {
    cancel();
    provider = p;
    const current = p.id === stored.provider ? stored : {};
    const custom = p.id === 'custom';
    for (const button of form.querySelectorAll('[data-provider]'))
      button.setAttribute('aria-pressed', button.dataset.provider === p.id);
    $('pvName').textContent = p.name;
    $('pvProtocol').textContent = custom ? '自定义' : protocols[p.protocol];
    $('pvHint').textContent = notes[p.id] || p.baseURL;
    $('pvCustom').hidden = !custom;
    protocol.value = (custom && current.protocol) || p.protocol || 'chat';
    address.value = custom ? current.baseURL || '' : p.baseURL;
    manual.placeholder = p.id === 'ark' ? 'ep-… 或模型 ID' : '输入模型 ID';
    key.value = '';
    reuseKey = resume && !!active;
    clearModels();
    if (reuseKey && activeList) {
      listReady(activeList, active.model, !activeList.models.some(m => m.id === active.model));
    }
  }
  for (const button of form.querySelectorAll('[data-provider]')) {
    button.onclick = () => {
      if (!saving && provider.id !== button.dataset.provider) select(presets.get(button.dataset.provider));
    };
  }
  key.oninput = () => editConnection(false);
  key.onkeydown = e => {
    if (e.key === 'Enter' && !e.isComposing) {
      e.preventDefault();
      if (!load.disabled) load.click();
    }
  };
  protocol.onchange = address.oninput = () => editConnection(true);
  search.oninput = () => {
    cancel();
    options(model.value);
    message();
    sync();
  };
  mode.onclick = () => {
    byHand = !byHand;
    message();
    picker();
    (byHand ? manual : model).focus();
  };
  model.onchange = manual.oninput = () => {
    cancel();
    message(problem(read()) || '请选择自动分析或仅手动调用。');
    sync();
  };
  load.onclick = async () => {
    if (load.disabled || busy) return;
    const data = read(false),
      why = problem(data, false);
    if (why) return message(why, 'pv-error');
    cancel();
    busy = 'load';
    const id = revision;
    pending = new AbortController();
    clearModels();
    message('正在获取模型列表…');
    try {
      const result = await api('/api/provider/models', data, pending.signal);
      if (!live() || id !== revision) return;
      if (!Array.isArray(result.models) || (!result.models.length && !result.manual))
        throw Error('服务没有返回模型，请确认密钥与服务权限。');
      listReady(result);
    } catch (error) {
      if (live() && id === revision) message(error.message, 'pv-error');
    } finally {
      if (live() && id === revision) {
        pending = null;
        busy = '';
        sync();
      }
    }
  };
  select(provider, true);
  function validate() {
    if (!catalog || busy || saving) return;
    const data = read(),
      why = problem(data);
    if (why) {
      message(why, 'pv-error');
      return;
    }
    return data;
  }
  test.onclick = async () => {
    const data = validate();
    if (!data) return;
    cancel();
    busy = 'test';
    const id = revision;
    pending = new AbortController();
    message('正在发送固定示例…');
    sync();
    try {
      await api('/api/provider/test', data, pending.signal);
      if (live() && id === revision) message('连接成功，模型已响应。', 'pv-ok');
    } catch (error) {
      if (live() && id === revision) message(error.message, 'pv-error');
    } finally {
      if (live() && id === revision) {
        pending = null;
        busy = '';
        sync();
      }
    }
  };
  async function reset() {
    cancel();
    if (active || saved.provider) await apply(null);
    if (!live()) return;
    key.value = '';
    closeDialog();
    selectMode(false);
    toast('已切换到基础规则，未启用 API。');
  }
  async function enable() {
    const data = validate();
    if (!data) return;
    await apply(data, catalog);
    if (!live()) return;
    key.value = '';
    closeDialog();
    selectMode(false);
    if (typeof next === 'function') next();
    else toast('已启用手动分析 · ' + label());
  }
  async function enableAuto() {
    const data = validate();
    if (!data) return;
    await apply(data, catalog);
    if (!live()) return;
    key.value = '';
    closeDialog();
    selectMode(true);
  }
}
const providers = { configured, payload, label, open, init };

function settings(next) {
  return providers.open(next);
}

export { providers, settings };
