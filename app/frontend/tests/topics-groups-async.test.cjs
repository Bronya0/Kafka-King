const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const { transformSync } = require('esbuild');
const { compileScript, parse } = require('vue/compiler-sfc');
const vue = require('vue');
const mitt = require('mitt');

// Compile the actual SFCs and run Vue's real render/update lifecycle; only the
// Wails bridge, Naive host controls, and browser I/O are substituted.
const load = Object.fromEntries(['Topics', 'Groups'].map(name => {
  const filename = join(__dirname, `../src/components/${name}.vue`);
  const { descriptor, errors } = parse(readFileSync(filename, 'utf8'), { filename });
  assert.deepEqual(errors, []);
  const script = compileScript(descriptor, { id: `test-${name}`, inlineTemplate: true });
  const { code } = transformSync(script.content, { format: 'cjs' });
  return [name, new Function('require', 'module', 'localStorage', 'console', `${code}\nreturn module.exports.default;`)];
}));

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
const stub = (tag, { slots: slotNames = ['default'], when = () => true } = {}) => ({
  inheritAttrs: false,
  setup(_, { attrs, slots }) {
    return () => when(attrs) ? h(tag, { ...attrs }, slotNames.flatMap(name => slots[name]?.() ?? [])) : null;
  },
});
const isOffsetField = el => el.tag === 'n-input' || el.tag === 'n-input-number';
const setOffset = (page, field, value) => page.update(field, 'value', field.tag === 'n-input' ? value : (value === '' ? null : Number(value)));
const shown = { when: attrs => attrs.show, slots: ['default', 'action'] };
const walk = el => [el, ...el.children.flatMap(walk)];
const text = el => el.text + el.children.map(text).join('');
const ok = results => ({ err: '', results });
const topicList = (...names) => ok(names.map(topic => ({
  topic, partition_count: 2, Err: '',
  partitions: [{ partition: 0, replicas: [1, 2] }, { partition: 1, replicas: [2, 1] }],
})));
const groupList = (...names) => ok(names.map(Group => ({ Group, State: 'Empty' })));
const members = (Group, ...ids) => ok([{ Group, Members: ids.map(MemberID => ({ MemberID })) }]);
const configs = (Name, Value = 'compact') => ok([{ Name, Value }]);
const offsets = (topic, starts, ends, commits) => {
  const map = values => values ? { [topic]: Object.fromEntries(Object.entries(values).map(([id, At]) => [id, { At }])) } : {};
  return { err: '', result: { start_map: map(starts), end_map: map(ends), commit_map: map(commits) } };
};

