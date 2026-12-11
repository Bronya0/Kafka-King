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
      <h2>{{ t('topic.title') }}</h2>
      <n-button @click="refreshData" text :render-icon="renderIcon(RefreshOutlined)">{{ t('common.refresh') }}</n-button>
      <n-text>{{ t('common.count') }}：{{ data?data.length:0 }}</n-text>
      <n-button @click="downloadAllDataCsv" :render-icon="renderIcon(DriveFileMoveTwotone)">{{ t('common.csv') }}
      </n-button>

    </n-flex>
    <n-spin :show="loading" description="loading...">
      <n-tabs type="line" animated v-model:value="activeTab">

        <n-tab-pane name="Topic">
          <template #tab>
            <n-icon>
              <LibraryBooksOutlined/>
            </n-icon>
            {{ t('topic.title') }}
          </template>
          <n-flex vertical>
            <!--          搜索框、新增按钮-->
            <n-flex align="center">
              <n-input v-model:value="searchText" @keydown.enter="getData" :placeholder="t('topic.add_name')" clearable
                       style="width: 300px"/>
              <n-button @click="getData" :render-icon="renderIcon(SearchOutlined)"></n-button>
              <n-button :disabled="Boolean(requests.write)" @click="openAddTopic" :render-icon="renderIcon(AddFilled)">{{ t('topic.add') }}</n-button>
              <n-button @click="refreshData" :render-icon="renderIcon(RefreshOutlined)">{{ t('common.read') }} Topic
              </n-button>
              <!--              <n-dropdown :options="group_data"  @select="getTopicsOffsets"><n-button :render-icon="renderIcon(RefreshOutlined)">刷新 Offsets</n-button></n-dropdown>-->
              <n-select
                  v-model:value="selectedGroup"
                  :options="group_data"
                  :placeholder="t('topic.selectedGroup')"
                  :render-option="renderSelect"
                  filterable
                  clearable
                  style="width: 250px"
              />
              <n-button @click="getTopicsOffsets" :render-icon="renderIcon(RefreshOutlined)">{{ t('common.read') }}
                Offsets
              </n-button>
            </n-flex>
            <n-data-table
                :columns="topicColumns"
                :data="pageData"
                remote
                allow-checking-not-loaded
                @update:sorter="topicSorter = $event"
                size="small"
                :bordered="false"
                striped
                :pagination="topicPagination"
                :row-key="rowKey"
                v-model:checked-row-keys="selectedRowKeys"
            />
          </n-flex>

        </n-tab-pane>

        <n-tab-pane name="Partition">
          <template #tab>
            <n-icon>
              <AddRoadOutlined/>
            </n-icon>
            {{ t('topic.partition') }}
          </template>

          <n-flex vertical>
            <n-flex align="center">
              <n-text>topic:</n-text>
              <n-tag type="success">
                {{ activeDetailTopic }}
              </n-tag>
              <n-button :disabled="!detailTopicRow || Boolean(requests.write)" @click="openAddPartition" :render-icon="renderIcon(AddFilled)">{{ t('topic.add_partition') }}
              </n-button>
              <n-select
                  v-model:value="selectedGroup"
                  :options="group_data"
                  :placeholder="t('topic.selectedGroup')"
                  :render-option="renderSelect"
                  filterable
                  clearable
                  :disabled="!activeDetailTopic"
                  style="width: 250px"
              />
              <n-button :disabled="!activeDetailTopic" @click="getPartitionOffsets" :render-icon="renderIcon(RefreshOutlined)">{{ t('common.read') }}
                Offsets
              </n-button>
            </n-flex>
            <n-data-table
                :columns="refColumns(partitions_columns)"
                :data="partitions_data"
                :row-key="partitionRowKey"
                :bordered="false"
                :pagination="detailPagination"
            />
          </n-flex>

        </n-tab-pane>

        <n-tab-pane name="Config">
          <template #tab>
            <n-icon>
              <SettingsRound/>
            </n-icon>
            {{ t('common.config') }}
          </template>

          <n-flex vertical>
            <n-flex align="center">
              <n-text>topic:</n-text>

              <n-tag type="success">
                {{ activeConfigTopic }}
              </n-tag>

              <n-input :disabled="!activeConfigTopic" placeholder="search" v-model:value="configSearchText" clearable style="width: 300px"/>
              <n-button :disabled="!activeConfigTopic" @click="getTopicConfig(activeConfigTopic)" :render-icon="renderIcon(RefreshOutlined)">
                {{ t('common.refresh') }}
              </n-button>

            </n-flex>
            <n-data-table
                :columns="refColumns(config_columns)"
                :data="config_data"
                :row-key="configRowKey"
                :bordered="false"
                :pagination="detailPagination"
            />
          </n-flex>
        </n-tab-pane>
      </n-tabs>

    </n-spin>
  </n-flex>

  <n-drawer v-model:show="showDrawer" :width="500">
    <n-drawer-content :title="t('topic.add')">
      <n-form
          ref="formRef"
          :model="topic_add"
          label-placement="top"
          style="text-align: left;"
          label-width="120"
          require-mark-placement="right-hanging"
      >
        <n-form-item label="Topic" path="topics">
          <n-dynamic-tags
              v-model:value="topic_add.topics"
              :max="100"
          />
        </n-form-item>

        <n-form-item :label="t('topic.partition')" path="partitions">
          <n-input v-model:value="topic_add.partitions" :input-props="{ inputmode: 'numeric' }"/>
        </n-form-item>

        <n-form-item :label="t('topic.replication_factor')+' (cluster should be at least 2)'" path="replicationFactor">
          <n-input v-model:value="topic_add.replication_factor" :input-props="{ inputmode: 'numeric' }"/>
        </n-form-item>

        <n-form-item :label="t('topic.viewConfig')" path="config">
          <n-input
              v-model:value="topic_add.configs"
              type="textarea"
              placeholder="Please Input JSON"
              :rows="8"
          />
        </n-form-item>

      </n-form>

      <template #footer>
        <n-space>
          <n-button @click="showDrawer = false">{{ t('common.cancel') }}</n-button>
          <n-button :loading="Boolean(requests.write)" type="primary" :onClick="submitters.create">{{ t('common.enter') }}</n-button>
        </n-space>
      </template>
    </n-drawer-content>
  </n-drawer>

  <n-modal v-model:show="showModal" preset="dialog" :title="t('topic.add_partition')">
    <n-form
        label-placement="top"
        style="text-align: left;"
    >
      <n-form-item label="Topic">
        <n-tag type="info">{{ activeDetailTopic }}</n-tag>
      </n-form-item>
      <n-form-item :label="t('topic.add_partition_count')" path="addPartitionNum">
        <n-input v-model:value="addPartitionNum" :input-props="{ inputmode: 'numeric' }" :placeholder="t('topic.add_partition_count')"
                        :style="{ maxWidth: '120px' }"/>
      </n-form-item>
      <n-flex>

        <n-button @click="showModal = false">{{ t('common.cancel') }}</n-button>
        <n-button type="primary" :loading="Boolean(requests.write)" :onClick="submitters.partition">{{ t('common.enter') }}</n-button>
      </n-flex>
    </n-form>

  </n-modal>

  <n-modal v-model:show="showDeleteRecords" preset="dialog" :title="t('topic.deleteRecords')">
    <n-form label-placement="top" style="text-align: left;">
      <n-form-item label="Topic">
        <n-tag type="info">{{ deleteRecordsForm.topic }}</n-tag>
      </n-form-item>
      <n-form-item :label="t('topic.deleteRecordsScope')">
        <n-switch v-model:value="deleteRecordsForm.all" :round="false">
          <template #checked>{{ t('topic.deleteRecordsAll') }}</template>
          <template #unchecked>{{ t('topic.deleteRecordsBefore') }}</template>
        </n-switch>
      </n-form-item>
      <n-form-item v-if="!deleteRecordsForm.all" :label="t('topic.deleteRecordsOffset')">
        <n-input v-model:value="deleteRecordsForm.offset" :input-props="{ inputmode: 'numeric' }" style="width: 260px"/>
      </n-form-item>
      <n-text type="error">{{ t('topic.deleteRecordsWarning') }}</n-text>
    </n-form>
    <template #action>
      <n-button @click="showDeleteRecords = false">{{ t('common.cancel') }}</n-button>
      <n-button type="error" :loading="Boolean(requests.write)" :onClick="submitters.records">{{ t('common.enter') }}</n-button>
    </template>
  </n-modal>

  <n-modal v-model:show="showReassign" preset="dialog" :title="t('topic.reassign')">
    <n-form label-placement="top" style="text-align: left;">
      <n-form-item label="Topic">
        <n-tag type="info">{{ reassignForm.topic }}</n-tag>
      </n-form-item>
      <n-form-item :label="t('topic.reassignJson')">
        <n-input v-model:value="reassignForm.json" type="textarea" :rows="10" style="font-family: monospace"/>
      </n-form-item>
      <n-text depth="3">{{ t('topic.reassignTip') }}</n-text>
    </n-form>
    <template #action>
      <n-button @click="showReassign = false">{{ t('common.cancel') }}</n-button>
      <n-button type="primary" :loading="Boolean(requests.write)" :onClick="submitters.reassign">{{ t('common.enter') }}</n-button>
    </template>
  </n-modal>

