const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const { transformSync } = require('esbuild');
const { compileScript, parse } = require('vue/compiler-sfc');
const vue = require('vue');
const mitt = require('mitt');

const filename = join(__dirname, '../src/components/Consumer.vue');
const { descriptor, errors } = parse(readFileSync(filename, 'utf8'), { filename });
assert.deepEqual(errors, []);
const script = compileScript(descriptor, { id: 'consumer-test' });
const { code } = transformSync(script.content, { format: 'cjs' });
const load = new Function('require', 'module', 'localStorage', 'requestAnimationFrame', 'document', 'crypto',
  `${code}\nreturn module.exports.default;`);
const results = (...rows) => ({ err: '', results: rows });
const state = (...streams) => ({ err: '', result: { streams } });
const row = Value => ({ Key: 'key', Value, Headers: '' });

async function mount(t, overrides = {}) {
  const emitter = mitt();
  const events = mitt();
  const storage = new Map([['kafkaKing:consumer:topic:A', 'topic-a'], ['kafkaKing:consumer:topic:B', 'topic-b']]);
  const localStorage = { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) };
  let name = 'A';
  let lastID = 0;
  const calls = { consume: [], replay: [], start: [], stop: [], messages: [] };
  const modules = {
    vue,
    '../utils/eventBus': { __esModule: true, default: emitter, getConnectName: () => name },
    '../utils/common': {},
    '@vicons/material': {},
    'naive-ui': { useMessage: () => Object.fromEntries(['info', 'success', 'warning', 'error'].map(level => [level,
      msg => calls.messages.push([level, msg])])) },
    'vue-i18n': { useI18n: () => ({ t: key => key }) },
    '../../wailsjs/runtime': { EventsOn: (event, listener) => {
      events.on(event, listener);
      return () => events.off(event, listener);
    } },
    '../../wailsjs/go/service/Service': {
      GetTopics: () => overrides.topics?.(name) ?? Promise.resolve(results({ topic: 'topic-' + name.toLowerCase() })),
      GetGroups: () => overrides.groups?.(name) ?? Promise.resolve(results({ Group: 'group-' + name.toLowerCase() })),
      GetStreamState: () => overrides.state?.() ?? Promise.resolve(state()),
      Consumer: (...args) => {
        calls.consume.push(args);
        return overrides.consume?.(name) ?? Promise.resolve(results(row(name)));
      },
      StartStreamConsumer: (...args) => {
        calls.start.push(args);
        return overrides.start?.(name) ?? Promise.resolve({ err: '' });
      },
      StopStreamConsumer: async id => { calls.stop.push(id); return { err: '' }; },
      ReproduceMessages: async (topic, rows) => { calls.replay.push([topic, rows]); return { err: '' }; },
    },
  };
  const component = load(path => {
    if (!(path in modules)) throw new Error(`Unexpected import ${path}`);
    return modules[path];
  }, { exports: {} }, localStorage, cb => cb(), { querySelector: () => null }, { randomUUID: () => 'stream-' + ++lastID });
  // Mount the real script with lifecycle hooks; only the platform UI and bindings are stubbed.
  const renderer = vue.createRenderer({ createComment() { return {}; }, insert() {}, remove() {} });
  let vm;
  const app = renderer.createApp({ setup(_, ctx) { vm = component.setup({}, ctx); return () => null; } });
  app.mount({});
  t.after(() => app.unmount());
  await flush();
  return { vm, calls, events, selectNode(next) { name = next; emitter.emit('selectNode', { name }); } };
}

test('late topic, group and stream state responses cannot restore the prior cluster', async t => {
  const oldTopics = Promise.withResolvers();
  const oldGroups = Promise.withResolvers();
  const oldState = Promise.withResolvers();
  const { vm, selectNode, calls } = await mount(t, {
    topics: name => name === 'A' ? oldTopics.promise : undefined,
    groups: name => name === 'A' ? oldGroups.promise : undefined,
    state: () => oldState.promise,
  });
  selectNode('B');
  await flush();
  oldTopics.resolve(results({ topic: 'topic-a' }));
  oldGroups.resolve(results({ Group: 'group-a' }));
  oldState.resolve(state({ id: 'old', running: true }));
  await flush();
  assert.deepEqual(vm.topic_data.value.map(o => o.value), ['topic-b']);
  assert.deepEqual(vm.group_data.value.map(o => o.value), ['', 'group-b']);
  assert.equal(vm.select.value.selectedTopic, 'topic-b');
  assert.deepEqual(vm.activeStreams.value, []);
  assert.deepEqual(calls.stop, []);
});

