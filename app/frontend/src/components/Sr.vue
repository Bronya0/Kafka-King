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
      <h2>{{ t('sr.title') }}</h2>
      <n-tag :type="connected ? 'success' : 'warning'" size="small">
        {{ connected ? t('sr.connected') : t('sr.notConnected') }}
      </n-tag>
      <n-text v-if="connected" depth="3">{{ srUrl }}</n-text>
    </n-flex>

    <!-- 连接配置 -->
    <n-form :disabled="restoring" inline label-placement="top" label-width="auto" style="text-align: left;">
      <n-form-item label="URL" path="url">
        <n-input v-model:value="srForm.url" placeholder="http://localhost:8081" style="width: 260px"/>
      </n-form-item>
      <n-form-item :label="t('sr.user')" path="user">
        <n-input v-model:value="srForm.user" :placeholder="t('sr.userOptional')" style="width: 140px"/>
      </n-form-item>
      <n-form-item :label="t('sr.password')" path="pass">
        <n-input v-model:value="srForm.pass" type="password" :placeholder="t('sr.passwordOptional')" style="width: 140px"/>
      </n-form-item>
      <n-form-item :label="t('conn.skipTLSVerify')" path="skip_tls">
        <n-switch v-model:value="srForm.skip_tls" :round="false" checked-value="true" unchecked-value="false"/>
      </n-form-item>
      <n-form-item>
        <n-button type="primary" :loading="restoring || connecting" :disabled="restoring || mutating" @click="connectSR" :render-icon="renderIcon(LinkOutlined)">
          {{ t('sr.connect') }}
        </n-button>
      </n-form-item>
    </n-form>

    <!-- Subjects 列表 -->
    <n-flex align="center">
      <n-button @click="getSubjects" :disabled="!connected || connecting" :render-icon="renderIcon(RefreshOutlined)">
        {{ t('common.refresh') }}
      </n-button>
      <n-text>{{ t('common.count') }}：{{ subjects.length }}</n-text>
    </n-flex>

    <n-data-table
        :columns="columns"
        :data="subjects"
        size="small"
        :bordered="false"
        striped
        :pagination="pagination"
    />
  </n-flex>

  <n-modal v-model:show="showCompatibility" preset="dialog" :title="t('sr.setCompatibility')"
           :closable="!mutating" :mask-closable="!mutating" :close-on-esc="!mutating">
    <n-flex vertical>
      <n-text>{{ compatibilitySubject }} — {{ currentCompatibility }}</n-text>
      <n-select v-model:value="nextCompatibility" :options="compatOptions" :disabled="mutating"/>
    </n-flex>
    <template #action>
      <n-button :disabled="mutating" @click="showCompatibility = false">{{ t('common.cancel') }}</n-button>
      <n-button type="primary" :loading="mutating" :disabled="!nextCompatibility" @click="saveCompatibility">
        {{ t('common.enter') }}
      </n-button>
    </template>
  </n-modal>

  <!-- 版本抽屉 -->
  <n-drawer v-model:show="showDrawer" :width="720">
    <n-drawer-content :title="`${activeSubject} — ${t('sr.versions')}`">
      <n-flex align="center" style="margin-bottom: 12px">
        <n-select v-model:value="activeVersion" :options="versionOptions" style="width: 160px"
                  :placeholder="t('sr.selectVersion')"/>
        <n-button :disabled="activeVersion === null" @click="loadSchema" :render-icon="renderIcon(RefreshOutlined)">
          {{ t('common.read') }}
        </n-button>
        <n-popconfirm @positive-click="deleteVersion">
          <template #trigger>
            <n-button type="error" secondary :disabled="activeVersion === null">{{ t('sr.deleteVersion') }}</n-button>
          </template>
          {{ t('common.deleteOk') }}
        </n-popconfirm>
      </n-flex>

      <n-descriptions v-if="schemaInfo" :column="3" size="small" bordered style="margin-bottom: 12px">
        <n-descriptions-item label="ID">{{ schemaInfo.id }}</n-descriptions-item>
        <n-descriptions-item label="Version">{{ schemaInfo.version }}</n-descriptions-item>
        <n-descriptions-item label="Type">{{ schemaInfo.type || 'AVRO' }}</n-descriptions-item>
      </n-descriptions>

      <n-input
          v-if="schemaInfo"
          :value="formatSchema"
          type="textarea"
          readonly
          :rows="20"
          style="font-family: monospace"
      />
    </n-drawer-content>
  </n-drawer>
</template>