</template>
<script setup>
import {computed, h, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, shallowReactive, shallowRef, watch} from "vue";
import emitter, {getConnectName} from "../utils/eventBus";
import {NButton, NDataTable, NDropdown, NIcon, NInput, NModal, NTag, NText, useDialog, useMessage} from 'naive-ui'
import {
  AddFilled,
  AddRoadOutlined,
  DriveFileMoveTwotone,
  LibraryBooksOutlined,
  MoreVertFilled,
  RefreshOutlined,
  SearchOutlined,
  SettingsRound,
} from '@vicons/material'
import {
  createCsvContent,
  download_file,
  getCurrentDateTime,
  refColumns,
  renderIcon,
  renderSelect
} from "../utils/common";
import {
  AlterPartitionReassignments,
  AlterTopicConfig,
  CreatePartitions,
  CreateTopics,
  DeleteRecords,
  DeleteTopic,
  GetGroups,
  GetTopicConfig,
  GetTopicOffsets,
  GetTopics
} from "../../wailsjs/go/service/Service";
import ShowOrEdit from "../common/ShowOrEdit.vue";
import {useI18n} from "vue-i18n";

const {t} = useI18n()
const message = useMessage()
const dialog = useDialog()

const topics = shallowRef([])
const configs = shallowRef([])
const group_data = shallowRef([])
const offsets = shallowReactive(new Map())
const activeTab = ref('Topic')
const selectedGroup = ref(null)
const selectedRowKeys = ref([])
const searchText = ref('')
const configSearchText = ref('')
const activeDetailTopic = ref('')
const activeConfigTopic = ref('')
const configEditEpoch = ref(0)
const topicSorter = shallowRef(null)
const rowKey = row => row.topic
const partitionRowKey = row => row.partition
const configRowKey = row => row.Name
const partitionRows = row => row?.partitions ?? []
const topicByName = name => topics.value.find(row => row.topic === name)
const detailTopicRow = computed(() => topicByName(activeDetailTopic.value))
const filteredTopics = computed(() => searchText.value
    ? topics.value.filter(row => row.topic.includes(searchText.value)) : topics.value)
