const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const { transformSync } = require('esbuild');
const { compileScript, parse } = require('vue/compiler-sfc');
const vue = require('vue');
const mitt = require('mitt');

// As in topics-groups-async.test.cjs, render the real SFC with Vue and stub
// the Naive host controls and Wails calls (no desktop runtime or broker).
const filename = join(__dirname, '../src/components/Acl.vue');
const { descriptor, errors } = parse(readFileSync(filename, 'utf8'), { filename });
assert.deepEqual(errors, []);
const script = compileScript(descriptor, { id: 'test-acl', inlineTemplate: true });
const { code } = transformSync(script.content, { format: 'cjs' });
const load = new Function('require', 'module', 'console', `${code}\nreturn module.exports.default;`);

const { createRenderer, h, KeepAlive, nextTick, ref } = vue;
const node = (tag, text = '') => ({ tag, text, props: {}, children: [], parent: null });
function remove(el) {
  if (!el.parent) return;
  const { children } = el.parent;
  children.splice(children.indexOf(el), 1);
  el.parent = null;
}
const { createApp } = createRenderer({
  createElement: tag => node(tag),
  createText: text => node('#text', text),
  createComment: () => node('#comment'),
  setText: (el, text) => { el.text = text; },
  setElementText: (el, text) => { el.text = text; el.children.length = 0; },
  parentNode: el => el.parent,
  nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1] ?? null,
  patchProp: (el, key, _, value) => { el.props[key] = value; },
  insert(el, parent, anchor = null) {
    remove(el);
    const { children } = parent;
    children.splice(anchor ? children.indexOf(anchor) : children.length, 0, el);
    el.parent = parent;
  },
  remove,
});

const stub = (tag, render = (_, slots) => slots.default?.()) => ({
  inheritAttrs: false,
  setup(_, { attrs, slots }) {
    return () => h(tag, { ...attrs }, render(attrs, slots));
  },
});
const walk = el => [el, ...el.children.flatMap(walk)];
const text = el => el.text + el.children.map(text).join('');
const ok = (results = []) => ({ err: '', results });
const literal = {
  principal: 'User:alice', host: '192.0.2.1', resourceType: 'TOPIC', resourceName: 'orders',
  operation: 'ALL', patternType: 'LITERAL', permissionType: 'DENY',
};
const prefixed = { ...literal, patternType: 'PREFIXED' };
const other = { ...literal, resourceName: 'payments' };

async function mount(t, initial = [literal]) {
  const emitter = mitt();
  const connectionSwitching = ref(false);
  let connection = 'primary', rows = initial;
  const messages = [];
  const calls = { GetAcls: [], CreateAcl: [], DeleteAcl: [] };
  const queued = { GetAcls: [], CreateAcl: [], DeleteAcl: [] };
  const bridge = Object.fromEntries(Object.keys(calls).map(method => [method, async (...args) => {
    calls[method].push({ connection, args: JSON.parse(JSON.stringify(args)) });
    return queued[method].shift() ?? ok(method === 'GetAcls' ? rows.map(row => ({ ...row })) : []);
  }]));
  const components = {
    NButton: stub('n-button'), NForm: stub('n-form'), NFormItem: stub('n-form-item'),
    NInput: stub('n-input'), NSelect: stub('n-select'), NSpace: stub('n-space'),
    NDataTable: stub('n-data-table', ({ columns, data }) => data.map(row =>
      h('acl-row', { row }, [columns.find(col => col.key === 'actions').render(row)]))),
  };
  const modules = {
    vue,
    'naive-ui': { ...components, useMessage: () => ({
      success: msg => messages.push(['success', msg]), error: msg => messages.push(['error', msg]),
    }) },
    '@vicons/material': {},
    '../../wailsjs/go/service/Service': bridge,
    'vue-i18n': { useI18n: () => ({ t: key => key }) },
    '../utils/common': { refColumns: columns => columns, renderIcon() {} },
    '../utils/eventBus': { __esModule: true, default: emitter, connectionSwitching, getConnectName: () => connection },
  };
  const Page = load(id => {
    assert.ok(Object.hasOwn(modules, id), `Unexpected import: ${id}`);
    return modules[id];
  }, { exports: {} }, { log() {} });
  const root = node('root');
  const visible = ref(true);
  const Other = { render: () => h('other-page') };
  const app = createApp({ render: () => h(KeepAlive, null, () => h(visible.value ? Page : Other)) });
  for (const tag of ['n-flex', 'n-text', 'n-spin']) app.component(tag, stub(tag));
  app.component('n-modal', {
    inheritAttrs: false,
    setup(_, { attrs, slots }) {
      return () => attrs.show ? h('n-modal', { ...attrs }, [slots.default?.(), slots.action?.()]) : null;
    },
  });
  app.mount(root);
  let mounted = true;
  function unmount() { if (mounted) { mounted = false; app.unmount(); } }
  t.after(unmount);
  await flush();

  const find = (predicate, scope = root) => {
    const el = walk(scope).find(predicate);
    assert.ok(el, 'Expected rendered control');
    return el;
  };
  const modal = title => walk(root).find(el => el.tag === 'n-modal' && el.props.title === title);
  const button = (label, scope = root) => find(el => el.tag === 'n-button' && text(el).trim() === label, scope);
  const click = (label, scope) => {
    const { disabled, loading, onClick } = button(label, scope).props;
    if (!disabled && !loading) return onClick();
  };
  const field = (placeholder, scope) => find(el => el.props.placeholder === placeholder, scope);
  const setField = (placeholder, value, scope) => field(placeholder, scope).props['onUpdate:value'](value);

  return {
    calls, messages, emitter, connectionSwitching, unmount, modal, button, click, field, setField,
    deferNext(method) {
      const reply = Promise.withResolvers();
      queued[method].push(reply.promise);
      return reply;
    },
    cluster(name = 'secondary', nextRows = [other]) {
      connection = name;
      rows = nextRows;
      emitter.emit('selectNode', { name });
    },
    async show(value) { visible.value = value; await nextTick(); },
    rows: () => find(el => el.tag === 'n-data-table').props.data,
    loading: () => find(el => el.tag === 'n-spin').props.show,
    deleteButton(patternType = 'LITERAL') {
      return button('common.delete', find(el => el.tag === 'acl-row' && el.props.row.patternType === patternType));
    },
  };
}