async function mount(t, name, options = {}) {
  const emitter = mitt();
  const messages = [], dialogs = [], downloads = [];
  const api = { GetTopics: () => topicList('alpha', 'beta'), GetGroups: () => groupList('g1', 'g2'),
    GetTopicConfig: () => configs('cleanup.policy'), GetGroupMembers: ([group]) => members(group, 'member'),
    GetTopicOffsets: () => offsets('alpha', [0, 0], [30, 10], [20, 10]),
    DeleteTopic: () => ok(), DeleteGroup: () => ok(), ResetGroupOffsets: () => ok(),
    DeleteRecords: () => ok(), AlterPartitionReassignments: () => ok(), CreateTopics: () => ok(),
    CreatePartitions: () => ok(), AlterTopicConfig: () => ok(), ...options.api };
  const calls = Object.fromEntries(Object.keys(api).map(method => [method, []]));
  const queued = Object.fromEntries(Object.keys(api).map(method => [method, []]));
  const deferNext = method => {
    const result = Promise.withResolvers();
    queued[method].push(result.promise);
    return result;
  };
  options.prepare?.(deferNext);
  const bridge = Object.fromEntries(Object.entries(api).map(([method, reply]) => [method, async (...args) => {
    calls[method].push(JSON.parse(JSON.stringify(args)));
    return queued[method].length ? queued[method].shift() : reply(...args);
  }]));
  let connection = 'initial';
  const storage = new Map(Object.entries(options.storage ?? {}));
  const modules = {
    vue,
    'naive-ui': {
      ...Object.fromEntries(['Button', 'ButtonGroup', 'DatePicker', 'DataTable', 'Dropdown', 'Icon', 'Input',
        'InputNumber', 'Popconfirm', 'Select', 'Tag', 'Text'].map(name => [
        'N' + name, stub('n-' + name.replace(/([a-z])([A-Z])/g, '$1-$2').toLowerCase()),
      ])),
      NModal: stub('n-modal', shown),
      useMessage: () => Object.fromEntries(['success', 'error', 'warning'].map(kind => [kind, msg => messages.push([kind, msg])])),
      useDialog: () => ({
        info(props) {
          const dialog = { ...props, destroyed: false, destroy() { dialog.destroyed = true; } };
          dialogs.push(dialog);
          return dialog;
        },
        warning(props) { return this.info(props); },
      }),
    },
    '@vicons/material': {},
    '../../wailsjs/go/service/Service': bridge,
    'vue-i18n': { useI18n: () => ({ t: key => key }) },
    '../utils/eventBus': { __esModule: true, default: emitter, getConnectName: () => connection,
      setConnectName: name => { connection = name; } },
    '../utils/common': { renderIcon() {}, renderSelect() {}, refColumns: columns => columns.map(col => col.key ? { sorter: 'default', ...col } : col),
      isValidJson: str => { try { JSON.parse(str); return true; } catch { return false; } },
      createCsvContent: (rows, columns) => rows.map(row => columns.map(col => row[col.key]).join(',')).join('\n'),
      download_file: content => downloads.push(content), getCurrentDateTime: () => '' },
    '../common/ShowOrEdit.vue': { __esModule: true, default: stub('edit') },
  };
  const Page = load[name](module => {
    assert.ok(Object.hasOwn(modules, module), `Unexpected import: ${module}`);
    return modules[module];
  }, { exports: {} }, { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) }, { log() {} });
  const root = node('root');
  const visible = ref(true);
  const Other = { render: () => h('other-page') };
  const app = createApp({ render: () => h(KeepAlive, null, () => h(visible.value ? Page : Other)) });
  for (const tag of ['n-flex', 'n-space', 'n-text', 'n-tabs', 'n-tab-pane', 'n-spin', 'n-select', 'n-form', 'n-form-item',
    'n-dynamic-tags', 'n-switch', 'n-date-picker']) app.component(tag, stub(tag));
  app.component('n-modal', stub('n-modal', shown));
  app.component('n-drawer', stub('n-drawer', shown));
  app.component('n-drawer-content', stub('n-drawer-content', { slots: ['default', 'footer'] }));
  app.mount(root);
  let mounted = true;
  function unmount() { if (mounted) { mounted = false; app.unmount(); } }
  t.after(unmount);
  await flush();

  function find(predicate, scope = root) {
    const match = walk(scope).find(predicate);
    assert.ok(match, 'Expected rendered control');
    return match;
  }
  const table = key => find(el => el.tag === 'n-data-table' && el.props.columns?.some(col => col.key === key));
  function row(key, match) {
    const found = table(key).props.data.find(item => item[key] === match);
    assert.ok(found, `Expected row ${key}=${match}`);
    return found;
  }
  function cell(tableKey, match, columnKey) {
    const { render } = table(tableKey).props.columns.find(col => col.key === columnKey);
    return render(row(tableKey, match));
  }
  function click(label, scope = root) {
    const { onClick, disabled, loading } = find(el => el.tag === 'n-button' && text(el).trim() === label, scope).props;
    return !disabled && !loading ? onClick() : undefined;
  }
  const update = (el, prop, value) => {
    const camel = prop.replace(/-([a-z])/g, (_, letter) => letter.toUpperCase());
    [el.props[`onUpdate:${prop}`] ?? el.props[`onUpdate:${camel}`]].flat().forEach(fn => fn(value));
  };
  const groupActions = id => cell('Group', id, 'actions').children.default();
  const topicAction = (topic, action) => cell('topic', topic, 'actions').props.onSelect(action);
  const pop = (tag, title) => find(el => el.tag === tag && (title === undefined || el.props.title === title));
  return {
    calls, deferNext, dialogs, messages, downloads, emitter, unmount, find, table, row, cell, topicAction, click,
    rows: key => table(key).props.data.map(item => item[key]),
    loading: () => pop('n-spin').props.show,
    groupChoices: () => find(el => el.tag === 'n-select' && el.props.placeholder === 'topic.selectedGroup').props.options.map(x => x.value),
    groupAction: (group, n) => groupActions(group)[n].props.onClick(),
    deleteGroup(group) {
      const button = groupActions(group)[2];
      if (button.props.onPositiveClick) return { confirm: button.props.onPositiveClick }; // old NPopconfirm
      button.props.onClick();
      return { confirm: dialogs.at(-1).onPositiveClick, dialog: dialogs.at(-1) };
    },
    update, pop,
    modalButton: (title, label) => find(el => el.tag === 'n-button' && text(el).trim() === label, pop('n-modal', title)),
    visible: (tag, title) => walk(root).some(el => el.tag === tag && (title === undefined || el.props.title === title)),
    cluster(name = 'next') { connection = name; emitter.emit('selectNode', { name }); },
    search(value, placeholder) {
      const el = find(el => el.tag === 'n-input' && el.props.placeholder === placeholder);
      update(el, 'value', value);
    },
    group(value) { update(find(el => el.tag === 'n-select' && el.props.placeholder === 'topic.selectedGroup'), 'value', value); },
    tab(value) { const el = pop('n-tabs'); if (arguments.length) update(el, 'value', value); else return el.props.value; },
    async show(isVisible) { visible.value = isVisible; await nextTick(); },
  };
}