const data = computed(() => filteredTopics.value.map(source => ({
  ...source, ...offsets.get(source.topic)?.summary, source,
})))
const partitions_data = computed(() => {
  const partitionOffsets = offsets.get(activeDetailTopic.value)?.byPartition
  return [...partitionRows(detailTopicRow.value)].sort((a, b) => a.partition - b.partition)
      .map(partition => ({...partition, ...partitionOffsets?.get(partition.partition)}))
})
const config_data = computed(() => configSearchText.value
    ? configs.value.filter(row => row.Name.includes(configSearchText.value)) : configs.value)

const emptyTopicForm = () => ({topics: [], partitions: '1', replication_factor: '1', configs: ''})
const topic_add = ref(emptyTopicForm())
const showDrawer = ref(false)
const showModal = ref(false)
const addPartitionNum = ref('1')
const showDeleteRecords = ref(false)
const deleteRecordsForm = ref({topic: '', offset: '', all: false})
const showReassign = ref(false)
const reassignForm = ref({topic: '', json: '{}'})
let deleteDialog = null
const submitters = shallowReactive({create: null, partition: null, records: null, reassign: null})
let pageActive = true

const requests = shallowReactive({topics: null, groups: null, config: null, offsets: null, write: null})
const loading = computed(() => Object.values(requests).some(Boolean))

