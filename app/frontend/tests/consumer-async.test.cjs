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
const load = new Function('require', 'module', 'localStorage', 'requestAnimationFrame', 'document', 'crypto', 'RegExp',
  `${code}\nreturn module.exports.default;`);
const results = (...rows) => ({ err: '', results: rows });
const state = (...streams) => ({ err: '', result: { streams } });
const row = Value => ({ Key: 'key', Value, Headers: '' });

async function mount(t, overrides = {}) {
  const emitter = mitt();
  const events = mitt();
  const switching = vue.ref(false);
  const storage = new Map([['kafkaKing:consumer:topic:A', 'topic-a'], ['kafkaKing:consumer:topic:B', 'topic-b']]);
  const localStorage = { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) };
  let name = 'A';
  let lastID = 0;
  const calls = { consume: [], replay: [], start: [], stop: [], messages: [], downloads: [] };
  const modules = {
    vue,
    '../utils/eventBus': { __esModule: true, default: emitter, connectionSwitching: switching, getConnectName: () => name },
    '../utils/common': {
      createCsvContent: rows => rows.map(r => r.Value).join('\n'),
      download_file: (...args) => calls.downloads.push(args),
    },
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
  }, { exports: {} }, localStorage, cb => cb(), { querySelector: () => null }, { randomUUID: () => 'stream-' + ++lastID }, overrides.RegExp ?? RegExp);
  // Mount the real script with lifecycle hooks; only the platform UI and bindings are stubbed.
  const renderer = vue.createRenderer({ createComment() { return {}; }, insert() {}, remove() {} });
  let vm;
  const app = renderer.createApp({ setup(_, ctx) { vm = component.setup({}, ctx); return () => null; } });
  app.mount({});
  t.after(() => app.unmount());
  await flush();
  return { vm, calls, events, switching, selectNode(next) { name = next; emitter.emit('selectNode', { name }); } };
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

test('replay sends original bytes in capture order unless displayed text is selected', async t => {
  const original = { ...row('displayed text'), Offset: 7, ReplayBytes: { Key: null, Value: 'AP8=' } };
  const { vm, calls } = await mount(t, { consume: () => Promise.resolve(results(original, row('later'))) });
  await vm.consume();
  assert.deepEqual(vm.filter_messages.value.map(r => r.Value), ['later', 'displayed text']);
  vm.openReplay();
  await vm.doReplay();
  assert.deepEqual(calls.replay[0], ['topic-a', [
    { ...row('displayed text'), ReplayBytes: original.ReplayBytes }, row('later'),
  ]]);

  vm.openReplay();
  vm.replayAsText.value = true;
  await vm.doReplay();
  assert.deepEqual(calls.replay[1], ['topic-a', [row('displayed text'), row('later')]]);
  vm.openReplay();
  assert.equal(vm.replayAsText.value, false);

  vm.downloadAllDataJson();
  const [json, filename] = calls.downloads[0];
  assert.equal(filename, 'messages.json');
  assert.deepEqual(JSON.parse(json).map(r => r.Value), ['later', 'displayed text']);
  assert.ok(JSON.parse(json).every(r => !Object.hasOwn(r, 'ReplayBytes')));
});