for (const view of ['Topics', 'Groups']) {
  test(`${view}: a response from the old cluster cannot become the visible list`, async t => {
    const list = view === 'Topics' ? 'GetTopics' : 'GetGroups';
    const key = view === 'Topics' ? 'topic' : 'Group';
    let pending, oldGroups;
    const page = await mount(t, view, { prepare(defer) {
      pending = defer(list);
      if (view === 'Topics') oldGroups = defer('GetGroups');
    } });
    page.cluster();
    await flush();
    const current = page.rows(key);
    pending.resolve(view === 'Topics' ? topicList('old-topic') : groupList('old-group'));
    oldGroups?.resolve(groupList('old-option'));
    await flush();
    assert.deepEqual(page.rows(key), current);
    if (view === 'Topics') assert.deepEqual(page.groupChoices(), ['g1', 'g2']);
  });

  test(`${view}: latest refresh owns loading and discards errors from the previous one`, async t => {
    const page = await mount(t, view);
    const list = view === 'Topics' ? 'GetTopics' : 'GetGroups';
    const old = page.deferNext(list), fresh = page.deferNext(list);
    page.click('common.refresh');
    page.click('common.refresh');
    old.reject(new Error('superseded'));
    await flush();
    assert.equal(page.loading(), true);
    assert.deepEqual(page.messages, []);
    fresh.resolve(ok([]));
    await flush();
    assert.equal(page.loading(), false);
  });

  test(`${view}: unmount unsubscribes from cluster changes and discards late notifications`, async t => {
    const page = await mount(t, view);
    const list = view === 'Topics' ? 'GetTopics' : 'GetGroups';
    const pending = page.deferNext(list);
    page.click('common.refresh');
    page.unmount();
    pending.reject(new Error('unmounted'));
    page.cluster();
    await flush();
    assert.equal(page.calls[list].length, 2);
    assert.deepEqual(page.messages, []);
  });
}

test('Topics: reconnect with the same name destroys the delete confirmation and rejects the old callback', async t => {
  const page = await mount(t, 'Topics');
  page.topicAction('alpha', 'deleteTopic');
  const confirmation = page.dialogs.at(-1);
  page.cluster('initial');
  await flush();
  await confirmation.onPositiveClick();
  assert.deepEqual(page.calls.DeleteTopic, []);
  assert.equal(confirmation.destroyed, true);
});

