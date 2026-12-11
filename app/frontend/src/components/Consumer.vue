<!--
  - Copyright 2025 Bronya0 <tangssst@163.com>.
  - Author Github: https://github.com/Bronya0
  -
  - Licensed under the Apache License, Version 2.0 (the "License");
  - you may not use this file except in compliance with the License.
  - You may obtain a copy of the License at
  -
  -     https://www.apache.org/licenses/LICENSE-2.0
  -
  - Unless required by applicable law or agreed to in writing, software
  - distributed under the License is distributed on an "AS IS" BASIS,
  - WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
  - See the License for the specific language governing permissions and
  - limitations under the License.
  -->

<template>
  <n-flex vertical>
    <n-flex align="center">
      <h2>{{ t('consumer.title') }}</h2>
      <p>{{ t('consumer.desc') }}</p>
      <n-button :render-icon="renderIcon(DriveFileMoveTwotone)" :disabled="invalidRegex" @click="downloadAllDataCsv">
        {{ t('common.csv') }}
      </n-button>
      <n-button :render-icon="renderIcon(DriveFileMoveTwotone)" :disabled="invalidRegex" @click="downloadAllDataJson">
        {{ t('common.json') }}
      </n-button>
      <n-button :render-icon="renderIcon(ReplayOutlined)" :disabled="replayBlocked" @click="openReplay">
        {{ t('consumer.replay') }}
      </n-button>
    </n-flex>
    <!-- 查询条件区域 -->
    <n-form ref="formRef" :model="select" :rules="{
      selectedTopic: { required: true, trigger: 'blur' },
      maxMessages: { required: true, type: 'number', trigger: 'blur' },
    }" inline label-placement="top" label-width="auto" style="text-align: left;">

      <!-- 常用选项 -->
      <n-form-item label="Topic" path="selectedTopic">
        <n-select v-model:value="select.selectedTopic" :options="topic_data" :placeholder="t('consumer.requiredTopic')"
          :render-option="renderSelect" clearable filterable />
      </n-form-item>

      <n-form-item label="Number" path="maxMessages" style="width: 100px">
        <n-tooltip>
          <template #trigger>
            <n-input-number v-model:value="select.maxMessages" :min="1" />
          </template>
          {{ t('consumer.messagesCountPlaceholder') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item label="Group" path="selectedGroup">
        <n-tooltip>
          <template #trigger>
            <n-select v-model:value="select.selectedGroup" :options="group_data" :render-option="renderSelect" clearable
              filterable style="max-width: 220px" tag :placeholder="t('consumer.noGroupPlaceholder')" />
          </template>
          {{ t('consumer.groupTooltip') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item>
        <n-button :loading="loading" :render-icon="renderIcon(MessageOutlined)" tertiary type="primary"
          @click="consume">
          {{ t('consumer.consumeMessage') }}
        </n-button>
      </n-form-item>

      <n-form-item>
        <n-button :loading="streamStarting" :render-icon="renderIcon(PlayArrowOutlined)"
          tertiary type="success" @click="startStream">
          {{ t('consumer.subscribe') }}
        </n-button>
      </n-form-item>

      <n-form-item>
        <n-button v-if="activeStreams.length > 0" :loading="streamStopping" :render-icon="renderIcon(StopOutlined)"
          tertiary type="error" @click="stopAllStreams">
          {{ t('consumer.stopAll') }}
        </n-button>
      </n-form-item>

      <n-form-item :validation-status="invalidRegex ? 'error' : undefined" style="width: 150px">
        <n-input v-model:value="searchText" clearable :placeholder="t('consumer.localSearch')"
          :input-props="{
            'aria-invalid': invalidRegex || undefined,
            'aria-describedby': invalidRegex ? filterErrorId : undefined,
          }" />
        <template #feedback>
          <span v-if="invalidRegex" :id="filterErrorId" role="alert">{{ t('consumer.invalidFilterRegex') }}</span>
        </template>
      </n-form-item>

      <n-form-item>
        <n-tooltip>
          <template #trigger>
            <n-switch v-model:value="filterRegex" size="small">
              <template #checked>{{ t('consumer.regex') }}</template>
              <template #unchecked>{{ t('consumer.keyword') }}</template>
            </n-switch>
          </template>
          {{ t('consumer.filterModeTip') }}
        </n-tooltip>
      </n-form-item>

      <!-- 高级选项折叠按钮 -->
      <n-form-item>
        <n-button text @click="advancedOptionsCollapsed = !advancedOptionsCollapsed">
          <template #icon>
            <n-icon>
              <ExpandMoreOutlined v-if="advancedOptionsCollapsed" />
              <ExpandLessOutlined v-else />
            </n-icon>
          </template>
          {{ advancedOptionsCollapsed ? t('consumer.showAdvanced') : t('consumer.hideAdvanced') }}
        </n-button>
      </n-form-item>
    </n-form>

    <!-- 高级选项区域 -->
    <n-form v-show="!advancedOptionsCollapsed" :model="select" inline label-placement="top" label-width="auto"
      style="text-align: left; margin-top: 10px;">
      <n-form-item label="Pull Timeout">
        <n-tooltip>
          <template #trigger>
            <n-input-number v-model:value="select.timeout" :min="1" style="max-width: 100px" />
          </template>
          {{ t('consumer.pollTimeoutPlaceholder') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item :label="t('common.decompress')" path="decompress">
        <n-select v-model:value="select.decompress" :options="[
          { label: 'gzip', value: 'gzip' },
          { label: 'lz4', value: 'lz4' },
          { label: 'zstd', value: 'zstd' },
          { label: 'snappy', value: 'snappy' },
        ]" clearable filterable style="width: 100px" />
      </n-form-item>

      <n-form-item label="Decode" path="decode">
        <n-select v-model:value="select.decode" :options="[
          { label: 'utf8', value: 'utf8' },
          { label: 'Base64', value: 'base64' },
          { label: 'Avro (Schema Registry)', value: 'avro' },
          { label: 'JSON (Schema Registry)', value: 'sr_json' },
          { label: 'Protobuf (Schema Registry)', value: 'sr_pb' },
        ]" clearable filterable style="width: 170px" />
      </n-form-item>

      <n-form-item :label="t('consumer.startOffset')" path="startOffset">
        <n-tooltip>
          <template #trigger>
            <n-input-number v-model:value="select.startOffset" :min="0" :max="Number.MAX_SAFE_INTEGER"
              :precision="0" style="max-width: 140px" clearable />
          </template>
          {{ t('consumer.startOffsetTip') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item :label="t('consumer.isolationLevel')" path="isolationLevel">
        <n-select v-model:value="select.isolationLevel" :options="[
          { label: t('consumer.isolationLevelReadUncommitted'), value: 'read_uncommitted' },
          { label: t('consumer.isolationLevelReadCommitted'), value: 'read_committed' },
        ]" style="width: 100px" />
      </n-form-item>

      <n-form-item label="Commit Offset" path="isCommit">
        <n-tooltip>
          <template #trigger>
            <n-switch v-model:value="select.isCommit" :disabled="!select.selectedGroup" :checked-value=true :round="false" :unchecked-value=false>
              <template #unchecked>false</template>
              <template #checked>true</template>
            </n-switch>
          </template>
          {{ select.selectedGroup ? t('consumer.commitOffsetTooltip') : t('consumer.commitOffsetDisabledTip') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item :label="t('consumer.isLatest')" path="isLatest">
        <n-tooltip>
          <template #trigger>
            <n-switch v-model:value="select.isLatest" :checked-value=true :round="false" :unchecked-value=false>
              <template #unchecked>最早</template>
              <template #checked>最新</template>
            </n-switch>
          </template>
          {{ t('consumer.onlyTip') }}
        </n-tooltip>
      </n-form-item>

      <n-form-item :label="t('consumer.startTimestamp')" path="startTimestamp">
        <n-tooltip>
          <template #trigger>
            <n-date-picker v-model:value="select.startTimestamp" clearable style="max-width: 188px" type="datetime"
              value-format="timestamp" />
          </template>
          {{ t('consumer.onlyTip') }}
        </n-tooltip>
      </n-form-item>
    </n-form>

    <!-- 活跃流列表 -->
    <n-flex v-if="activeStreams.length > 0" align="center" :size="8" style="flex-wrap: wrap;">
      <n-tag v-for="s in activeStreams" :key="s.id" :type="s.running ? 'success' : 'default'" size="small" round
        closable @close="stopStream(s.id)">
        <template #icon>
          <span style="display:inline-block;width:8px;height:8px;border-radius:50%;"
            :style="{ background: s.running ? '#18a058' : '#ccc' }" />
        </template>
        {{ s.topic }} @ {{ s.group || t('consumer.noGroup') }}
      </n-tag>
    </n-flex>

    <!-- 流式订阅状态栏 -->
    <n-flex v-if="streamRunning || streamMsgCount > 0" align="center" :size="16" style="padding: 4px 0;">
      <n-tag :type="streamRunning ? 'success' : 'default'" size="small" round>
        <template #icon>
          <span style="display:inline-block;width:8px;height:8px;border-radius:50%;"
            :style="{ background: streamRunning ? '#18a058' : '#ccc' }" />
        </template>
        {{ streamRunning ? t('consumer.live') : t('consumer.stoppedStatus') }}
      </n-tag>
      <n-text depth="3">
        {{ t('consumer.received') }}
        <n-text depth="3" style="font-weight: bold">{{ totalReceived.toLocaleString() }}</n-text>
        <n-tooltip trigger="hover" style="font-size:12px">
          <template #trigger>
            <n-text depth="3" style="font-size:12px">({{ t('consumer.maxCache') }} {{ streamMsgCount.toLocaleString() }})</n-text>
          </template>
          {{ t('consumer.cacheTooltip', { count: maxStreamMessages.toLocaleString(), size: formatSize(MAX_MESSAGES_SIZE) }) }}
        </n-tooltip>
      </n-text>
      <n-text v-if="streamRunning && streamRate > 0" depth="3">~{{ streamRate }} {{ t('consumer.msgPerSec') }}</n-text>
      <n-switch v-model:value="autoScroll" size="small">
        <template #checked>{{ t('consumer.autoScroll') }}</template>
        <template #unchecked>{{ t('consumer.autoScroll') }}</template>
      </n-switch>
    </n-flex>
    <!-- 消息列表 -->
    <n-data-table :bordered="true" :columns="refColumns(columns)" :data="filter_messages" :row-key="messageRowKey" :pagination="pagination"
      striped />
  </n-flex>

  <!-- 回放对话框 -->
  <n-modal v-model:show="showReplay" preset="dialog" :title="t('consumer.replay')">
    <n-flex vertical>
      <n-text>{{ t('consumer.replayTip', { count: replayRows.length }) }}</n-text>
      <n-select v-model:value="replayTarget" :options="topic_data" :disabled="replaying" filterable :placeholder="t('consumer.replayTarget')" />
      <n-checkbox v-model:checked="replayAsText" :disabled="replaying">{{ t('consumer.replayUseDisplayedText') }}</n-checkbox>
      <n-text v-if="invalidRegex" type="error" role="alert">{{ t('consumer.invalidFilterRegex') }}</n-text>
    </n-flex>
    <template #action>
      <n-button @click="showReplay = false">{{ t('common.cancel') }}</n-button>
      <n-button type="primary" :loading="replaying" :disabled="replayBlocked" @click="doReplay">{{ t('common.enter') }}</n-button>
    </template>
  </n-modal>
</template>
<script setup>
import { onMounted, onUnmounted, ref, shallowRef, triggerRef, computed, useId, h, nextTick, watch, onActivated } from 'vue'
import emitter, { connectionSwitching, getConnectName } from "../utils/eventBus";
import { createCsvContent, download_file, refColumns, renderIcon, renderSelect } from "../utils/common";
import {
  DriveFileMoveTwotone, MessageOutlined, ContentCopyOutlined, ExpandMoreOutlined, ExpandLessOutlined,
  PlayArrowOutlined, StopOutlined, ReplayOutlined,
} from "@vicons/material";
import { NButton, NDataTable, NFlex, NInput, NTooltip, NIcon, NTag, NText, NSwitch, useMessage } from 'naive-ui'
import {
  Consumer, GetGroups, GetStreamState, GetTopics, ReproduceMessages,
  StartStreamConsumer, StopStreamConsumer,
} from "../../wailsjs/go/service/Service";
import { EventsOn } from "../../wailsjs/runtime";
import { useI18n } from "vue-i18n";

const { t } = useI18n()
const formRef = ref(null)

const message = useMessage()
const topic_data = ref([]);
const group_data = ref([]);
const messageCache = shallowRef([])
let nextMessageID = 0
const messageRowKey = row => row.ID
const searchText = ref(null)
const filterRegex = ref(false)
const filterErrorId = useId()

// An empty query has no matcher; an invalid regex must not act like an empty query.
const filterMatcher = computed(() => {
  const query = searchText.value
  if (!query) return undefined
  let test
  if (filterRegex.value) {
    try {
      const re = new RegExp(query)
      test = ({ Value, Key }) => re.test(Value) || re.test(Key)
    } catch {
      return null
    }
  } else {
    test = ({ Value, Key }) => (Value || '').includes(query) || (Key || '').includes(query)
  }

  // Reuse results for immutable rows across stream batches without retaining evicted rows.
  const matches = new WeakMap()
  return row => {
    let match = matches.get(row)
    if (match === undefined) {
      match = test(row)
      matches.set(row, match)
    }
    return match
  }
})
const invalidRegex = computed(() => filterMatcher.value === null)
const replayBlocked = computed(() => invalidRegex.value || connectionSwitching.value)

// 新增状态变量，用于跟踪是否是首次消费
const isFirstConsume = ref(true)

// 控制高级选项折叠状态
const advancedOptionsCollapsed = ref(true)

// 表单数据
const select = ref({
  selectedTopic: null,
  selectedGroup: null, // 默认无消费组（直连模式）
  maxMessages: 100,
  timeout: 5,
  isCommit: false,
  isLatest: false,
  decompress: null,
  decode: "utf8", // 默认按 utf8 解码
  startTimestamp: null,
  startOffset: null, // 指定起始 offset（对每个分区生效）
  isolationLevel: "read_uncommitted", // 默认为read_uncommitted
})

const loading = ref(false)

const activeStreams = ref([]) // [{id, topic, group, running}]
const streamStarting = ref(false)
const streamStopping = ref(false)
const streamRunning = ref(false)
const streamMsgCount = ref(0)
const totalReceived = ref(0)
const streamRate = ref(0)
const autoScroll = ref(true)
const maxStreamMessages = ref(10000)

// 流式显示窗口大小：自动滚底时只取最新 N 条，避免全量复制
const STREAM_WINDOW = 10000
const filter_messages = computed(() => {
  const match = filterMatcher.value
  if (match === null) return []
  const messages = messageCache.value
  if (match) return messages.filter(match).reverse()
  const windowed = messages.length > STREAM_WINDOW && streamRunning.value && autoScroll.value
  return messages.slice(windowed ? -STREAM_WINDOW : 0).reverse()
})

let streamMsgTimestamps = []
let streamDisposers = []
let streamStateVersion = 0
let pendingStream = null
let renderScheduled = false
let currentConnectName = ''
let connectionVersion = 0
let dataRequest = 0
let disposed = false

// 回放
const showReplay = ref(false)
const replayTarget = ref(null)
const replayAsText = ref(false)
const replayRows = shallowRef([])
const replaying = ref(false)
watch(showReplay, show => { if (!show) replayRows.value = [] })

// 内存保护：最大缓存 200MB，基于估算的消息大小
const MAX_MESSAGES_SIZE = 200 * 1024 * 1024
let totalMessagesSize = 0

const estimateMsgSize = (msg) => {
  let size = 0
  if (msg.Value) size += msg.Value.length * 2 // UTF-16 实际内存
  if (msg.Key) size += msg.Key.length * 2
  if (msg.Headers) size += msg.Headers.length * 2
  if (msg.ReplayBytes) {
    const { Key, Value } = msg.ReplayBytes
    size += 80 + ((Key?.length ?? 0) + (Value?.length ?? 0)) * 2
  }
  return size + 400 // 消息对象固定开销
}

const formatSize = (bytes) => {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  return (bytes / Math.pow(1024, i)).toFixed(0) + ' ' + units[i]
}

const scheduleRender = () => {
  if (renderScheduled) return
  renderScheduled = true
  requestAnimationFrame(() => {
    renderScheduled = false
    if (disposed) return
    // Publish in-place stream cache changes once per animation frame.
    triggerRef(messageCache)
    if (autoScroll.value) {
      nextTick(() => {
        const tableBody = document.querySelector('.n-data-table .n-scrollbar-content')
        if (tableBody) {
          tableBody.parentElement.scrollTop = tableBody.parentElement.scrollHeight
        }
      })
    }
  })
}

const normalizeGroup = group => typeof group === 'string' && group !== '__kafka_king_auto_generate__' ? group : ''
const CACHE_PARAMS_KEY = 'kafkaKing:consumer:params:'
const CACHE_TOPIC_KEY = 'kafkaKing:consumer:topic:'

const updateStreams = (streams) => {
  ++streamStateVersion
  activeStreams.value = streams
  streamRunning.value = streams.some(s => s.running)
  if (!streamRunning.value) {
    streamRate.value = 0
    streamMsgTimestamps = []
  }
}

const refreshStreams = async () => {
  const version = connectionVersion
  const state = streamStateVersion
  try {
    const res = await GetStreamState()
    if (version === connectionVersion && state === streamStateVersion && !res.err) {
      updateStreams(res.result?.streams || [])
    }
  } catch (e) {
    if (version === connectionVersion) console.error(e)
  }
}

const restoreTopic = () => {
  if (!currentConnectName) return
  const cached = localStorage.getItem(CACHE_TOPIC_KEY + currentConnectName)
  if (topic_data.value.some(option => option.value === cached)) {
    select.value.selectedTopic = cached
  }
}

const getData = async () => {
  if (!currentConnectName) return
  const request = ++dataRequest
  const load = async (fetch, apply) => {
    try {
      const res = await fetch()
      if (request !== dataRequest) return
      if (res.err) throw new Error(res.err)
      apply(res.results || [])
    } catch (error) {
      if (request === dataRequest) message.error(error?.message ?? String(error), { duration: 5000 })
    }
  }
  // Direct consumption must not wait for permissions or a response from ListGroups.
  await Promise.all([
    load(() => GetTopics(false), topicRows => {
      const options = topicRows.map(({ topic }) => ({ label: topic, value: topic }))
      topic_data.value = options.sort((a, b) => a.label.localeCompare(b.label))
      if (!options.some(option => option.value === select.value.selectedTopic)) {
        select.value.selectedTopic = null
        restoreTopic()
      }
    }),
    load(GetGroups, groupRows => {
      const options = groupRows.map(({ Group, State, ProtocolType, Coordinator }) => ({
        label: Group, value: Group, State, ProtocolType, Coordinator,
      }))
      group_data.value = [{ label: t('consumer.noGroupOption'), value: '' },
        ...options.sort((a, b) => a.label.localeCompare(b.label))]
    }),
  ])
}

const selectNode = (node) => {
  ++connectionVersion
  ++dataRequest
  currentConnectName = node?.name || ''
  topic_data.value = []
  group_data.value = [{ label: t('consumer.noGroupOption'), value: '' }]
  messageCache.value = []
  totalMessagesSize = 0
  totalReceived.value = 0
  streamMsgCount.value = 0
  // The backend has already stopped the previous connection's streams at this point.
  pendingStream = null
  updateStreams([])
  loading.value = streamStarting.value = streamStopping.value = false
  showReplay.value = replaying.value = false
  replayRows.value = []
  replayTarget.value = null
  let params = {}
  try {
    params = JSON.parse(localStorage.getItem(CACHE_PARAMS_KEY + currentConnectName)) || {}
  } catch (_) {}
  Object.assign(select.value, {
    selectedTopic: null,
    selectedGroup: normalizeGroup(params.selectedGroup) || null,
    isCommit: false,
    maxMessages: Number.isSafeInteger(params.maxMessages) && params.maxMessages > 0 ? params.maxMessages : 100,
    timeout: Number.isSafeInteger(params.timeout) && params.timeout > 0 ? params.timeout : 5,
  })
  return getData()
}

watch(() => select.value.selectedGroup, group => {
  if (!normalizeGroup(group)) select.value.isCommit = false
}, { flush: 'sync' })

watch(() => select.value, (val) => {
  if (currentConnectName) {
    const cache = {
      selectedGroup: normalizeGroup(val.selectedGroup) || null,
      maxMessages: val.maxMessages,
      timeout: val.timeout,
    }
    localStorage.setItem(CACHE_PARAMS_KEY + currentConnectName, JSON.stringify(cache))
  }
  if (currentConnectName && val.selectedTopic) {
    localStorage.setItem(CACHE_TOPIC_KEY + currentConnectName, val.selectedTopic)
  }
}, { deep: true })

onMounted(() => {
  emitter.on('selectNode', selectNode)
  emitter.on('refreshTopic', getData)
  registerStreamEvents()
  selectNode({ name: getConnectName() })
  refreshStreams()
})

// Topics.vue writes the chosen topic before navigating to this (cached) page.
onActivated(restoreTopic)

onUnmounted(() => {
  disposed = true
  ++connectionVersion
  ++dataRequest
  emitter.off('selectNode', selectNode)
  emitter.off('refreshTopic', getData)
  for (const dispose of streamDisposers) dispose()
})


// 分页配置
const pageKey = 'kafkaKing:consumer:pageKey'
const pagination = ref({
  page: 1,
  pageSize: parseInt(localStorage.getItem(pageKey)) || 10,
  showSizePicker: true,
  pageSizes: [5, 10, 15, 20, 25, 30, 40, 50, 100],
  onChange: (page) => {
    pagination.value.page = page
  },
  onUpdatePageSize: (pageSize) => {
    pagination.value.pageSize = pageSize
    pagination.value.page = 1
    localStorage.setItem(pageKey, pageSize.toString())
  },
})


// 表格列定义
const columns = [
  {
    title: 'Offset',
    key: 'Offset',
    width: 20,
    sorter: 'default'
  },
  {
    title: 'Key',
    key: 'Key',
    width: 15,
    sorter: 'default'
  },
  {
    title: 'Value',
    key: 'Value',
    width: 40,
    render(row) {
      return [
        h(NTooltip, {}, {
          trigger: () => h(NButton, {
            size: 'small',
            text: true,
            onClick: () => {
              navigator.clipboard.writeText(row.Value)
              message.success('复制成功')
            }
          }, { default: () => h(NIcon, { size: 14 }, { default: () => h(ContentCopyOutlined) }) }),
          default: () => '复制Value'
        }),
        h('span', { style: { 'margin-left': '8px', 'word-break': 'break-all' } }, row.Value)
      ]
    },
    sorter: 'default'
  },
  {
    title: 'Timestamp',
    key: 'Timestamp',
    width: 20,
    sorter: (rowA, rowB) => {
      const dateA = new Date(rowA['Timestamp']);
      const dateB = new Date(rowB['Timestamp']);
      return dateA - dateB;
    }
  },
  {
    title: 'Topic',
    key: 'Topic',
    width: 20,
    sorter: 'default'
  },
  {
    title: 'Partition',
    key: 'Partition',
    width: 10,
    sorter: 'default'
  },
  {
    title: 'Headers',
    key: 'Headers',
    width: 20,
    sorter: 'default'
  },
  {
    title: 'ProducerID',
    key: 'ProducerID',
    width: 10,
    sorter: 'default'
  }
]


// 获取消息
const consume = async () => {
  if (loading.value) return
  if (!select.value.selectedTopic) {
    message.error(t('message.selectTopic'), { duration: 5000 })
    return
  }
  const group = normalizeGroup(select.value.selectedGroup)
  const version = connectionVersion
  loading.value = true
  try {
    // 如果是首次消费且指定了消费组，显示重平衡提示
    if (isFirstConsume.value && group) {
      message.info(t('consumer.firstConsumeTip'))
      isFirstConsume.value = false
    }

    const result = await Consumer(select.value.selectedTopic, group,
      select.value.maxMessages, select.value.timeout, select.value.decompress,
      select.value.isolationLevel,
      group !== '' && select.value.isCommit, select.value.isLatest, select.value.startTimestamp ?? 0,
      select.value.startOffset ?? -1, select.value.decode)

    if (version !== connectionVersion) return
    if (result.err !== "") {
      message.error(result.err, { duration: 5000 })
    } else {
      const messages = (result.results || []).map(row => ({ ...row, ID: nextMessageID++ }))
      // 手动消费后重新计算缓存大小
      totalMessagesSize = 0
      for (const msg of messages) {
        totalMessagesSize += estimateMsgSize(msg)
      }
      messageCache.value = messages
      message.success(t('message.fetchSuccess'))
    }
  } catch (e) {
    if (version === connectionVersion) message.error(e.message, { duration: 5000 })
  } finally {
    if (version === connectionVersion) loading.value = false
  }
}

function newStreamID() {
  return (crypto.randomUUID ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`)
}

function registerStreamEvents() {
  const isCurrentStream = (id) => id && ((pendingStream?.id === id && !pendingStream.ended) ||
    activeStreams.value.some(s => s.id === id))
  streamDisposers = [EventsOn("consumer-msg", (payload) => {
    if (!isCurrentStream(payload?.id) || !payload.rows?.length) return
    const rows = payload.rows.map(r => ({ ...r, ID: nextMessageID++, Stream: payload.id.slice(0, 6) }))
    const messages = messageCache.value
    messages.push(...rows)
    totalReceived.value += rows.length

    // 累计新消息的估算内存大小
    for (const msg of rows) {
      totalMessagesSize += estimateMsgSize(msg)
    }

    const now = Date.now()
    streamMsgTimestamps.push({ time: now, count: rows.length })
    streamMsgTimestamps = streamMsgTimestamps.filter(e => e.time > now - 5000)
    const totalInWindow = streamMsgTimestamps.reduce((sum, e) => sum + e.count, 0)
    streamRate.value = Math.round(totalInWindow / 5)
    streamMsgCount.value = messages.length

    // 数量上限（控制表格行数）
    if (messages.length > maxStreamMessages.value) {
      const excess = messages.length - maxStreamMessages.value
      for (let i = 0; i < excess; i++) {
        totalMessagesSize -= estimateMsgSize(messages[i])
      }
      messages.splice(0, excess)
      streamMsgCount.value = messages.length
    }

    // 内存大小上限（防止大消息撑爆）
    if (totalMessagesSize > MAX_MESSAGES_SIZE) {
      let removeCount = 0
      while (removeCount < messages.length && totalMessagesSize > MAX_MESSAGES_SIZE) {
        totalMessagesSize -= estimateMsgSize(messages[removeCount])
        removeCount++
      }
      if (removeCount > 0) {
        messages.splice(0, removeCount)
        streamMsgCount.value = messages.length
      }
    }

    scheduleRender()
  }), EventsOn("consumer-err", (payload) => {
    if (isCurrentStream(payload?.id)) message.warning(payload.err, { duration: 5000 })
  }), EventsOn("consumer-end", (payload) => {
    const id = payload?.id
    if (!isCurrentStream(id)) return
    if (pendingStream?.id === id) pendingStream.ended = true
    updateStreams(activeStreams.value.filter(s => s.id !== id))
  })]
}

async function startStream() {
  if (streamStarting.value || streamStopping.value) return
  const topic = select.value.selectedTopic
  const group = normalizeGroup(select.value.selectedGroup)
  if (!topic) {
    message.error(t('message.selectTopic'), { duration: 5000 })
    return
  }
  const version = connectionVersion
  const stream = { id: newStreamID(), topic, group, running: true, ended: false }
  pendingStream = stream
  ++streamStateVersion
  streamStarting.value = true
  try {
    const result = await StartStreamConsumer(
      stream.id, topic, group, select.value.maxMessages, select.value.timeout, select.value.decompress,
      select.value.isolationLevel,
      group !== '' && select.value.isCommit, select.value.isLatest,
      select.value.startTimestamp ?? 0, select.value.startOffset ?? -1, select.value.decode)

    if (version !== connectionVersion) return
    if (result.err) {
      message.error(result.err, { duration: 5000 })
    } else if (!stream.ended) {
      updateStreams([...activeStreams.value, stream])
      message.success(t('message.streamStarted'))
    }
  } catch (e) {
    if (version === connectionVersion) message.error(e.message, { duration: 5000 })
  } finally {
    if (version === connectionVersion) {
      pendingStream = null
      streamStarting.value = false
    } else if (!disposed) {
      // The start RPC itself may have raced the reconnect. These IDs are unique.
      await StopStreamConsumer(stream.id).catch(console.error)
    }
  }
}

async function stopStream(id) {
  const version = connectionVersion
  try {
    const result = await StopStreamConsumer(id)
    if (version !== connectionVersion) return
    if (result.err) throw new Error(result.err)
    updateStreams(activeStreams.value.filter(s => s.id !== id))
  } catch (e) {
    if (version === connectionVersion) message.error(e.message, { duration: 5000 })
  }
}

async function stopAllStreams() {
  if (streamStarting.value || streamStopping.value) return
  const version = connectionVersion
  streamStopping.value = true
  try {
    // Stop only the streams visible when clicked, never streams from a newer connection.
    await Promise.all(activeStreams.value.map(s => stopStream(s.id)))
  } finally {
    if (version === connectionVersion) streamStopping.value = false
  }
}

// 回放：冻结对话框中待确认的消息，避免流式消费/筛选让待发送范围变化。
const openReplay = () => {
  if (replayBlocked.value || replaying.value) return
  if (filter_messages.value.length === 0) {
    message.warning(t('consumer.replayEmpty'), { duration: 5000 })
    return
  }
  // The table shows newest first; replay in capture order.
  replayRows.value = filter_messages.value.slice().reverse()
  replayAsText.value = false
  replayTarget.value = select.value.selectedTopic
  showReplay.value = true
}

const doReplay = async () => {
  if (replayBlocked.value || !showReplay.value || replaying.value || !replayRows.value.length) return
  if (!replayTarget.value) {
    message.error(t('message.selectTopic'), { duration: 5000 })
    return
  }
  const version = connectionVersion
  replaying.value = true
  try {
    const keepOriginal = !replayAsText.value
    const rows = replayRows.value.map(({ Key, Value, Headers, ReplayBytes }) =>
      keepOriginal && ReplayBytes !== undefined ? { Key, Value, Headers, ReplayBytes } : { Key, Value, Headers })
    const res = await ReproduceMessages(replayTarget.value, rows)
    if (version !== connectionVersion) return
    if (res.err !== "") {
      message.error(res.err, { duration: 5000 })
    } else {
      message.success(t('consumer.replayDone', { count: res.result?.count ?? 0 }))
      showReplay.value = false
    }
  } catch (e) {
    if (version === connectionVersion) message.error(e.message, { duration: 5000 })
  } finally {
    if (version === connectionVersion) replaying.value = false
  }
}

const downloadAllDataCsv = async () => {
  if (invalidRegex.value) return
  const csvContent = createCsvContent(
    filter_messages.value, columns
  )
  download_file(csvContent, 'messages.csv', 'text/csv;charset=utf-8;')
}

const downloadAllDataJson = () => {
  if (invalidRegex.value) return
  const content = JSON.stringify(filter_messages.value, (key, value) => key === 'ReplayBytes' ? undefined : value, 2)
  download_file(content, 'messages.json', 'application/json;charset=utf-8;')
}

</script>
