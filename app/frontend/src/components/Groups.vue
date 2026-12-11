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
      <h2>{{ t('group.title') }}</h2>
      <n-button @click="getData" text :render-icon="renderIcon(RefreshOutlined)">{{ t('common.refresh') }}</n-button>
      <n-text>{{ t('common.count') }}：{{ group_data ? group_data.length : 0 }}</n-text>
      <n-button @click="downloadAllDataCsv" :render-icon="renderIcon(DriveFileMoveTwotone)">{{ t('common.csv') }}
      </n-button>
    </n-flex>
    <n-input v-model:value="searchText" clearable placeholder="search" style="max-width: 20%"/>

    <n-spin :show="loading" :description="t('common.connecting')">
      <n-data-table
          :columns="refColumns(columns)"
          :data="filter_data"
          :row-key="rowKey"
          size="small"
          :bordered="false"
          striped
          :pagination="pagination"
      />
    </n-spin>
  </n-flex>

  <n-modal v-model:show="showReset" preset="dialog" :title="t('group.resetTitle')">
    <n-form label-placement="top" style="text-align: left;">
      <n-form-item label="Group">
        <n-tag type="info">{{ resetForm.group }}</n-tag>
      </n-form-item>
      <n-form-item :label="t('group.resetStrategy')">
        <n-select v-model:value="resetForm.strategy" :options="resetStrategyOptions" style="width: 260px"/>
      </n-form-item>
      <n-form-item v-if="resetForm.strategy === 'timestamp'" :label="t('consumer.startTimestamp')">
        <n-date-picker v-model:value="resetForm.timestamp" type="datetime" style="width: 260px"/>
      </n-form-item>
      <n-form-item v-if="resetForm.strategy === 'absolute'" :label="t('group.resetOffsetValue')">
        <n-input v-model:value="resetForm.offset" :input-props="{ inputmode: 'numeric' }" style="width: 260px"/>
      </n-form-item>
      <n-form-item :label="t('group.resetTopics')">
        <n-dynamic-tags v-model:value="resetForm.topics"/>
      </n-form-item>
      <n-text depth="3">{{ t('group.resetTip') }}</n-text>
    </n-form>
    <template #action>
      <n-button @click="showReset = false">{{ t('common.cancel') }}</n-button>
      <n-button type="warning" :loading="Boolean(requests.write)" :onClick="submitReset">{{ t('common.enter') }}</n-button>
    </template>
  </n-modal>

  <n-drawer v-model:show="showDrawer" :width="800">
    <n-drawer-content :title="`${t('group.member')} — ${memberGroup}`">
      <n-data-table
          :columns="refColumns(members_columns)"
          :data="members_data"
          :row-key="memberRowKey"
          :bordered="false"
          :pagination="{ defaultPageSize: 10 }"
      />
    </n-drawer-content>
  </n-drawer>

</template>
<script setup>
import {computed, h, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, shallowReactive, shallowRef, watch} from "vue";
import emitter from "../utils/eventBus";
import {NButton, NButtonGroup, NDataTable, NIcon, NInput, NModal, NDatePicker, NSelect, NTag, NText, useDialog, useMessage} from 'naive-ui'
import {createCsvContent, download_file, refColumns, renderIcon} from "../utils/common";
import {DeleteForeverTwotone, DriveFileMoveTwotone, RefreshOutlined, SettingsTwotone, RestoreOutlined} from "@vicons/material";
import {DeleteGroup, GetGroupMembers, GetGroups, ResetGroupOffsets} from "../../wailsjs/go/service/Service";
import {useI18n} from "vue-i18n";

const {t} = useI18n()
const message = useMessage()
const dialog = useDialog()

const group_data = shallowRef([])
const members_data = shallowRef([])
const memberGroup = ref('')
const showDrawer = ref(false)
const searchText = ref(null)
const showReset = ref(false)
const resetForm = ref({group: '', strategy: 'end', timestamp: null, offset: '', topics: []})
const rowKey = row => row.Group
const memberRowKey = row => row.MemberID
const submitReset = shallowRef(null)
let deleteDialog = null
let pageActive = true

const filter_data = computed(() => {
  const query = searchText.value?.toLowerCase()
  return query ? group_data.value.filter(row => Object.values(row).some(value =>
      String(value).toLowerCase().includes(query))) : group_data.value
})