for (const [action, title, method] of [
  ['deleteRecords', 'topic.deleteRecords', 'DeleteRecords'],
  ['reassign', 'topic.reassign', 'AlterPartitionReassignments'],
  ['viewPartition', 'topic.add_partition', 'CreatePartitions'],
]) {
  test(`Topics: ${method} cannot submit a form from the previous cluster`, async t => {
    const page = await mount(t, 'Topics');
    await page.topicAction('alpha', action);
    if (action === 'viewPartition') page.click(title);
    await nextTick();
    const submit = page.modalButton(title, 'common.enter').props.onClick;
    page.cluster();
    await flush();
    await submit();
    assert.deepEqual(page.calls[method], []);
    assert.equal(page.visible('n-modal', title), false);
  });
}

test('Topics: a filter change makes a held row confirmation stale before the next render', async t => {
  const page = await mount(t, 'Topics');
  page.topicAction('alpha', 'deleteTopic');
  const confirmation = page.dialogs.at(-1);
  page.search('beta', 'topic.add_name');
  await confirmation.onPositiveClick();
  assert.deepEqual(page.calls.DeleteTopic, []);
  assert.deepEqual(page.rows('topic'), ['beta']);
  assert.equal(confirmation.destroyed, true);
});

test('Topics: failed config load must not show/edit the previous topic under the new label', async t => {
  const page = await mount(t, 'Topics');
  await page.topicAction('alpha', 'viewConfig');
  const edit = page.cell('Name', 'cleanup.policy', 'Value').props.onUpdateValue;
  page.tab('Topic');
  const bad = page.deferNext('GetTopicConfig');
  const configRequest = page.topicAction('beta', 'viewConfig');
  bad.resolve({ err: 'configuration not available' });
  await configRequest;
  await flush();
  await edit('delete');
  assert.deepEqual(page.rows('Name'), []);
  assert.deepEqual(page.calls.AlterTopicConfig, []);
  assert.deepEqual(page.messages, [['error', 'configuration not available']]);
});

test('Topics: out-of-order config reads and manual tab changes cannot redirect the view', async t => {
  const page = await mount(t, 'Topics');
  const first = page.deferNext('GetTopicConfig'), second = page.deferNext('GetTopicConfig');
  page.topicAction('alpha', 'viewConfig');
  page.tab('Topic');
  page.topicAction('beta', 'viewConfig');
  second.resolve(configs('retention.ms', '60000'));
  await flush();
  page.tab('Topic');
  first.resolve(configs('cleanup.policy'));
  await flush();
  assert.equal(page.tab(), 'Topic');
  page.tab('Config');
  await nextTick();
  assert.deepEqual(page.rows('Name'), ['retention.ms']);
});

test('Topics: config filtering hides the row and invalidates its previous edit callback', async t => {
  const page = await mount(t, 'Topics');
  await page.topicAction('alpha', 'viewConfig');
  const edit = page.cell('Name', 'cleanup.policy', 'Value').props.onUpdateValue;
  page.search('retention', 'search');
  await edit('delete');
  assert.deepEqual(page.calls.AlterTopicConfig, []);
  assert.deepEqual(page.rows('Name'), []);
  page.search('', 'search');
  await nextTick();
  assert.deepEqual(page.rows('Name'), ['cleanup.policy']);
});

test('Topics: changing groups clears displayed offsets and ignores delayed data even after changing back', async t => {
  const page = await mount(t, 'Topics');
  page.group('g1');
  await page.topicAction('alpha', 'viewOffset');
  assert.equal(page.row('topic', 'alpha').CommittedOffset, 30);
  const old = page.deferNext('GetTopicOffsets');
  page.topicAction('alpha', 'viewOffset');
  page.group('g2');
  await nextTick();
  assert.equal(page.row('topic', 'alpha').CommittedOffset ?? null, null);
  page.group('g1');
  old.resolve(offsets('alpha', [0, 0], [100, 30], [40, 10]));
  await flush();
  assert.equal(page.row('topic', 'alpha').CommittedOffset ?? null, null);
});