<script setup>
import {computed, h, inject, onMounted, onUnmounted, ref, watch} from "vue"
import {NButton, NButtonGroup, NDataTable, NIcon, NPopconfirm, NTag, NText, useMessage} from 'naive-ui'
import {
  DeleteForeverTwotone,
  LinkOutlined,
  MoreVertFilled,
  RefreshOutlined,
  VisibilityOutlined,
} from "@vicons/material"
import {refColumns, renderIcon} from "../utils/common"
import {useI18n} from "vue-i18n"
import {
  DeleteSRSchemaVersion,
  DeleteSRSubject,
  GetSRSchema,
  GetSRStatus,
  GetSRSubjects,
  GetSRSubjectVersions,
  SetSRCompatibility,
  SetSchemaRegistry,
} from "../../wailsjs/go/service/Service"
import {GetConfig, SaveSchemaRegistry} from "../../wailsjs/go/config/AppConfig"

const {t} = useI18n()
const message = useMessage()
const schemaRegistryReady = inject('schemaRegistryReady', async () => {})

const connected = ref(false)
const srUrl = ref('')
const connecting = ref(false)
const restoring = ref(true)
const srForm = ref({url: '', user: '', pass: '', skip_tls: 'false'})

const subjects = ref([])
const mutating = ref(false)
const showCompatibility = ref(false)
const compatibilitySubject = ref('')
const currentCompatibility = ref('')
const nextCompatibility = ref(null)
let registryVersion = 0
let subjectsRead = 0
let versionsRead = 0
let schemaRead = 0
const showDrawer = ref(false)
const activeSubject = ref('')
const activeVersion = ref(null)
const versions = ref([])
const schemaInfo = ref(null)

const pagination = ref({
  page: 1,
  pageSize: 10,
  showSizePicker: true,
  pageSizes: [5, 10, 20, 40],
  onChange: (page) => { pagination.value.page = page },
  onUpdatePageSize: (pageSize) => {
    pagination.value.pageSize = pageSize
    pagination.value.page = 1
  },
})

const versionOptions = computed(() => versions.value.map(v => ({label: `v${v}`, value: v})))

const formatSchema = computed(() => {
  if (!schemaInfo.value) return ''
  try {
    return JSON.stringify(JSON.parse(schemaInfo.value.schema), null, 2)
  } catch (_) {
    return schemaInfo.value.schema
  }
})

const compatOptions = [
  'NONE', 'BACKWARD', 'BACKWARD_TRANSITIVE', 'FORWARD', 'FORWARD_TRANSITIVE', 'FULL', 'FULL_TRANSITIVE',
].map(level => ({label: level, value: level}))
const ready = () => connected.value && !connecting.value && !restoring.value
const currentSubject = row => ready() && subjects.value.includes(row)

watch(activeVersion, () => {
  ++schemaRead
  schemaInfo.value = null
}, {flush: 'sync'})

const loadVersions = async subject => {
  const version = registryVersion
  const request = ++versionsRead
  ++schemaRead
  showDrawer.value = false
  activeSubject.value = ''
  activeVersion.value = null
  versions.value = []
  try {
    const res = await GetSRSubjectVersions(subject)
    if (version !== registryVersion || request !== versionsRead) return
    if (res.err) throw new Error(res.err)
    activeSubject.value = subject
    versions.value = res.result.versions || []
    activeVersion.value = versions.value.at(-1) ?? null
    showDrawer.value = true
    if (activeVersion.value !== null) await loadSchema()
  } catch (error) {
    if (version === registryVersion && request === versionsRead) message.error(error?.message ?? String(error), {duration: 5000})
  }
}

const viewVersions = row => { if (currentSubject(row)) return loadVersions(row.subject) }

const loadSchema = async () => {
  const {value: subject} = activeSubject
  const {value: active} = activeVersion
  if (!ready() || !subject || active === null) return
  const version = registryVersion
  const request = ++schemaRead
  schemaInfo.value = null
  try {
    const res = await GetSRSchema(subject, active)
    if (version !== registryVersion || request !== schemaRead) return
    if (res.err) throw new Error(res.err)
    schemaInfo.value = res.result
  } catch (error) {
    if (version === registryVersion && request === schemaRead) message.error(error?.message ?? String(error), {duration: 5000})
  }
}

const mutateRegistry = async (operation, successKey, after = () => {}) => {
  if (!ready() || mutating.value) return false
  const version = registryVersion
  mutating.value = true
  try {
    const res = await operation()
    if (version !== registryVersion) return false
    if (res.err) throw new Error(res.err)
    message.success(t(successKey))
    await after()
    await getSubjects()
    return true
  } catch (error) {
    if (version === registryVersion) message.error(error?.message ?? String(error), {duration: 5000})
    return false
  } finally {
    if (version === registryVersion) mutating.value = false
  }
}

const deleteVersion = () => {
  const subject = activeSubject.value
  const version = activeVersion.value
  if (!showDrawer.value || !subject || version === null) return false
  return mutateRegistry(() => DeleteSRSchemaVersion(subject, version), 'common.deleteFinish', () => loadVersions(subject))
}

