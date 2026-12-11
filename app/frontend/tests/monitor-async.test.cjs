const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const { transformSync } = require('esbuild');
const { compileScript, parse } = require('vue/compiler-sfc');
const vue = require('vue');
const echarts = require('echarts');
const mitt = require('mitt');

// Compile the real SFC, and use Vue's renderer without a browser or Wails runtime.
const filename = join(__dirname, '../src/components/Monitor.vue');
const { descriptor, errors } = parse(readFileSync(filename, 'utf8'), { filename });
assert.deepEqual(errors, []);
const script = compileScript(descriptor, { id: 'monitor-test', inlineTemplate: true });
const { code } = transformSync(script.content, { format: 'cjs' });
const load = new Function('require', 'module', 'window', 'localStorage', 'setInterval', 'clearInterval', 'console',
  `${code}\nreturn module.exports.default;`);

const { createRenderer, h, KeepAlive, nextTick, ref } = vue;
const node = (tag, text = '') => ({ tag, text, props: {}, children: [], parent: null });
function remove(child) {
  if (!child.parent) return;
  const { children } = child.parent;
  children.splice(children.indexOf(child), 1);
  child.parent = null;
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
  insert(child, parent, anchor = null) {
    remove(child);
    const { children } = parent;
    children.splice(anchor ? children.indexOf(anchor) : children.length, 0, child);
    child.parent = parent;
  },
  remove,
});

const stub = (tag, shown = () => true) => ({
  inheritAttrs: false,
  setup(_, { attrs, slots }) {
    return () => shown(attrs) ? h(tag, { ...attrs }, slots.default?.()) : null;
  },
});
const button = {
  inheritAttrs: false,
  setup(_, { attrs, slots }) {
    // Naive UI Button.handleClick ignores clicks while loading or disabled.
    return () => h('button', { onClick: attrs.loading || attrs.disabled ? undefined : attrs.onClick }, slots.default?.());
  },
};
const walk = el => [el, ...el.children.flatMap(walk)];
const text = el => el.text + el.children.map(text).join('');
const selectLabel = { topics: 'inspection.topicPlaceholder', group: 'inspection.groupPlaceholder' };
const topicList = (...names) => ({ err: '', results: names.map(topic => ({ topic })) });
const groupList = (...names) => ({ err: '', results: names.map(Group => ({ Group })) });
const offsets = (topic, lag) => ({
  err: '', result: {
    start_map: { [topic]: { 0: { At: 0 } } },
    end_map: { [topic]: { 0: { At: 100 + lag } } },
    commit_map: { [topic]: { 0: { At: 100 } } },
  },
});