test('Topics: a pending page offset read is discarded once the topic filter changes', async t => {
  const page = await mount(t, 'Topics');
  page.group('g1');
  const pending = page.deferNext('GetTopicOffsets');
  page.topicAction('alpha', 'viewOffset');
  page.search('beta', 'topic.add_name');
  pending.resolve(offsets('alpha', [0, 0], [100, 30], [40, 10]));
  await flush();
  assert.deepEqual(page.rows('topic'), ['beta']);
  page.search('', 'topic.add_name');
  await flush();
  assert.equal(page.row('topic', 'alpha').EndOffset ?? null, null);
});

test('Topics: lag is partition-based, zero is valid, and missing commits do not leave stale fields', async t => {
  let reply = offsets('alpha', [0, 0], [0, 120], [10, 80]);
  const page = await mount(t, 'Topics', { api: { GetTopicOffsets: () => reply } });
  page.group('g1');
  await page.topicAction('alpha', 'viewOffset');
  const lag = () => {
    const col = page.table('topic').props.columns.find(col => col.key === 'lag');
    const row = page.row('topic', 'alpha');
    return col.render ? col.render(row) : row[col.key];
  };
  assert.equal(lag(), 40, 'a commit beyond the end of one partition must not cancel another partition’s lag');
  reply = offsets('alpha', [0, 0], [0, 130], [-1, 0]);
  await page.topicAction('alpha', 'viewOffset');
  assert.equal(page.row('topic', 'alpha').CommittedOffset ?? null, null);
  assert.equal(lag() ?? null, null);
  await page.topicAction('alpha', 'viewPartition');
  assert.equal(page.row('partition', 0).CommittedOffset ?? null, null);
  assert.equal(page.row('partition', 0).EndOffset, 0);
  assert.equal(page.row('partition', 1).CommittedOffset, 0);
  reply = offsets('alpha', [0, 0], [0, 140]);
  await page.click('common.read Offsets', page.find(el => el.tag === 'n-tab-pane' && el.props.name === 'Partition'));
  assert.equal(page.row('partition', 1).CommittedOffset ?? null, null);
});

test('Topics: no matches means no offset request, not a broker-wide offset scan', async t => {
  const page = await mount(t, 'Topics', { api: { GetTopics: () => ok([]) } });
  page.group('g1');
  await nextTick();
  await page.click('common.read Offsets');
  assert.deepEqual(page.calls.GetTopicOffsets, []);
});

test('Topics: a topic with no partition metadata can still be opened without a runtime error', async t => {
  const page = await mount(t, 'Topics', { api: { GetTopics: () => ok([{ topic: 'alpha', partitions: null, Err: 'unavailable' }]) } });
  await page.topicAction('alpha', 'viewPartition');
  assert.deepEqual(page.rows('partition'), []);
  assert.deepEqual(page.messages, []);
  assert.equal(page.tab(), 'Partition');
});

test('Topics: an invalid creation config may not silently create the topic with broker defaults', async t => {
  const page = await mount(t, 'Topics');
  page.click('topic.add');
  await nextTick();
  page.update(page.find(el => el.tag === 'n-dynamic-tags'), 'value', ['new-topic']);
  page.update(page.find(el => el.tag === 'n-input' && el.props.type === 'textarea'), 'value', '{"cleanup.policy":');
  await page.click('common.enter', page.pop('n-drawer'));
  assert.deepEqual(page.calls.CreateTopics, []);
  assert.equal(page.messages.at(-1)?.[0], 'error');
});

test('Topics: blank offset is rejected; only an explicit zero sends a delete-before request', async t => {
  const page = await mount(t, 'Topics');
  page.topicAction('alpha', 'deleteRecords');
  await nextTick();
  page.update(page.find(el => el.tag === 'n-switch'), 'value', false);
  await nextTick();
  const modal = page.pop('n-modal', 'topic.deleteRecords');
  const offset = page.find(isOffsetField, modal);
  setOffset(page, offset, '');
  await page.click('common.enter', modal);
  assert.deepEqual(page.calls.DeleteRecords, []);
  setOffset(page, offset, '0');
  await page.click('common.enter', modal);
  assert.deepEqual(page.calls.DeleteRecords, [['alpha', [], 0]]);
});