// Switching clusters clears every channel. A superseded reply must not update
// data, report an error, or turn off a newer request's loading indicator.
const runLatest = async (kind, invoke, apply, onError) => {
  const token = requests[kind] = Symbol()
  try {
    const res = await invoke()
    if (requests[kind] !== token) return
    if (res.err) throw new Error(res.err)
    apply(res)
  } catch (e) {
    if (requests[kind] !== token) return
    onError?.()
    message.error(e?.message ?? String(e), {duration: kind === 'write' ? 8000 : 5000})
  } finally {
    if (requests[kind] === token) requests[kind] = null
  }
}

const pageKey = 'kafkaKing:topics:pageKey'
const pagination = ref({
  page: 1,
  pageSize: Number.parseInt(localStorage.getItem(pageKey)) || 10,
  showSizePicker: true,
  pageSizes: [5, 10, 15, 20, 25, 30, 40],
  onUpdatePage: page => { pagination.value.page = page },
  onUpdatePageSize: pageSize => {
    pagination.value.pageSize = pageSize
    pagination.value.page = 1
    localStorage.setItem(pageKey, String(pageSize))
  },
})
const topicPagination = computed(() => ({...pagination.value, itemCount: data.value.length}))
const detailPagination = computed(() => ({pageSize: pagination.value.pageSize}))
const topicColumns = computed(() => refColumns(columns).map(column => column.sorter ? {
  ...column,
  sortOrder: topicSorter.value?.columnKey === column.key ? (topicSorter.value.order || false) : false,
} : column))

const compareValues = (a, b) => {
  if (a == null) return b == null ? 0 : -1
  if (b == null) return 1
  if (typeof a === 'number' && typeof b === 'number') return a - b
  if (typeof a === 'string' && typeof b === 'string') return a.localeCompare(b)
  return 0
}
// Use the same ordered page for rendering and offset requests. With local
// Naive UI sorting, slicing the input array can select a different page.
const pageData = computed(() => {
  const {page, pageSize} = pagination.value
  const sort = topicSorter.value
  const rows = sort?.order ? [...data.value].sort((a, b) => {
    const order = sort.order === 'ascend' ? 1 : -1
    const compare = typeof sort.sorter === 'function'
        ? sort.sorter(a, b) : compareValues(a[sort.columnKey], b[sort.columnKey])
    return order * compare
  }) : data.value
  return rows.slice((page - 1) * pageSize, page * pageSize)
})

const isCurrentListTopic = source => pageActive && activeTab.value === 'Topic' &&
    pageData.value.some(row => row.source === source)
// Bind a confirmation to the particular form instance, not whichever form
// happens to be open when an old button's leave transition finishes.
const bindSubmit = (kind, run) => {
  const submit = () => { if (submitters[kind] === submit) return run() }
  submitters[kind] = submit
}
const closeTopicActions = () => {
  const confirmation = deleteDialog
  deleteDialog = null
  if (confirmation) nextTick(() => confirmation.destroy())
  submitters.partition = submitters.records = submitters.reassign = null
  showDeleteRecords.value = showReassign.value = showModal.value = false
}
const closeCreateDrawer = () => {
  showDrawer.value = false
  submitters.create = null
}
const clearOffsets = () => {
  requests.offsets = null
  offsets.clear()
}
const clearConfig = () => {
  requests.config = null
  configs.value = []
  configEditEpoch.value++
}

const getData = () => runLatest('topics', () => GetTopics(true), res => {
  const oldDetail = detailTopicRow.value
  const oldConfig = topicByName(activeConfigTopic.value)
  closeTopicActions()
  clearOffsets()
  topics.value = [...(res.results ?? [])].sort((a, b) => a.topic.localeCompare(b.topic))
  const lastPage = Math.max(1, Math.ceil(data.value.length / pagination.value.pageSize))
  pagination.value.page = Math.min(pagination.value.page, lastPage)
  const visible = new Set(filteredTopics.value.map(row => row.topic))
  selectedRowKeys.value = selectedRowKeys.value.filter(name => visible.has(name))
  if (!detailTopicRow.value || oldDetail?.ID !== detailTopicRow.value.ID) activeDetailTopic.value = ''
  const config = topicByName(activeConfigTopic.value)
  if (!config || oldConfig?.ID !== config.ID) {
    activeConfigTopic.value = ''
    clearConfig()
  }
})
const getGroups = () => runLatest('groups', GetGroups, res => {
  group_data.value = (res.results ?? []).map(({Group, State, ProtocolType, Coordinator}) => ({
    label: Group, value: Group, State, ProtocolType, Coordinator,
  })).sort((a, b) => a.label.localeCompare(b.label))
  if (selectedGroup.value && !group_data.value.some(group => group.value === selectedGroup.value)) {
    selectedGroup.value = null
  }
})
const refreshData = () => {
  getData()
  getGroups()
}