async function mount(t, {
  getTopics = () => topicList('orders', 'payments'), getGroups = () => groupList('g', 'other'), persist = () => {},
} = {}) {
  const emitter = mitt();
  const polls = [], alerts = [], messages = [], charts = [];
  const timers = new Map();
  const listeners = new Map();
  const window = {
    addEventListener: (name, listener) => listeners.set(name, listener),
    removeEventListener: name => listeners.delete(name),
  };
  const alertKey = 'kafkaKingAlertConfig';
  const storage = new Map([[alertKey, JSON.stringify({
    enabled: true, threshold: 10, webhook_url: 'https://old.invalid', message_template: '{}',
  })]]);
  const localStorage = {
    getItem: key => storage.get(key) ?? null,
    setItem(key, value) {
      persist(key, value);
      storage.set(key, value);
    },
  };
  const modules = {
    vue,
    'echarts/core': {
      use() {},
      init() {
        const chart = echarts.init(null, 'dark', { renderer: 'svg', ssr: true, width: 600, height: 440 });
        charts.push(chart);
        chart.setOption({ animation: false });
        return chart;
      },
    },
    'naive-ui': {
      lightTheme: { name: 'light' }, NButton: button, NFlex: stub('flex'), useDialog: () => ({}),
      useMessage: () => Object.fromEntries(['warning', 'error', 'success'].map(kind => [kind, msg => messages.push([kind, msg])])),
    },
    '../../wailsjs/go/service/Service': {
      GetTopics: getTopics,
      GetGroups: getGroups,
      GetTopicOffsets(topics, group) {
        const reply = Promise.withResolvers();
        polls.push({ topics: [...topics], group, ...reply });
        return reply.promise;
      },
      CheckAndSendAlert(data, config) {
        const reply = Promise.withResolvers();
        alerts.push({ data, config: { ...config }, ...reply });
        return reply.promise;
      },
    },
    '../../wailsjs/go/config/AppConfig': { GetConfig: async () => ({ theme: 'dark' }) },
    '../utils/eventBus': { __esModule: true, default: emitter },
    '../utils/common': { renderIcon() {} },
    'vue-i18n': { useI18n: () => ({ t: key => key }) },
  };
  const Monitor = load(name => {
    if (name.startsWith('echarts/') || name === '@vicons/material') return modules[name] ?? {};
    assert.ok(Object.hasOwn(modules, name), `Unexpected component import: ${name}`);
    return modules[name];
  }, { exports: {} }, window, localStorage, (run, delay) => {
    const id = Symbol();
    timers.set(id, { run, delay });
    return id;
  }, id => timers.delete(id), { log() {}, error() {} });

  const root = node('root');
  const visible = ref(true);
  const OtherTab = { render: () => h('div', 'other tab') };
  const app = createApp({ render: () => h(KeepAlive, null, () => visible.value ? h(Monitor) : h(OtherTab)) });
  for (const tag of ['n-select', 'n-input-number', 'n-input', 'n-switch', 'n-form', 'n-form-item']) {
    app.component(tag, stub(tag));
  }
  app.component('n-modal', stub('n-modal', ({ show }) => show));
  app.mount(root);
  let mounted = true;
  function unmount() {
    if (!mounted) return;
    mounted = false;
    app.unmount();
  }
  t.after(() => {
    unmount();
    for (const chart of charts) if (!chart.isDisposed()) chart.dispose();
  });
  await flush();

  const find = predicate => {
    const match = walk(root).find(predicate);
    assert.ok(match, 'Control not found');
    return match;
  };
  const select = name => find(el => el.tag === 'n-select' && el.props.placeholder === selectLabel[name]);
  const update = (el, value) => [el.props['onUpdate:value']].flat().forEach(fn => fn(value));
  const click = label => find(el => el.tag === 'button' && text(el) === label).props.onClick?.();
  const webhookInput = () => find(el => el.props.placeholder === 'inspection.webhookUrlPlaceholder');
  return {
    emitter, polls, alerts, messages, charts, timers, listeners, unmount,
    selectTopics: (...topics) => update(select('topics'), topics),
    selectGroup: group => update(select('group'), group),
    choices: name => select(name).props.options.map(({ value }) => value),
    setIntervalValue: value => update(find(el => el.tag === 'n-input-number' && !el.props.placeholder), value),
    async openAlert() {
      click('inspection.alertConfig');
      await nextTick();
    },
    setWebhook: value => update(webhookInput(), value),
    draftWebhook: () => webhookInput().props.value,
    savedWebhook: () => JSON.parse(storage.get(alertKey)).webhook_url,
    saveAlert: () => click('common.save'),
    cancelAlert: () => click('common.cancel'),
    alertOpen: () => walk(root).some(el => el.tag === 'n-modal' && el.props.show),
    press: action => click(`inspection.${action}Inspection`),
    tick: () => [...timers.values()].forEach(({ run }) => run()),
    lag: () => charts[0].getOption().series.filter(Boolean).map(({ name, data }) => ({ name, data })),
    hide: () => { visible.value = false; return nextTick(); },
  };
}

async function start(page, topics = ['orders']) {
  page.selectTopics(...topics);
  page.selectGroup('g');
  await nextTick();
  page.press('start');
  await nextTick();
}

test('an old cluster reply cannot update a new run with the same topic and group', async t => {
  const page = await mount(t);
  await start(page);
  const old = page.polls[0];
  page.emitter.emit('selectNode');
  await flush();
  await start(page);

  old.resolve(offsets('orders', 80));
  await flush();
  assert.deepEqual(page.lag(), []);
  assert.equal(page.alerts.length, 0);
  page.tick();
  assert.equal(page.polls.length, 2, 'the stale completion must not release the new poll');

  page.polls[1].resolve(offsets('orders', 20));
  await flush();
  assert.deepEqual(page.lag(), [{ name: 'orders', data: [20] }]);
  assert.equal(page.alerts.length, 1);
  assert.equal(page.alerts[0].data.consumer_group, 'g');
  assert.deepEqual(page.alerts[0].data.topic_lags, [{ topic_name: 'orders', lag: 20 }]);
});

