const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const test = require('node:test')
const { compileScript, parse } = require('@vue/compiler-sfc')
const { computed, ref } = require('vue')

const source = readFileSync(join(__dirname, '../src/components/Conn.vue'), 'utf8')
const { descriptor } = parse(source)
const { scriptSetupAst } = compileScript(descriptor, { id: 'conn-persistence-test' })
// Run the SFC's setup logic without a DOM; replace its imports with Vue and Wails mocks.
let setup = descriptor.scriptSetup.content
for (const node of scriptSetupAst.slice().reverse()) {
  if (node.type === 'ImportDeclaration') setup = setup.slice(0, node.start) + setup.slice(node.end)
}

const existing = { id: 1, name: 'Existing', bootstrap_servers: 'localhost:9092' }

async function mountConn(bridge = {}) {
  const errors = []
  const successes = []
  let mount
  const mocks = {
    computed, ref, connectionSwitching: ref(false),
    onMounted: callback => { mount = callback },
    useI18n: () => ({ t: key => key }),
    useMessage: () => ({ error: msg => errors.push(msg), success: msg => successes.push(msg) }),
    GetConfig: async () => ({ connects: [{ ...existing }] }),
    SaveConnection: async () => ({ err: 'disk write failed' }),
    DeleteConnection: async () => ({ err: 'disk write failed' }),
    ...bridge,
  }
  const view = new Function(...Object.keys(mocks), `${setup}\nreturn { Nodes, editNode, saveNode, deleteNode, selectNode, currentNode, formRef, showEditDrawer };`)(...Object.values(mocks))
  await mount()
  view.formRef.value = { validate: async callback => { await callback?.() } }
  return { ...view, errors, successes }
}

test('failed connection save keeps the editor and previous list, without reporting success', async () => {
  const view = await mountConn()
  view.editNode(existing)
  view.currentNode.value.name = 'Unsaved change'
  await view.saveNode()
  assert.deepEqual(view.successes, [])
  assert.match(view.errors[0], /disk write failed/)
  assert.equal(view.showEditDrawer.value, true)
  assert.deepEqual(view.Nodes.value, [existing])
})

test('failed delete keeps the connection visible and reports the error', async () => {
  const view = await mountConn()
  await view.deleteNode(existing.id)
  assert.deepEqual(view.successes, [])
  assert.match(view.errors[0], /disk write failed/)
  assert.deepEqual(view.Nodes.value, [existing])
})


test('successful connection mutations use the list returned by the saved config', async () => {
  const imported = { id: 2, name: 'Imported', bootstrap_servers: 'localhost:9093' }
  const edited = { ...existing, name: 'Edited' }
  const view = await mountConn({
    SaveConnection: async (input, editing) => {
      assert.deepEqual(input, edited)
      assert.equal(editing, true)
      return { err: '', result: { connects: [edited, imported] } }
    },
    DeleteConnection: async id => {
      assert.equal(id, existing.id)
      return { err: '', result: { connects: [imported] } }
    },
  })
  view.editNode(existing)
  view.currentNode.value.name = edited.name
  await view.saveNode()
  assert.equal(view.showEditDrawer.value, false)
  assert.deepEqual(view.Nodes.value, [edited, imported])
  await view.deleteNode(existing.id)
  assert.deepEqual(view.Nodes.value, [imported])
  assert.deepEqual(view.errors, [])
  assert.deepEqual(view.successes, ['message.saveSuccess', 'common.deleteFinish'])
})

test('a rejected IPC operation reports a string error', async () => {
  const view = await mountConn({DeleteConnection: async () => Promise.reject('bridge unavailable')})
  await view.deleteNode(existing.id)
  assert.match(view.errors[0], /bridge unavailable/)
  assert.deepEqual(view.successes, [])
  assert.deepEqual(view.Nodes.value, [existing])
})

test('cluster switching is serialized and publishes the connection before opening broker operations', async () => {
  const busy = ref(false)
  const reply = Promise.withResolvers()
  const events = []
  let requests = 0
  const view = await mountConn({
    connectionSwitching: busy,
    SetConnect: () => { ++requests; return reply.promise },
    setConnectName: name => events.push(['connected', name]),
    emitter: { emit: (event, value) => events.push([event, value]) },
  })
  const pending = view.selectNode(existing)
  assert.equal(busy.value, true)
  await view.selectNode({ name: 'other' })
  assert.equal(requests, 1)
  assert.deepEqual(events, [])
  reply.resolve({ err: '' })
  await pending
  assert.equal(busy.value, false)
  assert.deepEqual(events, [['connected', 'Existing'], ['selectNode', existing], ['menu_select', 'node']])
})