const selectNode = () => {
  for (const kind in requests) requests[kind] = null
  closeTopicActions()
  clearOffsets()
  clearConfig()
  topics.value = []
  group_data.value = []
  searchText.value = configSearchText.value = ''
  selectedGroup.value = null
  selectedRowKeys.value = []
  activeDetailTopic.value = activeConfigTopic.value = ''
  activeTab.value = 'Topic'
  pagination.value.page = 1
  closeCreateDrawer()
  topic_add.value = emptyTopicForm()
  refreshData()
}

watch(selectedGroup, clearOffsets, {flush: 'sync'})
watch(searchText, () => {
  selectedRowKeys.value = []
  pagination.value.page = 1
}, {flush: 'sync'})
watch(() => [searchText.value, pagination.value.page, pagination.value.pageSize,
  topicSorter.value, activeTab.value, selectedRowKeys.value], () => {
  closeTopicActions()
  requests.offsets = null
}, {flush: 'sync'})
watch([activeTab, configSearchText], () => {
  configEditEpoch.value++
  if (activeTab.value !== 'Topic') closeCreateDrawer()
}, {flush: 'sync'})
onMounted(() => {
  emitter.on('selectNode', selectNode)
  refreshData()
})
onActivated(() => {
  if (!pageActive) {
    pageActive = true
    getGroups()
  }
})
const deactivate = () => {
  pageActive = false
  closeTopicActions()
  closeCreateDrawer()
  requests.offsets = requests.config = null
  configEditEpoch.value++
}
onDeactivated(deactivate)
onBeforeUnmount(() => {
  deactivate()
  emitter.off('selectNode', selectNode)
  for (const kind in requests) requests[kind] = null
})

const downloadAllDataCsv = () => {
  const view = {
    Config: [config_data, config_columns],
    Topic: [data, columns],
    Partition: [partitions_data, partitions_columns],
  }[activeTab.value]
  download_file(createCsvContent(view[0].value, view[1]),
      `${activeTab.value}-${getCurrentDateTime()}.csv`, 'text/csv;charset=utf-8;')
}

const columns = [
  {type: "selection",},
  // {title: 'ID', key: 'ID',  width: 20,},
  {
    title: 'topic', key: 'topic',  width: 80,
    render: (row) => h(NText, {
      type: 'info',
      style: {cursor: 'pointer'},
      onClick: () => handleMenuSelect('viewConfig', row)
    }, {default: () => row['topic']}),
  },
  {
    title: t('topic.partition'), key: 'partition_count',  width: 30,
    render: (row) => h(NText, {
      type: 'info',
      style: {cursor: 'pointer'},
      onClick: () => handleMenuSelect('viewPartition', row)
    }, {default: () => row['partition_count']}),
  },
  {title: t('topic.replication_factor'), key: 'replication_factor',  width: 30},
  {
    title: t('topic.err'),
    key: 'Err',
    width: 40,
    render: (row) => h(NTag, {type: row['Err'] === "" ? "success" : 'error'}, {default: () => row['Err'] === "" ? "health" : row['Err']}),
  },
  {
    title: 'StartOffset',
    key: 'StartOffset',

    width: 50,


  },
  {
    title: 'CommittedOffset',
    key: 'CommittedOffset',

    width: 60,


  },
  {
    title: 'EndOffset',
    key: 'EndOffset',

    width: 50,


  },
  {
    title: t('topic.lag'),
    key: 'lag',
    width: 50,
  },
  {
    title: t('common.action'),
    key: 'actions',
    sorter: false,
    width: 80,  // 调整宽度以适应两个按钮

    render: (row) => {
      const options = [
        {label: t('topic.viewProduce'), key: 'viewProduce'},
        {label: t('topic.viewConsumer'), key: 'viewConsumer'},
        {label: t('topic.viewOffset'), key: 'viewOffset'},
        {label: t('topic.viewConfig'), key: 'viewConfig'},
        {label: t('topic.viewPartition'), key: 'viewPartition'},
        {label: t('topic.deleteRecords'), key: 'deleteRecords'},
        {label: t('topic.reassign'), key: 'reassign'},
        {label: t('topic.deleteTopic'), key: 'deleteTopic'},
      ]
      return h(
          NDropdown,
          {
            trigger: 'click',
            options,
            onSelect: (key) => handleMenuSelect(key, row)
          },
          {
            default: () => h(
                NButton,
                {
                  strong: true,
                  secondary: true,
                },
                {default: () => t('common.action'), icon: () => h(NIcon, null, {default: () => h(MoreVertFilled)})}
            )
          }
      )
    }
  },
]