test('Groups: a missing or failed member response cannot open the previous member list', async t => {
  let result = members('g1', 'a');
  const page = await mount(t, 'Groups', { api: { GetGroupMembers: () => result } });
  await page.groupAction('g1', 0);
  assert.deepEqual(page.rows('MemberID'), ['a']);
  page.update(page.pop('n-drawer'), 'show', false);
  await nextTick();
  result = ok([]);
  await page.groupAction('g2', 0);
  assert.equal(page.visible('n-drawer'), false);
  assert.deepEqual(page.messages, [['warning', 'message.noMemberFound']]);
});

test('Groups: switching to a new cluster while members load cannot reopen the drawer', async t => {
  const page = await mount(t, 'Groups');
  const old = page.deferNext('GetGroupMembers');
  page.groupAction('g1', 0);
  page.cluster();
  old.resolve(members('g1', 'old-member'));
  await flush();
  assert.equal(page.visible('n-drawer'), false);
});

test('Groups: clearing search restores all groups and a filter invalidates a pending member response', async t => {
  const page = await mount(t, 'Groups');
  const pending = page.deferNext('GetGroupMembers');
  page.groupAction('g1', 0);
  page.search('g2', 'search');
  await flush();
  assert.deepEqual(page.rows('Group'), ['g2']);
  pending.resolve(members('g1', 'stale-member'));
  await flush();
  assert.equal(page.visible('n-drawer'), false);
  page.search(null, 'search');
  await nextTick();
  assert.deepEqual(page.rows('Group'), ['g1', 'g2']);
});

test('Groups: switching clusters invalidates a pending reset even for equal group IDs', async t => {
  const page = await mount(t, 'Groups');
  page.groupAction('g1', 1);
  await nextTick();
  const submit = page.modalButton('group.resetTitle', 'common.enter').props.onClick;
  page.cluster();
  await flush();
  await submit();
  assert.deepEqual(page.calls.ResetGroupOffsets, []);
  assert.equal(page.visible('n-modal', 'group.resetTitle'), false);
});

test('Groups: a held delete confirmation cannot delete after filtering that group out', async t => {
  const page = await mount(t, 'Groups');
  const { confirm } = page.deleteGroup('g1');
  page.search('g2', 'search');
  await confirm();
  assert.deepEqual(page.calls.DeleteGroup, []);
});

test('Groups: clearing an absolute reset offset must not reset to zero', async t => {
  const page = await mount(t, 'Groups');
  page.groupAction('g1', 1);
  await nextTick();
  const modal = page.pop('n-modal', 'group.resetTitle');
  page.update(page.find(el => el.tag === 'n-select', modal), 'value', 'absolute');
  await nextTick();
  const field = page.find(isOffsetField, modal);
  setOffset(page, field, '');
  await page.click('common.enter', modal);
  assert.deepEqual(page.calls.ResetGroupOffsets, []);
  setOffset(page, field, '0');
  await page.click('common.enter', modal);
  assert.deepEqual(page.calls.ResetGroupOffsets, [['g1', [], 'absolute', 0]]);
});