async function confirmDelete(page, patternType) {
  const count = page.calls.DeleteAcl.length;
  page.deleteButton(patternType).props.onClick();
  assert.equal(page.calls.DeleteAcl.length, count, 'the row button must not delete immediately');
  await nextTick();
  const dialog = page.modal('acl.delete');
  assert.ok(dialog, 'expected a separate delete confirmation');
  return { dialog, confirm: page.button('common.enter', dialog).props.onClick };
}

async function fillCreate(page, principal) {
  page.click('acl.add');
  await nextTick();
  const modal = page.modal('acl.add');
  assert.ok(modal);
  const fields = { principal, resourceType: 'TOPIC', resourceName: 'orders', operation: 'WRITE', permissionType: 'ALLOW' };
  for (const [name, value] of Object.entries(fields)) page.setField(`acl.${name}Placeholder`, value, modal);
  return { modal, submit: page.button('common.enter', modal).props.onClick, payload: { ...fields, host: '*' } };
}

test('ACL: switching clears old rows and a late refresh cannot replace the new list', async t => {
  const page = await mount(t);
  const old = page.deferNext('GetAcls');
  page.click('common.refresh');
  const current = page.deferNext('GetAcls');
  page.cluster();
  await flush();
  assert.deepEqual(page.rows(), []);
  assert.equal(page.loading(), true);
  current.resolve(ok([other]));
  await flush();
  old.resolve(ok([literal]));
  await flush();
  assert.deepEqual(page.rows(), [other]);
  assert.equal(page.loading(), false);
  assert.deepEqual(page.messages, []);
});

test('ACL: only the latest refresh owns loading and errors', async t => {
  const page = await mount(t);
  const old = page.deferNext('GetAcls'), current = page.deferNext('GetAcls');
  page.click('common.refresh');
  page.click('common.refresh');
  old.reject(new Error('stale list error'));
  await flush();
  assert.equal(page.loading(), true);
  assert.deepEqual(page.messages, []);
  current.resolve(ok(null));
  await flush();
  assert.equal(page.loading(), false);
  assert.deepEqual(page.rows(), []);
});

test('ACL: confirmation displays and sends the exact prefixed rule once, then refreshes', async t => {
  const page = await mount(t, [literal, prefixed]);
  const canceled = await confirmDelete(page, 'LITERAL');
  page.click('common.cancel', canceled.dialog);
  await nextTick();
  assert.ok(!page.modal('acl.delete'));

  const { dialog, confirm } = await confirmDelete(page, 'PREFIXED');
  assert.match(text(dialog), /common\.deleteOk/);
  for (const value of ['primary', ...Object.values(prefixed)]) {
    assert.ok(text(dialog).includes(value), `confirmation should show ${value}`);
  }
  canceled.confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);
  const deleted = page.deferNext('DeleteAcl');
  confirm();
  confirm();
  assert.deepEqual(page.calls.DeleteAcl, [{ connection: 'primary', args: [prefixed] }]);

  const beforeDelete = page.deferNext('GetAcls');
  page.click('common.refresh');
  const afterDelete = page.deferNext('GetAcls');
  deleted.resolve(ok());
  await flush();
  assert.equal(page.calls.GetAcls.length, 3, 'success starts exactly one post-delete refresh');
  afterDelete.resolve(ok([literal]));
  await flush();
  beforeDelete.resolve(ok([literal, prefixed]));
  await flush();
  confirm();
  assert.equal(page.calls.DeleteAcl.length, 1);
  assert.deepEqual(page.rows(), [literal]);
  assert.deepEqual(page.messages, [['success', 'common.deleteFinish']]);
});

