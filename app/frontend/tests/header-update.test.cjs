const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const test = require('node:test')
const { setImmediate: flush } = require('node:timers/promises')
const { compileScript, parse } = require('@vue/compiler-sfc')
const { computed, h, ref, shallowRef } = require('vue')
const mitt = require('mitt')

const versionHelper = import('../src/utils/releaseVersion.mjs')

const { descriptor } = parse(readFileSync(join(__dirname, '../src/components/Header.vue'), 'utf8'))
const { scriptSetupAst } = compileScript(descriptor, { id: 'header-update-test' })
let setup = descriptor.scriptSetup.content
// Follow the existing SFC tests: run the real setup logic with Vue state and a fake Wails bridge.
for (const node of scriptSetupAst.slice().reverse()) {
  if (node.type === 'ImportDeclaration') setup = setup.slice(0, node.start) + setup.slice(node.end)
}

const upgrade = { tag_name: 'v0.46', name: 'Kafka-King 0.46', body: 'Release notes' }

async function headerView(bridge = {}) {
  const notices = []
  const opened = []
  let mount
  let unmount
  const mocks = {
    computed, h, ref, shallowRef,
    NButton: {}, NFlex: {},
    onMounted: callback => { mount = callback },
    onUnmounted: callback => { unmount = callback },
    emitter: mitt(),
    useI18n: () => ({ t: key => key }),
    useNotification: () => ({
      success(options) {
        const notice = {
          ...options,
          destroyed: false,
          destroy() {
            this.destroyed = true
            this.onAfterLeave?.()
          },
        }
        notices.push(notice)
        return notice
      },
    }),
    BrowserOpenURL: url => opened.push(url),
    CropSquareFilled: {},
    GetAppName: async () => 'Kafka-King',
    GetVersion: async () => 'v0.45',
    CheckUpdate: async () => upgrade,
    ...await versionHelper,
    ...bridge,
  }
  const view = new Function(...Object.keys(mocks), `${setup}\nreturn { app_name, checkForUpdates, check_msg, currentVersion, update_loading }`)(...Object.values(mocks))
  return { ...view, mount, unmount, notices, opened }
}

test('compares two- and three-part release tags numerically, not lexically', async () => {
  const { isNewerStableRelease } = await versionHelper
  for (const [installed, latest, expected] of [
    ['v0.37', '0.38', true],
    ['0.38', 'v0.37', false],
    ['v0.33', 'v0.33.1', true],
    ['v0.33.1', 'v0.33', false],
    ['v0.9', 'v0.10', true],
    ['v0.33.2', 'v0.33.10', true],
    ['v0.46', 'v1.0', true],
    [' v0.46 ', '0.46.0+build.1', false],
  ]) {
    assert.equal(isNewerStableRelease(installed, latest), expected, `${installed} -> ${latest}`)
  }
})

test('only offers stable upgrades from comparable versions, including legacy prerelease builds', async () => {
  const { isNewerStableRelease } = await versionHelper
  for (const [prerelease, stable] of [
    ['v0.35-test', 'v0.35'],
    ['v0.36alpha2', 'v0.36'],
    ['v0.41-alpha', 'v0.41'],
    ['v0.45.alpha.2', 'v0.45'],
    ['v1.0.0-rc.1', 'v1.0.0'],
  ]) {
    assert.equal(isNewerStableRelease(prerelease, stable), true, prerelease)
    assert.equal(isNewerStableRelease('v0.33', prerelease), false, prerelease)
  }
  assert.equal(isNewerStableRelease('v0.45.alpha.2', 'v0.44'), false)
  for (const unknown of ['', 'dev', 'beta', 'release', 'v1.2.3.4', null]) {
    assert.equal(isNewerStableRelease(unknown, 'v0.46'), false, String(unknown))
    assert.equal(isNewerStableRelease('v0.45', unknown), false, String(unknown))
  }
})

test('startup checks the installed version once and keeps the upgrade notes and actions', async t => {
  let versionReads = 0
  const header = await headerView({ GetVersion: async () => { versionReads++; return 'v0.45' } })
  t.after(header.unmount)
  await header.mount()

  assert.equal(versionReads, 1)
  assert.equal(header.currentVersion.value, 'v0.45')
  assert.equal(header.update_loading.value, false)
  assert.equal(header.check_msg.value, 'header.newVersion: Kafka-King 0.46')
  assert.equal(header.notices.length, 1)
  const [notice] = header.notices
  assert.equal(notice.title, header.check_msg.value)
  assert.equal(notice.content, upgrade.body)
  const [download, cancel] = notice.action().children.default()
  download.props.onClick()
  assert.deepEqual(header.opened, ['https://github.com/Bronya0/Kafka-King/releases'])
  cancel.props.onClick()
  assert.equal(notice.destroyed, true)
})