const partitions_columns = [
  {title: 'ID', key: 'partition',  width: 10},
  {
    title: 'Health',
    key: 'err',
    width: 20,
    render: (row) => h(NTag, {type: row['err'] === "" ? "success" : 'error'}, {default: () => row['err'] === "" ? "health" : row['err']}),
  },
  {
    title: 'StartOffset',
    key: 'StartOffset',
    width: 15,
  },
  {
    title: 'CommittedOffset',
    key: 'CommittedOffset',
    width: 16,
  },
  {
    title: 'EndOffset',
    key: 'EndOffset',
    width: 15,
  },
  {
    title: 'Lag',
    key: 'lag',
    width: 15,
  },
  {title: 'LeaderID', key: 'leader',  width: 15},
  {title: 'LeaderEpoch', key: 'LeaderEpoch',  width: 15},
  {title: 'Replicas', key: 'replicas',  width: 15},
  {title: 'ISR', key: 'isr',  width: 15},
  {title: 'ErrorReplicas', key: 'OfflineReplicas',  width: 15},
]

const config_columns = [
  {title: 'Name', key: 'Name',  width: 100},
  {
    title: t('node.value'), key: 'Value',  width: 140,
    render: (row) => {
      const topic = activeConfigTopic.value
      const editEpoch = configEditEpoch.value
      return h(ShowOrEdit, {
        key: editEpoch,
        value: row.Value,
        onUpdateValue: value => alterTopicConfig(row, topic, editEpoch, value),
      })
    }
  },
  {title: t('node.source'), key: 'Source',  width: 50, },
  {
    title: t('node.sensitive'),
    key: 'Sensitive',
    width: 20,
    sorter: (row1, row2) => Number(row1['Sensitive']) - Number(row2['Sensitive']),
    render: (row) => h(NTag, {type: row['Sensitive'] === true ? "error" : "info"}, {default: () => row['Sensitive'] === true ? "yes" : "no"}),
  },

]


const getTopicConfig = topic => {
  if (!topic || topic !== activeConfigTopic.value) return
  return runLatest('config', () => GetTopicConfig(topic), res => {
    configs.value = [...(res.results ?? [])].sort((a, b) => a.Name.localeCompare(b.Name))
    configEditEpoch.value++
  }, clearConfig)
}

const viewConfig = source => {
  if (source.topic !== activeConfigTopic.value) {
    clearConfig()
    activeConfigTopic.value = source.topic
    configSearchText.value = ''
  }
  activeTab.value = 'Config'
  return getTopicConfig(source.topic)
}
const viewPartition = source => {
  activeDetailTopic.value = source.topic
  activeTab.value = 'Partition'
}
const openClient = (source, menu) => {
  const connection = getConnectName()
  if (connection) localStorage.setItem(`kafkaKing:${menu}:topic:${connection}`, source.topic)
  emitter.emit('menu_select', menu)
}
const handleMenuSelect = (key, row) => {
  const source = row.source
  if (!isCurrentListTopic(source)) return
  const actions = {
    viewProduce: source => openClient(source, 'producer'),
    viewConsumer: source => openClient(source, 'consumer'),
    viewOffset: source => getOffsets([source.topic]),
    viewConfig,
    viewPartition,
    deleteRecords: openDeleteRecords,
    reassign: openReassign,
    deleteTopic: confirmDelete,
  }
  return actions[key]?.(source)
}