for (const view of ['Topics', 'Groups']) {
  const topics = view === 'Topics';
  const method = topics ? 'DeleteTopic' : 'DeleteGroup';
  function openDelete(page) {
    if (!topics) return page.deleteGroup('g1');
    page.topicAction('alpha', 'deleteTopic');
    const dialog = page.dialogs.at(-1);
    return { confirm: dialog.onPositiveClick, dialog };
  }

  test(`${view}: a confirmation is consumed even when the first write returns an error`, async t => {
    const page = await mount(t, view, { api: { [method]: () => ({ err: 'write failed' }) } });
    const { confirm } = openDelete(page);
    await confirm();
    // A second click during the confirmation's leave transition must be ignored.
    await confirm();
    assert.equal(page.calls[method].length, 1);
    assert.deepEqual(page.messages, [['error', 'write failed']]);
  });

  test(`${view}: a write sent before switching cannot refresh or notify in the new cluster`, async t => {
    const page = await mount(t, view);
    const pending = page.deferNext(method);
    const old = openDelete(page).confirm();
    assert.equal(page.calls[method].length, 1);
    page.cluster();
    await flush();
    const read = topics ? 'GetTopics' : 'GetGroups';
    const reads = page.calls[read].length;
    let notifications = 0;
    page.emitter.on('refreshTopic', () => { notifications++; });
    pending.resolve(ok());
    await old;
    await flush();
    assert.equal(page.calls[read].length, reads);
    assert.deepEqual(page.messages, []);
    assert.equal(notifications, 0);
  });

  test(`${view}: leaving a KeepAlive page closes delete confirmations without breaking later deletes`, async t => {
    const page = await mount(t, view);
    const old = openDelete(page);
    await page.show(false);
    await flush();
    await page.show(true);
    await old.confirm();
    assert.equal(old.dialog.destroyed, true);
    assert.deepEqual(page.calls[method], []);
    await openDelete(page).confirm();
    await flush();
    assert.deepEqual(page.calls[method], topics ? [[['alpha']]] : [['g1']]);
    assert.deepEqual(page.messages, [['success', 'common.deleteFinish']]);
  });
}

test('Topics: sorted pages and checked topics define the offset targets, including after returning to the tab', async t => {
  const page = await mount(t, 'Topics', { api: { GetTopics: () => topicList('alpha', 'beta', 'gamma') } });
  const table = () => page.table('topic');
  table().props.pagination.onUpdatePageSize(1);
  table().props['onUpdate:sorter']({ columnKey: 'topic', sorter: 'default', order: 'descend' });
  await nextTick();
  assert.deepEqual(page.rows('topic'), ['gamma']);
  page.update(table(), 'checked-row-keys', ['gamma']);
  table().props.pagination.onUpdatePage(2);
  await nextTick();
  assert.deepEqual(page.rows('topic'), ['beta']);
  page.group('g1');
  await page.click('common.read Offsets');
  assert.deepEqual(page.calls.GetTopicOffsets.at(-1), [['gamma'], 'g1']);
  page.update(table(), 'checked-row-keys', []);
  await page.click('common.read Offsets');
  assert.deepEqual(page.calls.GetTopicOffsets.at(-1), [['beta'], 'g1']);
  await page.topicAction('beta', 'viewPartition');
  page.tab('Topic');
  await nextTick();
  assert.equal(table().props.columns.find(col => col.key === 'topic').sortOrder, 'descend');
  assert.deepEqual(page.rows('topic'), ['beta']);
});

test('Topics: an unsuccessful offset refresh clears that topic’s previous offset values', async t => {
  let reply = offsets('alpha', [0, 0], [30, 10], [20, 10]);
  const page = await mount(t, 'Topics', { api: { GetTopicOffsets: () => reply } });
  page.group('g1');
  await page.topicAction('alpha', 'viewOffset');
  assert.equal(page.row('topic', 'alpha').lag, 10);
  reply = { err: 'broker did not return offsets' };
  await page.topicAction('alpha', 'viewOffset');
  assert.equal(page.row('topic', 'alpha').EndOffset ?? null, null);
  assert.equal(page.row('topic', 'alpha').lag ?? null, null);
  assert.deepEqual(page.messages, [['error', 'broker did not return offsets']]);
});

test('Topics and Groups: offset text must be an explicit safe integer, not a coerced number', async t => {
  for (const view of ['Topics', 'Groups']) {
    const page = await mount(t, view);
    const topics = view === 'Topics';
    const title = topics ? 'topic.deleteRecords' : 'group.resetTitle';
    const method = topics ? 'DeleteRecords' : 'ResetGroupOffsets';
    if (topics) page.topicAction('alpha', 'deleteRecords');
    else page.groupAction('g1', 1);
    await nextTick();
    const modal = page.pop('n-modal', title);
    if (topics) assert.equal(page.find(el => el.tag === 'n-switch', modal).props.value, false);
    else page.update(page.find(el => el.tag === 'n-select', modal), 'value', 'absolute');
    await nextTick();
    const field = page.find(isOffsetField, modal);
    for (const input of [undefined, '1.6', '-1', '9007199254740993']) {
      if (input !== undefined) setOffset(page, field, input);
      await page.click('common.enter', modal);
      assert.deepEqual(page.calls[method], [], `must reject ${input ?? 'an untouched offset'} in ${view}`);
    }
    setOffset(page, field, '9007199254740991');
    await page.click('common.enter', modal);
    assert.deepEqual(page.calls[method], topics ? [['alpha', [], Number.MAX_SAFE_INTEGER]]
      : [['g1', [], 'absolute', Number.MAX_SAFE_INTEGER]]);
  }
});

