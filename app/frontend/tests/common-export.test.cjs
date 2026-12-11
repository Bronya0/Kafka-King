const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const test = require('node:test')
const { transformSync } = require('esbuild')

// Exercise the actual utility without loading Vue UI or generated Wails bindings.
const filename = join(__dirname, '../src/utils/common.js')
const { code } = transformSync(readFileSync(filename, 'utf8'), { format: 'cjs', sourcefile: filename })
const load = new Function('require', 'module', 'document', 'URL', 'setTimeout', `${code}\nreturn module.exports`)
const uiImports = new Set(['vue', 'naive-ui', '../../wailsjs/runtime'])
function loadCommon({ document, URL, setTimeout } = {}) {
  return load(name => {
    assert.ok(uiImports.has(name), `Unexpected import: ${name}`)
    return {}
  }, { exports: {} }, document, URL, setTimeout)
}

const { createCsvContent } = loadCommon()

test('quotes CSV titles and Kafka fields with commas, quotes, CR, or LF', () => {
  const columns = [
    { title: 'Kafka,key', key: 'Key' },
    { title: 'Message "value"', key: 'Value' },
    { title: 'Header\ntext', key: 'Headers' },
  ]
  const rows = [
    { Key: ' key,值 ', Value: '{"text":"quoted"}', Headers: 'one\r\ntwo' },
    { Key: '  padded  ', Value: 'line\nbreak', Headers: 'line\rbreak' },
  ]
  assert.equal(createCsvContent(rows, columns),
    '"Kafka,key","Message ""value""","Header\ntext"\n' +
    '" key,值 ","{""text"":""quoted""}","one\r\ntwo"\n' +
    '  padded  ,"line\nbreak","line\rbreak"')
})

test('preserves column order, empty nullish cells, and falsy values', () => {
  const columns = [
    { type: 'selection', key: 'selected' },
    { title: 'Null', key: 'null' },
    { title: 'Missing', key: 'missing' },
    { title: 0, key: 'zero' },
    { title: false, key: 'flag' },
    { title: null, key: 'text' },
  ]
  const rows = [{ selected: 'skip', null: null, zero: 0, flag: false, text: '001' }]
  assert.equal(createCsvContent(rows, columns), 'Null,Missing,0,false,\n,,0,false,001')
  assert.equal(createCsvContent([], columns), 'Null,Missing,0,false,\n')
})

function mockDownload(clickError) {
  const events = [], pending = [], attributes = {}
  let blob
  const link = {
    download: '',
    style: {},
    setAttribute(name, value) { attributes[name] = value },
    click() {
      events.push('click')
      if (clickError) throw clickError
    },
    remove() { events.push('remove') },
  }
  const { download_file } = loadCommon({
    document: {
      createElement: () => link,
      body: { appendChild: () => events.push('append'), removeChild: () => link.remove() },
    },
    URL: {
      createObjectURL(value) { blob = value; return 'blob:export' },
      revokeObjectURL: url => events.push(['revoke', url]),
    },
    setTimeout: callback => pending.push(callback),
  })
  return { download_file, events, pending, attributes, get blob() { return blob } }
}

function assertDeferredCleanup({ events, pending }) {
  assert.deepEqual(events, ['append', 'click', 'remove'])
  assert.equal(pending.length, 1)
  pending[0]()
  assert.deepEqual(events.at(-1), ['revoke', 'blob:export'])
}

test('download_file defers revoking its Blob URL until after clicking and removing the link', async () => {
  const browser = mockDownload()
  const type = 'text/csv;charset=utf-8;'
  browser.download_file('Key\n值', 'messages.csv', type)
  assertDeferredCleanup(browser)
  assert.deepEqual(browser.attributes, { href: 'blob:export', download: 'messages.csv' })
  assert.equal(browser.blob.type, type)
  assert.equal(await browser.blob.text(), 'Key\n值')
})

test('download_file still cleans up if the anchor click throws', () => {
  const error = new Error('click failed')
  const browser = mockDownload(error)
  assert.throws(() => browser.download_file('{}', 'messages.json', 'application/json'), error)
  assertDeferredCleanup(browser)
})
