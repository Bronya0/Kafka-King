const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const test = require('node:test')
const { setImmediate: flush } = require('node:timers/promises')
const { compileScript, parse } = require('@vue/compiler-sfc')
const { computed, ref, shallowRef, watch } = require('vue')
const mitt = require('mitt')

function setupSfc(path, expose, mocks) {
  const { descriptor } = parse(readFileSync(join(__dirname, '../src', path), 'utf8'))
  const { scriptSetupAst } = compileScript(descriptor, { id: path })
  let setup = descriptor.scriptSetup.content
  // Use real Vue state and replace the Wails bridge, lifecycle and unused UI imports.
  const imports = {}
  for (const node of scriptSetupAst.slice().reverse()) {
    if (node.type !== 'ImportDeclaration') continue
    for (const { local } of node.specifiers) imports[local.name] = undefined
    setup = setup.slice(0, node.start) + setup.slice(node.end)
  }
  const cleanups = []
  let mount
  const bindings = {
    ...imports, computed, ref, shallowRef,
    watch: (...args) => cleanups.push(watch(...args)),
    onMounted: callback => { mount = callback },
    onActivated: () => {},
    onUnmounted: callback => cleanups.push(callback),
    renderIcon: () => {},
    ...mocks,
  }
  const view = new Function(...Object.keys(bindings), `${setup}\nreturn {${expose}}`)(...Object.values(bindings))
  return { ...view, mount, unmount: () => cleanups.forEach(stop => stop()) }
}