test('ACL: refresh revokes a held delete, including when the refresh fails', async t => {
  const page = await mount(t);
  const { confirm } = await confirmDelete(page);
  const refresh = page.deferNext('GetAcls');
  page.click('common.refresh');
  confirm();
  await flush();
  assert.ok(!page.modal('acl.delete'));
  refresh.resolve({ err: 'not authorized to list' });
  await flush();
  assert.equal(page.deleteButton().props.disabled, true);
  confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);
  assert.deepEqual(page.messages, [['error', 'not authorized to list']]);

  await page.click('common.refresh');
  await flush();
  assert.equal(page.deleteButton().props.disabled, false);
  confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);
});

test('ACL: same-name reconnect and leaving a cached tab invalidate held confirmations', async t => {
  const page = await mount(t);
  const old = await confirmDelete(page);
  page.connectionSwitching.value = true;
  old.confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);
  page.cluster('primary', [literal]);
  page.connectionSwitching.value = false;
  await flush();
  assert.ok(!page.modal('acl.delete'));
  old.confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);

  const cached = await confirmDelete(page);
  await page.show(false);
  await page.show(true);
  assert.ok(!page.modal('acl.delete'));
  cached.confirm();
  assert.deepEqual(page.calls.DeleteAcl, []);
});

test('ACL: create dispatch is single-flight and a rejection preserves the form for retry', async t => {
  const page = await mount(t);
  const { modal, submit, payload } = await fillCreate(page, 'User:bob');
  const response = page.deferNext('CreateAcl');
  submit();
  submit();
  await flush();
  const args = [payload];
  assert.deepEqual(page.calls.CreateAcl, [{ connection: 'primary', args }]);
  assert.equal(page.button('common.enter', modal).props.loading, true);

  response.reject('bridge unavailable');
  await flush();
  assert.deepEqual(page.messages, [['error', 'bridge unavailable']]);
  assert.equal(page.field('acl.principalPlaceholder', modal).props.value, 'User:bob');
  await page.click('common.enter', modal);
  await flush();
  submit();
  assert.deepEqual(page.calls.CreateAcl, [{ connection: 'primary', args }, { connection: 'primary', args }]);
  assert.ok(!page.modal('acl.add'));
  assert.equal(page.calls.GetAcls.length, 2);
  assert.deepEqual(page.messages.at(-1), ['success', 'message.addOk']);
});

test('ACL: a late create cannot close, notify, refresh or unlock the new connection’s form', async t => {
  const page = await mount(t);
  const startCreate = async principal => {
    const { submit } = await fillCreate(page, principal);
    const reply = page.deferNext('CreateAcl');
    submit();
    return { reply, submit };
  };
  const old = await startCreate('User:old');
  page.cluster();
  await flush();
  assert.ok(!page.modal('acl.add'));
  const current = await startCreate('User:new');
  old.reply.resolve(ok());
  await flush();
  assert.deepEqual(page.messages, []);
  assert.equal(page.calls.GetAcls.length, 2);
  assert.ok(page.modal('acl.add'));
  old.submit();
  current.submit();
  assert.equal(page.calls.CreateAcl.length, 2);
  current.reply.resolve(ok());
  await flush();
  assert.deepEqual(page.messages, [['success', 'message.addOk']]);
  assert.deepEqual(page.calls.GetAcls.map(call => call.connection), ['primary', 'secondary', 'secondary']);
});

test('ACL: a late delete failure cannot notify or refresh the new cluster', async t => {
  const page = await mount(t);
  const { confirm } = await confirmDelete(page);
  const deleted = page.deferNext('DeleteAcl');
  confirm();
  const current = page.deferNext('GetAcls');
  page.cluster();
  deleted.resolve({ err: 'late delete error' });
  await flush();
  assert.deepEqual(page.messages, []);
  assert.equal(page.calls.GetAcls.length, 2);
  assert.equal(page.loading(), true);
  current.resolve(ok([other]));
  await flush();
  assert.deepEqual(page.rows(), [other]);
});

test('ACL: unmount removes the listener and suppresses late list and write errors', async t => {
  const page = await mount(t);
  const { submit } = await fillCreate(page, 'User:bob');
  const created = page.deferNext('CreateAcl');
  submit();
  const pending = page.deferNext('GetAcls');
  page.click('common.refresh');
  page.unmount();
  assert.equal(page.emitter.all.get('selectNode')?.length ?? 0, 0);
  page.cluster();
  pending.reject(new Error('late list error'));
  created.resolve({ err: 'late create error' });
  await flush();
  assert.equal(page.calls.GetAcls.length, 2);
  assert.deepEqual(page.messages, []);
});