const requests = shallowReactive({groups: null, members: null, write: null})
const loading = computed(() => Object.values(requests).some(Boolean))

// The bridge uses the selected cluster. Only the current request in each
// channel may update the view, show a toast, or clear that channel's spinner.
const runLatest = async (kind, invoke, apply) => {
  const token = requests[kind] = Symbol()
  try {
    const res = await invoke()
    if (requests[kind] !== token) return
    if (res.err) throw new Error(res.err)
    apply(res)
  } catch (e) {
    if (requests[kind] === token) message.error(e?.message ?? String(e), {duration: kind === 'write' ? 8000 : 5000})
  } finally {
    if (requests[kind] === token) requests[kind] = null
  }
}

const pagination = ref({
  page: 1,
  pageSize: 10,
  showSizePicker: true,
  pageSizes: [5, 10, 20, 30, 40],
  onUpdatePage: page => { pagination.value.page = page },
  onUpdatePageSize: pageSize => {
    pagination.value.pageSize = pageSize
    pagination.value.page = 1
  },
})

const isCurrentGroup = row => pageActive && filter_data.value.includes(row)
const closeActions = () => {
  const confirmation = deleteDialog
  deleteDialog = null
  // DialogProvider attaches its destroy target at render time.
  if (confirmation) nextTick(() => confirmation.destroy())
  submitReset.value = null
  showReset.value = false
  requests.members = null
  showDrawer.value = false
  memberGroup.value = ''
  members_data.value = []
}

const getData = () => runLatest('groups', GetGroups, res => {
  closeActions()
  group_data.value = [...(res.results ?? [])].sort((a, b) => a.Group.localeCompare(b.Group))
  const lastPage = Math.max(1, Math.ceil(filter_data.value.length / pagination.value.pageSize))
  pagination.value.page = Math.min(pagination.value.page, lastPage)
})

const getMembers = row => {
  if (!isCurrentGroup(row)) return
  const group = row.Group
  showDrawer.value = false
  members_data.value = []
  return runLatest('members', () => GetGroupMembers([group]), res => {
    const detail = res.results?.find(item => item.Group === group)
    if (!detail) {
      message.warning(t('message.noMemberFound'))
      return
    }
    memberGroup.value = group
    members_data.value = detail.Members ?? []
    showDrawer.value = true
  })
}

const selectNode = () => {
  closeActions()
  requests.groups = requests.write = null
  group_data.value = []
  searchText.value = null
  pagination.value.page = 1
  getData()
}

watch(searchText, () => {
  closeActions()
  pagination.value.page = 1
}, {flush: 'sync'})
watch(() => [pagination.value.page, pagination.value.pageSize], closeActions, {flush: 'sync'})
onMounted(() => {
  emitter.on('selectNode', selectNode)
  getData()
})
onActivated(() => { pageActive = true })
onDeactivated(() => {
  pageActive = false
  closeActions()
})
onBeforeUnmount(() => {
  pageActive = false
  emitter.off('selectNode', selectNode)
  closeActions()
  requests.groups = requests.write = null
})

const downloadAllDataCsv = () => {
  download_file(createCsvContent(group_data.value, columns), 'kafka-group.csv', 'text/csv;charset=utf-8;')
}

const columns = [
  {title: 'Group', key: 'Group', width: 60},
  {
    title: 'Coordinator', key: 'Coordinator', width: 20,
    render: (row) => h(NTag, {type: "info"}, {default: () => row['Coordinator']}),
  },
  {
    title: 'State', key: 'State', width: 20,
    render: (row) => h(NTag, {type: "success"}, {default: () => row['State'] || 'unknown'}),
  },
  {
    title: 'ProtocolType',
    key: 'ProtocolType',
    width: 20,
  },
  {
    title: t('common.action'),
    key: 'actions',
    width: 80,  // 调整宽度以适应两个按钮
    render: (row) => h(
        NButtonGroup,
        {
          vertical: false,
        },
        {
          default: () => [
            h(
                NButton,
                {
                  strong: true,
                  secondary: true,
                  onClick: () => getMembers(row)
                },
                {default: () => t('group.member'), icon: () => h(NIcon, null, {default: () => h(SettingsTwotone)})}
            ),
            h(
                NButton,
                {
                  strong: true,
                  secondary: true,
                  type: 'warning',
                  disabled: Boolean(requests.write),
                  onClick: () => openReset(row)
                },
                {
                  default: () => t('group.resetOffset'),
                  icon: () => h(NIcon, null, {default: () => h(RestoreOutlined)})
                }
            ),
            h(
                NButton,
                {
                  strong: true,
                  secondary: true,
                  type: 'error',
                  disabled: Boolean(requests.write),
                  onClick: () => confirmDelete(row)
                },
                {default: () => t('common.delete'), icon: () => h(NIcon, null, {default: () => h(DeleteForeverTwotone)})}
            ),
          ]
        }
    )
  },
]