test('rechecks replace stale upgrade and error status without notifying on non-upgrades', async t => {
  let result = { ...upgrade, name: '' }
  const header = await headerView({ CheckUpdate: async () => result })
  t.after(header.unmount)
  await header.mount()
  const [notice] = header.notices
  assert.equal(notice.title, 'header.newVersion: v0.46')

  for (const [response, status] of [
    [{ tag_name: '0.45.0' }, ''],
    [null, 'header.netErr'],
    [{ tag_name: 'v0.44' }, ''],
    [{ tag_name: ' ' }, 'header.netErr'],
    [{ tag_name: 'v0.46.alpha.2' }, ''],
    [{ tag_name: 'release' }, ''],
  ]) {
    result = response
    await header.checkForUpdates()
    assert.equal(header.check_msg.value, status)
    assert.equal(header.update_loading.value, false)
    assert.equal(notice.destroyed, true)
    assert.equal(header.notices.length, 1)
  }
})

test('binding rejections settle the check and allow retry without starting overlapping checks', async t => {
  let versionReady = false
  let releaseReads = 0
  let lookup = async () => upgrade
  const header = await headerView({
    GetVersion: async () => {
      if (!versionReady) throw new Error('GetVersion unavailable')
      return 'v0.45'
    },
    CheckUpdate: () => { releaseReads++; return lookup() },
  })
  t.after(header.unmount)
  await header.mount()
  assert.equal(header.check_msg.value, 'header.netErr')
  assert.equal(header.update_loading.value, false)
  assert.equal(releaseReads, 0)

  versionReady = true
  await header.checkForUpdates()
  const [notice] = header.notices
  assert.equal(notice.title, 'header.newVersion: Kafka-King 0.46')

  const { promise, reject } = Promise.withResolvers()
  lookup = () => promise
  const pending = header.checkForUpdates()
  assert.equal(header.update_loading.value, true)
  assert.equal(header.check_msg.value, '')
  assert.equal(notice.destroyed, true)
  await header.checkForUpdates()
  assert.equal(releaseReads, 2)
  reject('CheckUpdate unavailable')
  await pending
  assert.equal(header.check_msg.value, 'header.netErr')
  assert.equal(header.update_loading.value, false)

  lookup = async () => ({ tag_name: 'v0.45' })
  await header.checkForUpdates()
  assert.equal(header.check_msg.value, '')
  assert.equal(header.notices.length, 1)
})

test('an unversioned development build does not look up a release or show an upgrade', async t => {
  let releaseReads = 0
  const header = await headerView({
    GetVersion: async () => '',
    CheckUpdate: async () => { releaseReads++; return upgrade },
  })
  t.after(header.unmount)
  await header.mount()
  await header.checkForUpdates()
  assert.equal(releaseReads, 0)
  assert.equal(header.check_msg.value, '')
  assert.equal(header.update_loading.value, false)
  assert.equal(header.notices.length, 0)
})

test('a rejected app-name binding keeps the fallback title and does not skip the startup check', async t => {
  const header = await headerView({ GetAppName: async () => { throw new Error('GetAppName unavailable') } })
  t.after(header.unmount)
  await header.mount()

  assert.equal(header.app_name.value, 'Kafka-King')
  assert.equal(header.notices.length, 1)
  assert.equal(header.notices[0].title, 'header.newVersion: Kafka-King 0.46')
})

test('late app-name and release responses do not change the header or create a toast after unmount', async () => {
  const name = Promise.withResolvers()
  const release = Promise.withResolvers()
  let releaseReads = 0
  const header = await headerView({
    GetAppName: () => name.promise,
    CheckUpdate: () => { releaseReads++; return release.promise },
  })
  const mount = header.mount()
  await flush()
  assert.equal(releaseReads, 1, 'the release check should not wait for the title')

  header.unmount()
  name.resolve('Late title')
  release.resolve(upgrade)
  await mount

  assert.equal(header.app_name.value, 'Kafka-King')
  assert.equal(header.check_msg.value, '')
  assert.equal(header.notices.length, 0)
})