for (const selection of ['topics', 'group']) {
  test(`changing ${selection} discards the pending sample without stopping inspection`, async t => {
    const page = await mount(t);
    await start(page);
    page.polls[0].resolve(offsets('orders', 1));
    await flush();
    assert.deepEqual(page.lag(), [{ name: 'orders', data: [1] }]);
    page.tick();
    if (selection === 'topics') page.selectTopics('payments');
    else page.selectGroup('other');
    page.polls[1].resolve(offsets('orders', 80));
    await flush();
    assert.deepEqual(page.lag(), []);
    assert.equal(page.alerts.length, 0);

    page.tick();
    const next = page.polls[2];
    const topic = selection === 'topics' ? 'payments' : 'orders';
    assert.deepEqual(next.topics, [topic]);
    assert.equal(next.group, selection === 'group' ? 'other' : 'g');
    next.resolve(offsets(topic, 2));
    await flush();
    assert.deepEqual(page.lag(), [{ name: topic, data: [2] }]);
  });
}

test('Stop is clickable during a poll and ignores a late rejection', async t => {
  const page = await mount(t);
  await start(page);
  page.press('stop');
  assert.equal(page.timers.size, 0);
  page.polls[0].reject(new Error('old poll failed'));
  await flush();
  assert.deepEqual(page.messages, []);
  assert.deepEqual(page.lag(), []);
  await start(page);
  assert.equal(page.polls.length, 2);
});

test('rescheduling and timer ticks do not reenter a pending poll or alert', async t => {
  const page = await mount(t);
  page.setIntervalValue(1);
  assert.equal(page.timers.size, 0, 'editing the interval must not start polling');
  await start(page);
  page.setIntervalValue(2);
  assert.deepEqual([...page.timers.values()].map(({ delay }) => delay), [120000]);
  page.tick();
  page.tick();
  assert.equal(page.polls.length, 1);

  page.polls[0].resolve(offsets('orders', 20));
  await flush();
  assert.equal(page.alerts.length, 1);
  page.tick();
  assert.equal(page.polls.length, 1);
  page.alerts[0].resolve({ err: '' });
  await flush();
  page.tick();
  assert.equal(page.polls.length, 2);
});

test('clearing the interval and entering a new value does not schedule a zero-delay loop', async t => {
  const page = await mount(t);
  await start(page);
  page.setIntervalValue(null);
  assert.equal(page.timers.size, 0);
  page.setIntervalValue(1);
  assert.deepEqual([...page.timers.values()].map(({ delay }) => delay), [60000]);
});

test('an unsaved webhook edit never changes the live destination and cancellation discards it', async t => {
  const page = await mount(t);
  await start(page);
  page.polls[0].resolve(offsets('orders', 1));
  await flush();

  await page.openAlert();
  page.setWebhook('https://draft.invalid');
  page.tick();
  page.polls[1].resolve(offsets('orders', 20));
  await flush();
  assert.equal(page.alerts[0].config.webhook_url, 'https://old.invalid');
  assert.equal(page.savedWebhook(), 'https://old.invalid');
  page.alerts[0].resolve({ err: '' });
  await flush();

  page.cancelAlert();
  await nextTick();
  assert.equal(page.alertOpen(), false);
  await page.openAlert();
  assert.equal(page.draftWebhook(), 'https://old.invalid');
});

test('saving the webhook activates it for new samples but cannot reroute a pending sample', async t => {
  const page = await mount(t);
  await start(page);
  await page.openAlert();
  page.setWebhook('https://new.invalid');
  page.saveAlert();
  await nextTick();
  assert.equal(page.savedWebhook(), 'https://new.invalid');
  assert.equal(page.alertOpen(), false);

  page.polls[0].resolve(offsets('orders', 20));
  await flush();
  assert.deepEqual(page.lag(), [{ name: 'orders', data: [20] }]);
  assert.equal(page.alerts.length, 0);
  page.tick();
  page.polls[1].resolve(offsets('orders', 30));
  await flush();
  assert.equal(page.alerts[0].config.webhook_url, 'https://new.invalid');
  page.alerts[0].resolve({ err: '' });
  await flush();
});