const members_columns = [
  {title: 'MemberID', key: 'MemberID', width: 20},
  {title: 'InstanceID', key: 'InstanceID', width: 20},
  {title: 'ClientID', key: 'ClientID', width: 20},
  {title: 'ClientHost', key: 'ClientHost', width: 20},
  {
    title: 'Assigned Topic & Partition',
    key: 'TPs',
    width: 60,
    render(row) {
      const tps = row.TPs;
      if (!tps || Object.keys(tps).length === 0) {
        return h(NText, {depth: 3}, {default: () => 'N/A'});
      }
      const tags = Object.entries(tps).map(([topic, partitions]) => {
        return h(
            NTag,
            {type: 'info', style: {marginRight: '6px', marginBottom: '6px'}},
            {default: () => `${topic}: ${partitions?.join(', ') ?? ''}`}
        );
      });
      return h('div', {style: {display: 'flex', flexWrap: 'wrap'}}, tags);
    }
  }
]

const confirmDelete = row => {
  if (!isCurrentGroup(row) || requests.write) return
  closeActions()
  let confirmed = false
  const cancel = () => { if (deleteDialog === confirmation) deleteDialog = null }
  const confirmation = dialog.warning({
    title: t('common.delete'),
    content: `${t('common.deleteOk')} Group: ${row.Group}`,
    positiveText: t('common.enter'),
    negativeText: t('common.cancel'),
    onNegativeClick: cancel,
    onClose: cancel,
    onEsc: cancel,
    onMaskClick: cancel,
    onAfterLeave: cancel,
    onPositiveClick: () => {
      if (confirmed || deleteDialog !== confirmation || !isCurrentGroup(row) || requests.write) return
      confirmed = true
      return runLatest('write', () => DeleteGroup(row.Group), () => {
        message.success(t('common.deleteFinish'))
        getData()
      })
    },
  })
  deleteDialog = confirmation
}

// ---- 重置消费组 Offset ----
const resetStrategyOptions = [
  {label: () => t('group.resetToEnd'), value: 'end'},
  {label: () => t('group.resetToStart'), value: 'start'},
  {label: () => t('group.resetToTimestamp'), value: 'timestamp'},
  {label: () => t('group.resetToAbsolute'), value: 'absolute'},
]

const openReset = row => {
  if (!isCurrentGroup(row) || requests.write) return
  closeActions()
  resetForm.value = {group: row.Group, strategy: 'end', timestamp: null, offset: '', topics: []}
  const form = resetForm.value
  submitReset.value = () => doReset(row, form)
  showReset.value = true
}

const doReset = (row, form) => {
  if (!showReset.value || resetForm.value !== form || !isCurrentGroup(row) || requests.write) return
  const {strategy, timestamp, offset, topics} = form
  let value = 0
  if (strategy === 'timestamp') {
    if (!Number.isSafeInteger(timestamp) || timestamp <= 0) {
      message.error(t('group.needTimestamp'), {duration: 5000})
      return
    }
    value = timestamp
  } else if (strategy === 'absolute') {
    // NInputNumber would normalize an out-of-range value on blur.
    value = Number(offset)
    if (!/^\d+$/.test(offset?.trim() ?? '') || !Number.isSafeInteger(value)) {
      message.error(t('message.mustFill'), {duration: 5000})
      return
    }
  }
  if (topics.some(topic => !topic.trim())) {
    message.error(t('message.mustFill'), {duration: 5000})
    return
  }
  return runLatest('write', () => ResetGroupOffsets(row.Group, [...topics], strategy, value), res => {
    const count = res.result?.offsets?.length ?? 0
    message.success(t('group.resetDone', {count}))
    showReset.value = false
    submitReset.value = null
  })
}
</script>


<style scoped>

</style>