test('an old one-shot result cannot overwrite messages or finish the current loading state', async t => {
  const old = Promise.withResolvers();
  const current = Promise.withResolvers();
  const { vm, selectNode, calls } = await mount(t, { consume: name => name === 'A' ? old.promise : current.promise });
  const waitOld = vm.consume();
  selectNode('B');
  await flush();
  vm.select.value.startOffset = 0;
  const waitCurrent = vm.consume();
  old.resolve(results(row('old')));
  await waitOld;
  assert.deepEqual(vm.filter_messages.value, []);
  assert.equal(vm.loading.value, true);
  current.resolve(results(row('new')));
  await waitCurrent;
  assert.deepEqual(vm.filter_messages.value.map(r => r.Value), ['new']);
  assert.deepEqual(calls.consume.map(args => args[9]), [-1, 0]);
  assert.equal(vm.loading.value, false);
});

test('a late stream start/events cannot restore old streams or append old records after reconnect', async t => {
  const old = Promise.withResolvers();
  const { vm, selectNode, calls, events } = await mount(t, { start: name => name === 'A' ? old.promise : undefined });
  const waitOld = vm.startStream();
  const [oldID] = calls.start[0];
  events.emit('consumer-msg', { id: oldID, rows: [row('in A')] });
  assert.equal(vm.filter_messages.value[0].Value, 'in A');
  selectNode('B');
  await flush();
  vm.select.value.startOffset = 0;
  await vm.startStream();
  const [currentID] = calls.start[1];
  events.emit('consumer-msg', { id: oldID, rows: [row('late')] });
  events.emit('consumer-end', { id: oldID });
  old.resolve({ err: '' });
  await waitOld;
  assert.deepEqual(vm.activeStreams.value.map(s => s.id), [currentID]);
  assert.deepEqual(vm.filter_messages.value, []);
  assert.deepEqual(calls.stop, [oldID]);
  assert.equal(calls.start[1][10], 0);
  await vm.stopAllStreams();
  assert.equal(vm.streamStopping.value, false);
  assert.deepEqual(calls.stop, [oldID, currentID]);
});

test('replay confirms a fixed set of rows and is invalidated on cluster change', async t => {
  const { vm, selectNode, events, calls } = await mount(t);
  await vm.consume();
  vm.openReplay();
  await vm.startStream();
  events.emit('consumer-msg', { id: calls.start[0][0], rows: [row('arrived during confirmation')] });
  assert.equal(vm.filter_messages.value.length, 2);
  await vm.doReplay();
  assert.equal(calls.replay[0][0], 'topic-a');
  assert.deepEqual(calls.replay[0][1].map(r => r.Value), ['A']);
  vm.openReplay();
  selectNode('B');
  await flush();
  await vm.doReplay();
  assert.equal(vm.showReplay.value, false);
  assert.equal(calls.replay.length, 1);
});

test('direct consumption is available while loading groups and never requests an offset commit', async t => {
  const groups = Promise.withResolvers();
  const { vm, calls } = await mount(t, { groups: () => groups.promise });
  assert.equal(vm.select.value.selectedTopic, 'topic-a');
  vm.select.value.selectedGroup = 'g';
  vm.select.value.isCommit = true;
  await vm.consume();
  assert.equal(calls.consume[0][1], 'g');
  assert.equal(calls.consume[0][6], true);
  vm.select.value.selectedGroup = '';
  assert.equal(vm.select.value.isCommit, false);
  await vm.consume();
  await vm.startStream();
  assert.equal(calls.consume[1][1], '');
  assert.equal(calls.consume[1][6], false);
  assert.equal(calls.start[0][2], '');
  assert.equal(calls.start[0][7], false);
  groups.resolve({ err: 'Group listing not permitted' });
  await flush();
  assert.equal(vm.select.value.selectedTopic, 'topic-a');
});