function deferred() {
  let resolve, reject
  const promise = new Promise((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function appView(bridge = {}) {
  const locale = ref('en-US')
  const emitter = mitt()
  const provided = new Map()
  const warnings = []
  const wholeConfigWrites = []
  const view = setupSfc('App.vue', 'activeItem, naive_language', {
    emitter,
    useI18n: () => ({ locale, t: key => key }),
    provide: (key, value) => provided.set(key, value),
    GetConfig: async () => ({ language: '', theme: 'dark' }),
    SaveConfig: async config => { wholeConfigWrites.push(config); return '' },
    EnsureLanguage: async language => language,
    getLocalLanguage: () => 'ja-JP',
    lightTheme: { name: 'light' }, darkTheme: { name: 'dark' },
    jaJP: 'Naive ja-JP', enUS: 'Naive en-US', zhCN: 'Naive zh-CN',
    console: { warn: (...args) => warnings.push(args.join(' ')), info: () => {} },
    ...bridge,
  })
  return { ...view, emitter, locale, warnings, wholeConfigWrites, provided }
}

function srView(bridge = {}) {
  const errors = [], successes = [], newWrites = [], wholeConfigWrites = []
  let status = { connected: false, url: '' }
  const view = setupSfc('components/Sr.vue', 'srForm, srUrl, connected, connecting, connectSR, subjects, columns, nextCompatibility, showCompatibility, saveCompatibility', {
    useI18n: () => ({ t: key => key }),
    useMessage: () => ({ error: text => errors.push(text), success: text => successes.push(text) }),
    inject: (_key, fallback) => fallback,
    GetConfig: async () => ({}),
    SetSchemaRegistry: async url => { status = { connected: true, url }; return { err: '' } },
    GetSRStatus: async () => ({ err: '', result: status }),
    GetSRSubjects: async () => ({ err: '', results: [] }),
    SaveSchemaRegistry: async settings => { newWrites.push(settings); return '' },
    SaveConfig: async config => { wholeConfigWrites.push(config); return '' },
    ...bridge,
  })
  return { ...view, errors, successes, newWrites, wholeConfigWrites }
}

const filledForm = { url: 'https://one.invalid', user: 'u', pass: 'test', skip_tls: 'true' }

test('startup initializes only a missing language and respects a newer saved language', async () => {
  const defaults = []
  const app = appView({ EnsureLanguage: async language => { defaults.push(language); return 'en-US' } })
  await app.mount()
  assert.deepEqual(app.wholeConfigWrites, [])
  assert.deepEqual(defaults, ['ja-JP'])
  assert.equal(app.locale.value, 'en-US')
  assert.equal(app.naive_language.value, 'Naive en-US')
})

test('failed default-language persistence keeps the local language and working navigation', async () => {
  const denied = async () => { throw 'read config: invalid YAML' }
  const app = appView({ EnsureLanguage: denied, SaveConfig: denied })
  await app.mount()
  assert.equal(app.locale.value, 'ja-JP')
  assert.match(app.warnings.join(' '), /invalid YAML/)
  app.emitter.emit('menu_select', 'settings')
  assert.equal(app.activeItem.value.key, 'settings')
})

test('late startup-language result does not override a live language selection', async () => {
  const pending = deferred()
  const app = appView({ EnsureLanguage: () => pending.promise, SaveConfig: () => pending.promise })
  const mount = app.mount()
  await flush()
  app.emitter.emit('language_change', 'zh-CN')
  pending.resolve('en-US')
  await mount
  assert.equal(app.locale.value, 'zh-CN')
  assert.equal(app.naive_language.value, 'Naive zh-CN')
})

test('Schema Registry stores only the submitted connection, not edits made while connecting', async () => {
  const pending = deferred()
  const calls = []
  const sr = srView({
    SetSchemaRegistry: (...args) => { calls.push(args); return pending.promise },
  })
  await sr.mount()
  Object.assign(sr.srForm.value, filledForm)
  const connect = sr.connectSR()
  sr.srForm.value.url = 'https://not-submitted.invalid'
  sr.srForm.value.pass = 'new draft password'
  pending.resolve({ err: '' })
  await connect
  assert.deepEqual(calls, [[filledForm.url, filledForm.user, filledForm.pass, true]])
  assert.deepEqual(sr.wholeConfigWrites, [])
  assert.deepEqual(sr.newWrites, [filledForm])
  assert.equal(sr.srForm.value.url, 'https://not-submitted.invalid')
})

for (const [label, save] of [
  ['returned', async () => 'disk write failed'],
  ['rejected by Wails', async () => { throw 'disk write failed' }],
]) {
  test(`Schema Registry reports save failure ${label} without hiding the live connection`, async () => {
    const sr = srView({ SaveSchemaRegistry: save, SaveConfig: save })
    await sr.mount()
    Object.assign(sr.srForm.value, filledForm)
    await sr.connectSR()
    assert.equal(sr.connected.value, true)
    assert.equal(sr.srUrl.value, filledForm.url)
    assert.equal(sr.connecting.value, false)
    assert.deepEqual(sr.successes, [])
    assert.match(sr.errors[0], /message\.saveErr.*disk write failed/)
  })
}

test('opening the Registry view shares startup restoration and cannot race it with a second connection', async () => {
  const pending = deferred()
  const GetConfig = async () => ({ language: 'en-US', schema_registry: filledForm })
  const urls = []
  let liveUrl = ''
  const SetSchemaRegistry = async url => {
    urls.push(url)
    if (url === filledForm.url) await pending.promise
    liveUrl = url
    return { err: '' }
  }
  const app = appView({ GetConfig, SetSchemaRegistry })
  const appMount = app.mount()
  const sr = srView({
    GetConfig, SetSchemaRegistry,
    inject: (key, fallback) => app.provided.get(key) ?? fallback,
    GetSRStatus: async () => ({ err: '', result: { connected: Boolean(liveUrl), url: liveUrl } }),
  })
  const srMount = sr.mount()
  await flush()
  sr.srForm.value.url = 'https://new.invalid'
  const duringRestore = sr.connectSR()
  pending.resolve()
  await Promise.all([appMount, srMount, duringRestore])
  assert.deepEqual(urls, [filledForm.url])
  assert.equal(sr.srUrl.value, filledForm.url)
  sr.srForm.value.url = 'https://new.invalid'
  await sr.connectSR()
  assert.deepEqual(urls, [filledForm.url, 'https://new.invalid'])
  assert.equal(sr.srUrl.value, 'https://new.invalid')
})

test('a late version response cannot replace the selected cluster name in the localized header', async () => {
  const version = deferred()
  const locale = ref('en-US')
  const emitter = mitt()
  const header = setupSfc('components/Header.vue', 'subtitle', {
    emitter,
    useNotification: () => ({}),
    useI18n: () => ({ locale, t: key => `${locale.value}:${key}` }),
    GetAppName: async () => 'Kafka-King',
    GetVersion: () => version.promise,
    CheckUpdate: async () => ({ tag_name: 'v1' }),
  })
  const mount = header.mount()
  emitter.emit('selectNode', { name: 'My cluster' })
  locale.value = 'ja-JP'
  await flush()
  version.resolve('v1')
  await mount
  assert.match(header.subtitle.value, /^ja-JP:header\.c_node.*My cluster/)
  header.unmount()
})


test('a rejected config load does not try to initialize on disk or disable navigation', async () => {
  let saves = 0
  const app = appView({
    GetConfig: async () => { throw 'Wails unavailable' },
    EnsureLanguage: async language => { saves++; return language },
  })
  await app.mount()
  assert.equal(saves, 0)
  assert.equal(app.locale.value, 'ja-JP')
  assert.match(app.warnings.join(' '), /Wails unavailable/)
  app.emitter.emit('menu_select', 'settings')
  assert.equal(app.activeItem.value.key, 'settings')
})

test('Registry compatibility only writes an explicitly selected level, not the inherited level on opening', async t => {
  const writes = []
  const view = srView({
    h: (_type, props) => props,
    GetSRStatus: async () => ({ err: '', result: { connected: true, url: 'https://one.invalid' } }),
    GetSRSubjects: async () => ({ err: '', results: [{ subject: 'sample', compatibility: 'BACKWARD' }] }),
    SetSRCompatibility: async (...args) => { writes.push(args); return { err: '' } },
  })
  t.after(view.unmount)
  await view.mount()
  const open = view.columns.find(col => col.key === 'setCompat').render(view.subjects.value[0]).onClick
  open()
  assert.equal(view.showCompatibility.value, true)
  assert.equal(view.nextCompatibility.value, null)
  assert.equal(await view.saveCompatibility(), false)
  assert.deepEqual(writes, [])
  view.nextCompatibility.value = 'FULL_TRANSITIVE'
  assert.equal(await view.saveCompatibility(), true)
  assert.deepEqual(writes, [['sample', 'FULL_TRANSITIVE']])
})

test('quota removal sends all original entity components and rejects a confirmation from an old connection', async t => {
  const writes = []
  const entity = { user: 'alice,channel=x', 'client-id': null }
  const view = setupSfc('components/Nodes.vue', 'quota_columns, quota_data, getQuotas, selectNode', {
    emitter: mitt(),
    h: (_type, props) => props,
    useI18n: () => ({ t: key => key }),
    useMessage: () => ({ error: assert.fail, success() {} }),
    GetBrokers: async () => ({ err: '', result: { brokers: [] } }),
    GetQuotas: async () => ({ err: '', results: [{ entity: '{formatted display only}', entity_components: { ...entity }, values: { producer_byte_rate: 10 } }] }),
    AlterQuotaEntity: async (...args) => { writes.push(args); return { err: '' } },
  })
  t.after(view.unmount)
  await view.getQuotas()
  const confirmation = () => view.quota_columns.find(col => col.key === 'actions').render(view.quota_data.value[0]).onPositiveClick
  assert.equal(await confirmation()(), true)
  const stale = confirmation()
  await view.selectNode()
  assert.equal(await stale(), false)
  assert.deepEqual(writes, [[entity, [{ key: 'producer_byte_rate', remove: true }]]])
})

test('producer does not offer stale topics or report old sends after a reconnect', async t => {
  const requests = [Promise.withResolvers(), Promise.withResolvers()]
  const sent = Promise.withResolvers()
  const successes = []
  const emitter = mitt()
  const view = setupSfc('components/Producer.vue', 'data, selectedTopic, messageContent, produce, getData', {
    connectionSwitching: ref(false),
    emitter,
    localStorage: { getItem: () => null, setItem() {} },
    useI18n: () => ({ t: key => key }),
    useMessage: () => ({ error: assert.fail, success: text => successes.push(text) }),
    getConnectName: () => 'A',
    GetTopics: () => requests.shift()?.promise ?? Promise.resolve({ err: '', results: [{ topic: 'fresh' }] }),
    Produce: () => sent.promise,
  })
  t.after(view.unmount)
  const [old, current] = requests
  view.mount()
  emitter.emit('selectNode', { name: 'B' })
  current.resolve({ err: '', results: [{ topic: 'b' }] })
  await flush()
  old.resolve({ err: '', results: [{ topic: 'old' }] })
  await flush()
  assert.deepEqual(view.data.value.map(o => o.value), ['b'])
  view.selectedTopic.value = 'b'
  view.messageContent.value = 'hi'
  const pending = view.produce()
  emitter.emit('selectNode', { name: 'B' })
  sent.resolve({ err: '' })
  await pending
  assert.deepEqual(successes, [])
  assert.deepEqual(view.data.value.map(o => o.value), ['fresh'])
})

test('producer does not start a write while a cluster switch is pending', async t => {
  const connectionSwitching = ref(false)
  const sent = []
  const view = setupSfc('components/Producer.vue', 'selectedTopic, messageContent, produce', {
    emitter: mitt(),
    connectionSwitching,
    localStorage: { getItem: () => null, setItem() {} },
    useI18n: () => ({ t: key => key }),
    useMessage: () => ({ error: assert.fail, success() {} }),
    getConnectName: () => 'A',
    GetTopics: async () => ({ err: '', results: [{ topic: 'events' }] }),
    Produce: async (...args) => { sent.push(args); return { err: '' } },
  })
  t.after(view.unmount)
  view.mount()
  await flush()
  view.selectedTopic.value = 'events'
  view.messageContent.value = 'data'
  connectionSwitching.value = true
  await view.produce()
  assert.deepEqual(sent, [])
  connectionSwitching.value = false
  await view.produce()
  assert.deepEqual(sent, [['events', '', 'data', -1, 1, [], '']])
})