test('a leaving confirm button cannot submit a different form opened after reconnection', async t => {
  for (const view of ['Topics', 'Groups']) {
    const page = await mount(t, view);
    const topics = view === 'Topics';
    const title = topics ? 'topic.deleteRecords' : 'group.resetTitle';
    const method = topics ? 'DeleteRecords' : 'ResetGroupOffsets';
    const open = name => topics ? page.topicAction(name, 'deleteRecords') : page.groupAction(name, 1);
    const selectAll = () => {
      if (topics) page.update(page.find(el => el.tag === 'n-switch'), 'value', true);
    };
    open(topics ? 'alpha' : 'g1');
    await nextTick();
    selectAll();
    const stale = page.modalButton(title, 'common.enter').props.onClick;
    page.cluster();
    await flush();
    open(topics ? 'beta' : 'g2');
    await nextTick();
    selectAll();
    await stale();
    assert.deepEqual(page.calls[method], []);
    await page.click('common.enter', page.pop('n-modal', title));
    assert.deepEqual(page.calls[method], topics ? [['beta', [], -1]] : [['g2', [], 'end', 0]]);
  }
});

test('Topics: adding partitions validates the literal count and refreshes the same topic detail', async t => {
  let metadata = topicList('alpha', 'beta');
  const page = await mount(t, 'Topics', { api: { GetTopics: () => metadata } });
  await page.topicAction('alpha', 'viewPartition');
  page.click('topic.add_partition');
  await nextTick();
  const modal = page.pop('n-modal', 'topic.add_partition');
  const field = page.find(isOffsetField, modal);
  setOffset(page, field, '1.6');
  await page.click('common.enter', modal);
  assert.deepEqual(page.calls.CreatePartitions, []);
  metadata = topicList('alpha', 'beta');
  metadata.results[0].partitions.push({ partition: 2, replicas: [1, 2] });
  setOffset(page, field, '1');
  await page.click('common.enter', modal);
  await flush();
  assert.deepEqual(page.calls.CreatePartitions, [[['alpha'], 1]]);
  assert.equal(page.tab(), 'Partition');
  assert.deepEqual(page.rows('partition'), [0, 1, 2]);
});

test('Topics: a failed refresh of the current config prevents editing old values', async t => {
  let reply = configs('cleanup.policy');
  const page = await mount(t, 'Topics', { api: { GetTopicConfig: () => reply } });
  await page.topicAction('alpha', 'viewConfig');
  const edit = page.cell('Name', 'cleanup.policy', 'Value').props.onUpdateValue;
  reply = { err: 'cannot refresh config' };
  const configTab = page.find(el => el.tag === 'n-tab-pane' && el.props.name === 'Config');
  await page.click('common.refresh', configTab);
  await edit('delete');
  assert.deepEqual(page.rows('Name'), []);
  assert.deepEqual(page.calls.AlterTopicConfig, []);
  assert.deepEqual(page.messages, [['error', 'cannot refresh config']]);
});

test('Topics: an offset lookup includes partitions added since the last metadata refresh', async t => {
  const reply = offsets('alpha', [0, 0, 100], [20, 20, 150], [10, 20, 100]);
  const page = await mount(t, 'Topics', { api: { GetTopicOffsets: () => reply } });
  page.group('g1');
  await page.topicAction('alpha', 'viewOffset');
  assert.equal(page.row('topic', 'alpha').EndOffset, 190);
  assert.equal(page.row('topic', 'alpha').lag, 60);
});
