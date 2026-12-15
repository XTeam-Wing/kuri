// Exercise public DOM interactions only. Never click a destructive button.
window.addEventListener('load', async () => {
  const q = selector => document.querySelector(selector);
  const count = name => testCalls.filter(path => path === '/api/' + name).length;
  const picked = () => Number(q('#auFoot .au-sel b').textContent);
  function check(ok, message) {
    if (!ok) throw Error(message);
  }
  async function wait(test, message) {
    for (let i = 0; i < 80; i++) {
      if (test()) return;
      await new Promise(resolve => setTimeout(resolve, 20));
    }
    throw Error(message + ': ' + q('#toast').textContent);
  }
  function click(selector) {
    const node = q(selector);
    check(node && !node.disabled && node.getClientRects().length, 'hidden or inactive: ' + selector);
    node.click();
  }
  function input(selector, value, event = 'input') {
    const node = q(selector);
    node.value = value;
    node.dispatchEvent(new Event(event));
  }
  const tab = name => click('[data-page="' + name + '"]');
  const filter = name => click('[data-filter="' + name + '"]');
  const back = () => click('#modalFoot button:first-child');

  try {
    await wait(() => q('[data-au=all]'), 'missing initial plan');
    check(!picked() && !count('auto/assess'), 'unexpected automatic picks or billing');
    click('[data-au=all]');
    check(picked() === 2, 'ordinary selection included a protected row');
    click('[data-au=confirm]');
    check(q('#modal[open]') && !count('force/plan'), 'missing ordinary preview');
    back();
    click('[data-au=all]');
    input('#auSearch', 'bundle');
    click('[data-au=all]');
    check(picked() === 1, 'search selected hidden rows');
    input('#auSearch', '');
    click('[data-au=all]');

    filter('hold');
    check(!q('#auRows .au-tick') && !q('[data-force-index]'), 'host image selectable');
    filter('manual');
    click('[data-force-index]');
    await wait(() => q('.forceRow'), 'single tree preview');
    check(!q('#modalBody details') && q('#modalBody').innerText.includes('16'), 'single preview scope');
    back();
    click('.au-tick');
    check(picked() === 3, 'manual choice missing');
    click('[data-au=confirm]');
    await wait(() => q('#modalBody details'), 'mixed preview');
    click('#modalBody details summary');
    check(
      q('#modalBody').innerText.includes('bundle.zip') && q('#modalBody').innerText.includes('Go 构建缓存'),
      'mixed paths'
    );
    back();

    tab('home');
    click('[data-select=tree]');
    check(!q('#force').disabled && q('#clean').hidden, 'wrong manual action');
    tab('organize');
    click('[data-area=temp]');
    await wait(() => q('[data-select-temp]'), 'group not loaded');
    click('[data-select-temp]');
    for (let i = 0; i < 3; i++) {
      tab('map');
      tab('log');
      tab('home');
      tab('auto');
      tab('organize');
    }
    check(q('[data-select-temp]').checked, 'lost group selection');
    check(count('map') === 1 && count('recovery') === 1 && count('organize') === 1, 'duplicate tab request');
    tab('home');
    check(q('[data-select=tree]').getAttribute('aria-pressed') === 'true', 'lost home selection');
    tab('auto');
    check(picked() === 3 && count('auto/plan') === 1, 'lost review selection');

    click('#settings');
    await wait(() => q('#providerKey'), 'provider form');
    input('#providerKey', 'fixture-only');
    click('#providerLoad');
    await wait(() => q('#providerModel').options.length > 1, 'model list');
    check(!q('#providerModel').value && q('#modalFoot button:last-child').disabled, 'model preselected');
    input('#providerModel', 'example', 'change');
    click('#modalFoot button:last-child');
    await wait(() => q('.au-ai'), 'missing AI evidence');
    check(count('auto/assess') === 1 && count('organize') === 1, 'unexpected repeated assessment');
    if (!window.testResult) window.testResult = 'OK navigation, cache, selection, force preview, provider, assessment';
  } catch (error) {
    window.testResult = error.message + ' ' + JSON.stringify(testCalls);
  }
});