test('a failed webhook save keeps the draft open and continues using the previous settings', async t => {
  const page = await mount(t, { persist: () => { throw new Error('storage unavailable'); } });
  await page.openAlert();
  page.setWebhook('https://draft.invalid');
  page.saveAlert();
  await nextTick();
  assert.equal(page.alertOpen(), true);
  assert.equal(page.draftWebhook(), 'https://draft.invalid');
  assert.equal(page.savedWebhook(), 'https://old.invalid');
  assert.deepEqual(page.messages, [['error', 'message.saveErr']]);

  await start(page);
  page.polls[0].resolve(offsets('orders', 20));
  await flush();
  assert.equal(page.alerts[0].config.webhook_url, 'https://old.invalid');
  page.alerts[0].resolve({ err: '' });
  await flush();
});

test('an empty retained partition with no commit does not trigger a lag alert', async t => {
  const page = await mount(t);
  await start(page);
  page.polls[0].resolve({ err: '', result: {
    start_map: { orders: { 0: { At: 1000 } } },
    end_map: { orders: { 0: { At: 1000 } } },
    commit_map: {},
  } });
  await flush();
  assert.deepEqual(page.lag(), [{ name: 'orders', data: [0] }]);
  assert.equal(page.alerts.length, 0);
});

test('lag is bounded per partition by retained offsets and matches the webhook totals', async t => {
  const page = await mount(t);
  await start(page, ['orders', 'payments']);
  page.polls[0].resolve({ err: '', result: {
    start_map: { orders: { 0: { At: 100 }, 1: { At: 200 }, 2: { At: 300 } }, payments: { 0: { At: 600 } } },
    end_map: { orders: { 0: { At: 105 }, 1: { At: 208 }, 2: { At: 305 } }, payments: { 0: { At: 610 } } },
    commit_map: { orders: { 0: { At: -1 }, 1: { At: 190 }, 2: { At: 310 } }, payments: { 0: { At: 603 } } },
  } });
  await flush();
  assert.deepEqual(page.lag(), [{ name: 'orders', data: [13] }, { name: 'payments', data: [7] }]);
  assert.equal(page.alerts.length, 1);
  assert.equal(page.alerts[0].data.total_lag, 20);
  assert.deepEqual(page.alerts[0].data.topic_lags, [{ topic_name: 'orders', lag: 13 }, { topic_name: 'payments', lag: 7 }]);
  page.alerts[0].resolve({ err: '' });
  await flush();
});

test('a webhook already in flight cannot show a stale success message after switching clusters', async t => {
  const page = await mount(t);
  await start(page);
  page.polls[0].resolve(offsets('orders', 20));
  await flush();
  page.emitter.emit('selectNode');
  page.alerts[0].resolve({ err: '' });
  await flush();
  assert.deepEqual(page.messages, []);
});

test('the old cluster topic and group lists cannot replace the current choices', async t => {
  const oldTopics = Promise.withResolvers(), oldGroups = Promise.withResolvers();
  const currentTopics = Promise.withResolvers(), currentGroups = Promise.withResolvers();
  const topics = [topicList('orders'), oldTopics.promise, currentTopics.promise];
  const groups = [groupList('g'), oldGroups.promise, currentGroups.promise];
  const page = await mount(t, { getTopics: () => topics.shift(), getGroups: () => groups.shift() });
  page.emitter.emit('refreshTopic');
  page.emitter.emit('selectNode');
  currentTopics.resolve(topicList('current-topic'));
  currentGroups.resolve(groupList('current-group'));
  await flush();
  oldTopics.resolve(topicList('old-topic'));
  oldGroups.resolve(groupList('old-group'));
  await flush();
  assert.deepEqual(page.choices('topics'), ['current-topic']);
  assert.deepEqual(page.choices('group'), ['current-group']);
});

test('KeepAlive continues sampling off-tab but a real unmount stops and invalidates it', async t => {
  const page = await mount(t);
  await start(page);
  await page.hide();
  page.polls[0].resolve(offsets('orders', 1));
  await flush();
  assert.deepEqual(page.lag(), [{ name: 'orders', data: [1] }]);
  page.tick();
  assert.equal(page.polls.length, 2);
  page.unmount();
  assert.equal(page.timers.size, 0);
  assert.equal(page.listeners.size, 0);
  assert.ok(page.charts.every(chart => chart.isDisposed()));
  page.polls[1].resolve(offsets('orders', 20));
  await flush();
  assert.equal(page.alerts.length, 0);
  assert.deepEqual(page.messages, []);
});