const deleteSubject = row => {
  if (!currentSubject(row)) return false
  return mutateRegistry(() => DeleteSRSubject(row.subject, false), 'common.deleteFinish')
}

const editCompatibility = row => {
  if (!currentSubject(row) || mutating.value) return
  compatibilitySubject.value = row.subject
  currentCompatibility.value = row.compatibility || 'N/A'
  nextCompatibility.value = null // Displaying the effective/inherited value is not consent to write it back.
  showCompatibility.value = true
}

const saveCompatibility = () => {
  const subject = compatibilitySubject.value
  const level = nextCompatibility.value
  if (!showCompatibility.value || !subject || !compatOptions.some(o => o.value === level)) return false
  return mutateRegistry(() => SetSRCompatibility(subject, level), 'message.editOk', () => { showCompatibility.value = false })
}

const columns = [
  {title: 'Subject', key: 'subject', width: 100},
  {title: t('sr.versions'), key: 'version_count', width: 30},
  {
    title: t('sr.compatibility'), key: 'compatibility', width: 40,
    render: (row) => h(NTag, {type: 'info'}, {default: () => row.compatibility || 'N/A'}),
  },
  {
    title: t('common.action'),
    key: 'actions',
    width: 80,
    render: (row) => h(
        NButtonGroup,
        {vertical: false},
        {
          default: () => [
            h(NButton, {
              strong: true, secondary: true,
              onClick: () => viewVersions(row),
            }, {default: () => t('sr.versions'), icon: () => h(NIcon, null, {default: () => h(VisibilityOutlined)})}),
            h(NPopconfirm, {
              onPositiveClick: () => deleteSubject(row),
            }, {
              trigger: () => h(NButton, {strong: true, secondary: true, type: 'error'},
                  {default: () => t('common.delete'), icon: () => h(NIcon, null, {default: () => h(DeleteForeverTwotone)})}),
              default: () => `${t('common.deleteOk')} ${row.subject}?`,
            }),
          ],
        },
    ),
  },
  {
    title: t('sr.setCompatibility'),
    key: 'setCompat',
    width: 60,
    render: (row) => h(NButton, {
      strong: true, secondary: true,
      onClick: () => editCompatibility(row),
    }, {default: () => t('sr.setCompatibility'), icon: () => h(NIcon, null, {default: () => h(MoreVertFilled)})}),
  },
]

const getSubjects = async () => {
  const version = registryVersion
  const request = ++subjectsRead
  try {
    const res = await GetSRSubjects()
    if (version !== registryVersion || request !== subjectsRead) return
    if (res.err) throw new Error(res.err)
    subjects.value = (res.results || []).sort((a, b) => a.subject.localeCompare(b.subject))
  } catch (error) {
    if (version === registryVersion && request === subjectsRead) message.error(error?.message ?? String(error), {duration: 5000})
  }
}

const connectSR = async () => {
  if (restoring.value || connecting.value || mutating.value) return

  const settings = {...srForm.value, url: srForm.value.url?.trim() || ''}
  if (!settings.url) {
    message.error(t('sr.urlRequired'), {duration: 5000})
    return
  }
  ++registryVersion
  connecting.value = true
  showCompatibility.value = showDrawer.value = false
  activeSubject.value = ''
  activeVersion.value = null
  try {
    const res = await SetSchemaRegistry(settings.url, settings.user, settings.pass, settings.skip_tls === 'true')
    if (res.err) {
      message.error(res.err, {duration: 5000})
      return
    }

    // The old Registry's subjects cannot be acted on through the newly connected client.
    subjects.value = []
    // A live connection and saving it for the next startup can succeed independently.
    let saveError
    try {
      saveError = await SaveSchemaRegistry(settings)
    } catch (error) {
      saveError = error?.message ?? String(error)
    }
    if (saveError) message.error(`${t('message.saveErr')}：${saveError}`, {duration: 5000})

    await refreshStatus()
    if (connected.value) await getSubjects()
    if (!saveError) message.success(t('message.connectSuccess'))
  } catch (error) {
    message.error(error?.message ?? String(error), {duration: 5000})
  } finally {
    connecting.value = false
  }
}

const refreshStatus = async () => {
  const res = await GetSRStatus()
  if (res.err) throw new Error(res.err)
  connected.value = res.result.connected
  srUrl.value = res.result.url || ''
}

onMounted(async () => {
  try {
    await schemaRegistryReady()
    const {schema_registry: settings} = await GetConfig()
    if (settings?.url) {
      srForm.value = {
        url: settings.url,
        user: settings.user || '',
        pass: settings.pass || '',
        skip_tls: settings.skip_tls || 'false',
      }
    }
    await refreshStatus()
    if (connected.value) await getSubjects()
  } catch (error) {
    message.error(error?.message ?? String(error), {duration: 5000})
  } finally {
    restoring.value = false
  }
})
onUnmounted(() => { ++registryVersion })
</script>