test('invalid regex hides cached messages and blocks CSV, JSON and new replay until corrected', async t => {
  const byKey = { ...row('match by key'), Key: '[key' };
  const { vm, calls, events } = await mount(t, {
    consume: () => Promise.resolve(results(row('[value'), row('unmatched'), byKey)),
  });
  await vm.consume();
  const values = () => vm.filter_messages.value.map(r => r.Value);
  vm.searchText.value = '[';
  assert.deepEqual(values(), ['match by key', '[value']);

  vm.filterRegex.value = true;
  vm.openReplay();
  vm.downloadAllDataJson();
  await vm.downloadAllDataCsv();
  assert.equal(vm.invalidRegex.value, true);
  assert.deepEqual(values(), []);
  assert.deepEqual(calls.downloads, []);
  assert.equal(vm.showReplay.value, false);
  assert.deepEqual(vm.replayRows.value, []);

  await vm.startStream();
  events.emit('consumer-msg', { id: calls.start[0][0], rows: [row('[live'), row('other live')] });
  assert.deepEqual(values(), []);

  vm.searchText.value = '^\\[';
  const matching = ['[live', 'match by key', '[value'];
  assert.equal(vm.invalidRegex.value, false);
  assert.deepEqual(values(), matching);
  await vm.downloadAllDataCsv();
  vm.downloadAllDataJson();
  const [csv, json] = calls.downloads;
  assert.deepEqual(csv.slice(0, 2), [matching.join('\n'), 'messages.csv']);
  assert.equal(json[1], 'messages.json');
  assert.deepEqual(JSON.parse(json[0]).map(r => r.Value), matching);

  vm.searchText.value = '[';
  assert.equal(vm.invalidRegex.value, true);
  vm.filterRegex.value = false;
  assert.equal(vm.invalidRegex.value, false);
  assert.deepEqual(values(), matching);

  vm.filterRegex.value = true;
  vm.searchText.value = '';
  assert.equal(vm.invalidRegex.value, false);
  assert.deepEqual(values(), ['other live', '[live', 'match by key', 'unmatched', '[value']);
});

test('an invalid filter blocks an open replay confirmation without changing its byte-preserving snapshot', async t => {
  const first = { ...row('keep one'), Key: '', ReplayBytes: { Key: null, Value: 'AP8=' } };
  const second = row('keep two');
  const { vm, calls, events } = await mount(t, {
    consume: () => Promise.resolve(results(first, row('other'), second)),
  });
  vm.filterRegex.value = true;
  vm.searchText.value = '^keep';
  await vm.consume();
  vm.openReplay();
  assert.equal(vm.showReplay.value, true);
  const snapshot = vm.replayRows.value;

  vm.searchText.value = '(';
  await vm.doReplay();
  assert.deepEqual(calls.replay, []);
  assert.equal(vm.showReplay.value, true);

  await vm.startStream();
  events.emit('consumer-msg', { id: calls.start[0][0], rows: [row('keep live')] });
  vm.searchText.value = '^other$';
  assert.deepEqual(vm.filter_messages.value.map(r => r.Value), ['other']);
  assert.equal(vm.replayRows.value, snapshot);
  await vm.doReplay();
  assert.deepEqual(calls.replay, [['topic-a', [first, second]]]);
});

test('an in-flight cluster switch blocks opening and submitting a replay from the previous cluster', async t => {
  const { vm, calls, selectNode, switching } = await mount(t);
  await vm.consume();
  vm.openReplay();
  assert.equal(vm.showReplay.value, true);
  switching.value = true;
  await vm.doReplay();
  assert.deepEqual(calls.replay, []);

  vm.showReplay.value = false;
  await flush();
  vm.openReplay();
  assert.equal(vm.showReplay.value, false);

  selectNode('B');
  await flush();
  switching.value = false;
  await vm.doReplay();
  assert.deepEqual(calls.replay, []);
  await vm.consume();
  vm.openReplay();
  await vm.doReplay();
  assert.deepEqual(calls.replay, [['topic-b', [row('B')]]]);
});

test('stream batches reuse a regex and only test new rows, including when old rows are evicted', async t => {
  const compiled = [];
  const tested = [];
  const { vm, calls, events } = await mount(t, {
    consume: () => Promise.resolve(results(row('keep one'), row('keep two'))),
    RegExp: function (pattern) {
      compiled.push(pattern);
      const regex = new RegExp(pattern);
      return { test(value) { tested.push(value); return regex.test(value); } };
    },
  });
  vm.maxStreamMessages.value = 2;
  vm.filterRegex.value = true;
  vm.searchText.value = '^keep';
  await vm.consume();
  assert.deepEqual(vm.filter_messages.value.map(r => r.Value), ['keep two', 'keep one']);

  await vm.startStream();
  events.emit('consumer-msg', { id: calls.start[0][0], rows: [row('unrelated')] });
  assert.deepEqual(vm.filter_messages.value.map(r => r.Value), ['keep two']);
  vm.downloadAllDataJson();
  vm.openReplay();
  assert.deepEqual(compiled, ['^keep']);
  assert.deepEqual(tested, ['keep one', 'keep two', 'unrelated', 'key']);
});