const isOffset = value => Number.isSafeInteger(value) && value >= 0
// Keep the literal text until submit. NInputNumber may round or clamp on blur.
const parseInteger = (text, min = 0, max = Number.MAX_SAFE_INTEGER) => {
  if (!/^\d+$/.test(text?.trim() ?? '')) return null
  const value = Number(text)
  return Number.isSafeInteger(value) && value >= min && value <= max ? value : null
}
const offsetsForTopic = (map, topic) => map && Object.prototype.hasOwnProperty.call(map, topic) ? map[topic] : null
const readAt = (partitions, id) => {
  const at = partitions?.[id]?.At
  return isOffset(at) ? at : null
}
const sumOffsets = (partitions, key) => {
  if (!partitions.length || partitions.some(row => row[key] == null)) return null
  const total = partitions.reduce((sum, row) => sum + row[key], 0)
  return isOffset(total) ? total : null
}
const getOffsets = names => {
  if (!names.length) return // Passing [] to ListOffsets queries the entire cluster.
  const group = selectedGroup.value
  if (!group) {
    message.warning(t('message.selectGroupFirst'))
    return
  }
  return runLatest('offsets', () => GetTopicOffsets(names, group), ({result}) => {
    for (const name of names) {
      const starts = offsetsForTopic(result?.start_map, name)
      const ends = offsetsForTopic(result?.end_map, name)
      const commits = offsetsForTopic(result?.commit_map, name)
      const partitions = new Set(partitionRows(topicByName(name)).map(row => row.partition))
      // Include newly added partitions if the offset lookup saw them before
      // our topic metadata was refreshed. Offset-fetch errors can use id -1.
      for (const source of [starts, ends]) {
        for (const id of Object.keys(source ?? {})) {
          const partition = Number(id)
          if (isOffset(partition)) partitions.add(partition)
        }
      }
      const byPartition = new Map([...partitions].map(partition => {
        const StartOffset = readAt(starts, partition)
        const EndOffset = readAt(ends, partition)
        const CommittedOffset = readAt(commits, partition)
        // Kafka uses -1 for a missing commit. It is not offset zero. Clamp
        // per partition so a commit beyond the end can't hide another's lag.
        const lag = EndOffset == null || CommittedOffset == null ? null : Math.max(0, EndOffset - CommittedOffset)
        return [partition, {StartOffset, EndOffset, CommittedOffset, lag}]
      }))
      const partitionOffsets = [...byPartition.values()]
      const summary = Object.fromEntries(['StartOffset', 'EndOffset', 'CommittedOffset', 'lag']
          .map(key => [key, sumOffsets(partitionOffsets, key)]))
      offsets.set(name, {byPartition, summary})
    }
  }, () => { for (const name of names) offsets.delete(name) })
}
const getTopicsOffsets = () => {
  if (!pageActive || activeTab.value !== 'Topic') return
  const checked = new Set(selectedRowKeys.value)
  const rows = checked.size ? data.value.filter(row => checked.has(row.topic)) : pageData.value
  return getOffsets(rows.map(row => row.topic))
}
const getPartitionOffsets = () => {
  if (pageActive && activeTab.value === 'Partition' && detailTopicRow.value) {
    return getOffsets([detailTopicRow.value.topic])
  }
}

const refreshAfterWrite = (notify = false) => {
  clearOffsets()
  getData()
  if (notify) emitter.emit('refreshTopic')
}
const confirmDelete = source => {
  if (requests.write) return
  closeTopicActions()
  let confirmed = false
  const cancel = () => { if (deleteDialog === confirmation) deleteDialog = null }
  const confirmation = dialog.warning({
    title: t('common.delete'),
    content: `${t('common.deleteOk')} Topic: ${source.topic}`,
    positiveText: t('common.enter'),
    negativeText: t('common.cancel'),
    onNegativeClick: cancel,
    onClose: cancel,
    onEsc: cancel,
    onMaskClick: cancel,
    onAfterLeave: cancel,
    onPositiveClick: () => {
      if (confirmed || deleteDialog !== confirmation || !isCurrentListTopic(source) || requests.write) return
      confirmed = true
      return runLatest('write', () => DeleteTopic([source.topic]), () => {
        message.success(t('common.deleteFinish'))
        refreshAfterWrite(true)
      })
    },
  })
  deleteDialog = confirmation
}

const parseObject = text => {
  try {
    const value = JSON.parse(text)
    return value !== null && typeof value === 'object' && !Array.isArray(value) ? value : null
  } catch {
    return null
  }
}
const invalidInput = () => message.error(t('message.mustFill'), {duration: 5000})
const invalidJson = () => message.error(t('topic.reassignInvalidJson'), {duration: 5000})

