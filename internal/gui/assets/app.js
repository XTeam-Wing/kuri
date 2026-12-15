import { autoBoard } from './auto/controller.js';
import { kuriScene } from './auto/scene.js';
import { previewForced } from './cleanup/force.js';
import { plan, preset } from './cleanup/trash.js';
import { api, onDiskChange } from './core/api.js';
import { $, closeDialog, modal, toast } from './core/dom.js';
import { ico } from './core/icons.js';
import { connectSession, operation, page, picked, refresh, rowsByID, selected, state, switchPage } from './core/session.js';
import { kuriOrganize } from './pages/organize.js';
import { providers, settings } from './pages/providers.js';
import { bindRecovery, kuriRecovery } from './pages/recovery.js';
import { kuriMap } from './pages/treemap.js';
import { analysisView, explain } from './scan/advice.js';
import { analyzeTarget, artifactPreview, detail, manualCheck, treePreview } from './scan/detail.js';
import { bindFilters, deep, low, paint, table, toggle } from './scan/list.js';
import { syncDialog } from './scan/summary.js';

// Compose views here; independent feature modules never need to attach
// application state, callbacks or credentials to the browser global.

function invalidate() {
  kuriMap.invalidate();
  kuriOrganize.changed();
  kuriRecovery.invalidate();
  autoBoard.invalidate();
}

function renderSnapshot(snapshot) {
  paint();
  if (modal.open) syncDialog();
  if (page === 'log') kuriRecovery.render();
  kuriOrganize.observe();
  autoBoard.observe(snapshot);
}

function renderPage(previous, path) {
  if (previous === 'auto' && page !== 'auto') kuriScene.pause();
  if (previous === 'map' && page !== 'map') kuriMap.close();
  if (previous === 'organize' && page !== 'organize') kuriOrganize.close();
  $('scan').hidden = page === 'organize' || page === 'auto';

  $('organizeRefresh').hidden = page !== 'organize';
  for (const button of document.querySelectorAll('[data-page]')) {
    const isActive = button.dataset.page === page;
    button.classList.toggle('active', isActive);
    button.setAttribute('aria-pressed', isActive);
    $(button.dataset.page + 'Page').hidden = !isActive;
  }
  kuriScene.navigate(page);
  if (page === 'auto') autoBoard.enter();
  if (page === 'map') kuriMap.open(path);
  if (page === 'organize') kuriOrganize.open();
  if (page === 'log') kuriRecovery.render();
}

function init() {
  document.querySelectorAll('[data-icon]').forEach(el => (el.innerHTML = ico(el.dataset.icon)));
  document.querySelectorAll('[data-page]').forEach(button => (button.onclick = () => switchPage(button.dataset.page)));
  $('header').onmousedown = event => {
    if (event.button === 0 && !event.target.closest('button,input'))
      window.webkit?.messageHandlers?.drag?.postMessage('drag');
  };

  connectSession(renderPage, renderSnapshot);
  onDiskChange(invalidate);
  kuriOrganize.onRefresh(autoBoard.invalidate);
  bindFilters();
  bindRecovery();
  $('sort').onchange = () => {
    $('sortText').textContent = $('sort').selectedOptions[0].textContent;
    $('rows').scrollTop = 0;
    table();
  };
  $('choose').onclick = () => preset(low());
  $('deep').onclick = () => preset(deep());
  $('analysis').onclick = analysisView;
  $('force').onclick = () => previewForced(picked());
  $('settings').onclick = () => settings();
  $('explain').onclick = explain;
  $('storage').onclick = () => switchPage('map');
  $('closeModal').onclick = closeDialog;
  $('retryDocker').onclick = async () => {
    const btn = $('retryDocker');
    btn.disabled = true;
    btn.textContent = '正在刷新…';
    try {
      await api('/api/docker', {});
      autoBoard.invalidate();
      await refresh();
    } catch (err) {
      toast(err.message);
    } finally {
      btn.disabled = false;
      btn.textContent = '刷新容器统计';
    }
  };
  modal.oncancel = event => {
    if (operation) event.preventDefault();
  };
  providers.init(autoBoard.selectMode);
  autoBoard.enter();
  $('scan').onclick = async event => {
    try {
      await api(state.scanning ? '/api/stop' : '/api/scan', event.altKey ? { confirm: 'full' } : {});
      selected.clear();
      await refresh();
    } catch (err) {
      toast(err.message);
    }
  };
  $('rows').onclick = e => {
    const choice = e.target.closest('[data-select]');
    if (choice) {
      toggle(choice.dataset.select);
      return;
    }
    const row = e.target.closest('[data-id]');
    if (!row) return;
    const item = rowsByID.get(row.dataset.id),
      action = e.target.closest('[data-tree]')?.dataset.tree;
    if (!item) return;
    if (e.target.closest('[data-analyze]')) return analyzeTarget(item);
    if (e.target.closest('[data-manual]')) return manualCheck(item, null);
    if (action === 'files') return artifactPreview(item);
    if (action === 'ready' || action === 'ignored') return treePreview(item);
    detail(item.id);
  };
  $('rows').onkeydown = e => {
    if (e.key === 'Enter' && e.target.dataset.id) detail(e.target.dataset.id);
  };
  $('plan').onclick = () => plan(false);
  $('clean').onclick = () => plan(true);
  refresh();
}
init();