const openAddTopic = () => {
  if (!pageActive || activeTab.value !== 'Topic' || requests.write) return
  bindSubmit('create', addTopic)
  showDrawer.value = true
}
const addTopic = () => {
  if (!pageActive || activeTab.value !== 'Topic' || !showDrawer.value || requests.write) return
  const {topics: names, partitions, replication_factor, configs: text} = topic_add.value
  const partitionCount = parseInteger(partitions, 1, 2147483647)
  const replicas = parseInteger(replication_factor, 1, 32767)
  if (!names.length || names.some(name => !name.trim()) || partitionCount === null || replicas === null) return invalidInput()
  const config = text?.trim() ? parseObject(text) : {}
  if (!config || Object.values(config).some(value => typeof value !== 'string')) return invalidJson()
  return runLatest('write', () => CreateTopics([...names], partitionCount, replicas, config), () => {
    message.success(t('message.addOk'))
    closeCreateDrawer()
    topic_add.value.topics = []
    refreshAfterWrite(true)
  })
}

const openAddPartition = () => {
  if (!pageActive || activeTab.value !== 'Partition' || !detailTopicRow.value || requests.write) return
  const source = detailTopicRow.value
  bindSubmit('partition', () => addTopicPartition(source))
  addPartitionNum.value = '1'
  showModal.value = true
}
const addTopicPartition = source => {
  if (!pageActive || activeTab.value !== 'Partition' || !showModal.value ||
      detailTopicRow.value !== source || requests.write) return
  const topic = source.topic
  const count = parseInteger(addPartitionNum.value, 1, 2147483647)
  if (count === null) return invalidInput()
  return runLatest('write', () => CreatePartitions([topic], count), () => {
    message.success(t('message.addOk'))
    showModal.value = false
    refreshAfterWrite(true)
  })
}

const alterTopicConfig = (row, topic, editEpoch, value) => {
  if (!pageActive || activeTab.value !== 'Config' || topic !== activeConfigTopic.value ||
      editEpoch !== configEditEpoch.value || !config_data.value.includes(row) || requests.config || requests.write) return
  return runLatest('write', () => AlterTopicConfig(topic, row.Name, value), () => {
    message.success(t('message.editOk'))
    if (topic === activeConfigTopic.value) getTopicConfig(topic)
  })
}

const openDeleteRecords = source => {
  if (requests.write) return
  closeTopicActions()
  bindSubmit('records', () => doDeleteRecords(source))
  deleteRecordsForm.value = {topic: source.topic, offset: '', all: false}
  showDeleteRecords.value = true
}
const doDeleteRecords = source => {
  if (!showDeleteRecords.value || !isCurrentListTopic(source) || requests.write) return
  const {all, offset} = deleteRecordsForm.value
  const value = all ? -1 : parseInteger(offset)
  if (value === null) return invalidInput()
  return runLatest('write', () => DeleteRecords(source.topic, [], value), () => {
    message.success(t('topic.deleteRecordsDone'))
    showDeleteRecords.value = false
    refreshAfterWrite()
  })
}

const openReassign = source => {
  if (requests.write) return
  closeTopicActions()
  bindSubmit('reassign', () => doReassign(source))
  const prefilled = Object.fromEntries(partitionRows(source).filter(p => p.replicas?.length)
      .map(p => [p.partition, p.replicas]))
  reassignForm.value = {topic: source.topic, json: JSON.stringify(prefilled, null, 2)}
  showReassign.value = true
}
const doReassign = source => {
  if (!showReassign.value || !isCurrentListTopic(source) || requests.write) return
  const assignments = parseObject(reassignForm.value.json)
  const validPartitions = new Set(partitionRows(source).map(p => String(p.partition)))
  if (!assignments || !Object.keys(assignments).length || Object.entries(assignments).some(([p, replicas]) =>
      !validPartitions.has(p) || (replicas !== null && (!Array.isArray(replicas) ||
          replicas.some(id => !isOffset(id) || id > 2147483647) || new Set(replicas).size !== replicas.length)))) {
    return invalidJson()
  }
  return runLatest('write', () => AlterPartitionReassignments(source.topic, assignments), () => {
    message.success(t('topic.reassignDone'))
    showReassign.value = false
    refreshAfterWrite()
  })
}
</script>


<style scoped>

</style>