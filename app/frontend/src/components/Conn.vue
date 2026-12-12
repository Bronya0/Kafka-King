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
  <div>
    <n-flex vertical>
      <n-flex align="center">
        <h2>{{ t('conn.title') }}</h2>
        <n-text>{{ t('common.count') }}：{{ searchTerms.length ? `${filteredNodes.length} / ${Nodes.length}` : Nodes.length }}</n-text>
        <n-input
            v-model:value="searchQuery"
            clearable
            :placeholder="t('conn.searchPlaceholder')"
            :input-props="{'aria-label': t('conn.searchPlaceholder')}"
            style="width: 280px; max-width: 100%;"
        >
          <template #prefix>
            <n-icon :component="SearchOutlined"/>
          </template>
        </n-input>
        <n-flex>
          <n-button tertiary type="primary" @click="addNewNode" :render-icon="renderIcon(AddFilled)">
            {{ t('conn.add') }}
          </n-button>
          <n-button tertiary @click="exportConnects" :render-icon="renderIcon(FileDownloadOutlined)">
            {{ t('conn.exportConn') }}
          </n-button>
          <n-button tertiary @click="importConnects" :render-icon="renderIcon(FileUploadOutlined)">
            {{ t('conn.importConn') }}
          </n-button>
        </n-flex>
      </n-flex>
      <n-spin :show="spin_loading" description="Connecting...">

        <n-grid v-if="filteredNodes.length" :x-gap="12" :y-gap="12" cols="1 540:2 810:3 1080:4" responsive="self">
          <n-gi v-for="node in filteredNodes" :key="node.id">
            <n-card size="small" @click="selectNode(node)" hoverable class="conn_card">
              <template #header>
                <n-ellipsis>{{ node.name }}</n-ellipsis>
              </template>
              <template #header-extra>
                <n-space :size="8" :wrap="false">
                  <n-button @click.stop="editNode(node)" size="small">
                    {{ t('common.edit') }}
                  </n-button>
                  <n-popconfirm @positive-click="deleteNode(node.id)">
                    <template #trigger>
                      <n-button @click.stop size="small">
                        {{ t('common.delete') }}
                      </n-button>
                    </template>
                    {{ t('common.deleteOk') }}
                  </n-popconfirm>
                </n-space>
              </template>
              <n-descriptions :column="1" label-placement="left">
                <n-descriptions-item label="address">
                  {{ node.bootstrap_servers.length > 30 ? node.bootstrap_servers.substring(0, 30) + '...' : node.bootstrap_servers }}
                </n-descriptions-item>
              </n-descriptions>
              <div class="conn_card_hint">
                <span>{{ t('conn.click_to_connect') }}</span>
                <span class="conn_arrow">→</span>
              </div>
            </n-card>
          </n-gi>
        </n-grid>
        <n-empty
            v-else-if="searchTerms.length && !spin_loading"
            :description="t('conn.noSearchResults')"
            style="margin: 24px 0;"
        />
      </n-spin>
    </n-flex>

    <n-drawer v-model:show="showEditDrawer" :width="500" placement="right">
      <n-drawer-content :title="drawerTitle">
        <n-form
            ref="formRef"
            :model="currentNode"
            :rules="{
              name: {required: true, message: t('conn.please_add_name'), trigger: 'blur'},
              bootstrap_servers: {required: true, message: t('conn.please_add_link'), trigger: 'blur'},
            }"
            label-placement="top"
            style="text-align: left;"
        >
          <n-form-item :label="t('common.name')" path="name">
            <n-input v-model:value="currentNode.name" :placeholder="t('conn.input_name')"/>
          </n-form-item>

          <n-form-item :label="t('conn.bootstrap_servers')" path="bootstrap_servers">
            <n-flex vertical>
              <n-input v-model:value="currentNode.bootstrap_servers" placeholder="127.0.0.1:9092,127.0.0.1:9093"/>
              {{ t('conn.tip') }}
            </n-flex>
          </n-form-item>
          <n-form-item :label="t('conn.tls')" path="tls">
            <n-switch :round="false" checked-value="enable" unchecked-value="disable" v-model:value="currentNode.tls"/>
          </n-form-item>

          <div v-if="currentNode.tls === 'enable'" style="margin-left: 10px">
            <n-form-item :label="t('conn.skipTLSVerify')" path="skipTLSVerify">
              <n-switch :round="false" checked-value="true" unchecked-value="false"
                        v-model:value="currentNode.skipTLSVerify"/>
            </n-form-item>

            <n-form-item label="TLS Cert File" path="tls_cert_file">
              <!--客户端或服务器证书用于验证客户端或服务器的身份。-->
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('tls_cert_file','*.crt;*.pem;*.cer;*.der')">.crt/pem/cer/der</n-button>
                <n-flex align="center" v-if="currentNode.tls_cert_file">
                  <p style="color: gray;">{{ currentNode.tls_cert_file }}</p>
                  <n-button size="tiny" @click="currentNode.tls_cert_file=''" :render-icon="renderIcon(CloseFilled)"/>
                </n-flex>
              </n-flex>

            </n-form-item>

            <n-form-item label="TLS Key File" path="tls_key_file">
              <!--私钥文件用于加密和解密数据，必须妥善保管。-->
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('tls_key_file','*.key;*.pem;*.der')">.key/pem/der</n-button>
                <n-flex align="center" v-if="currentNode.tls_key_file">
                  <p style="color: gray;">{{ currentNode.tls_key_file }}</p>
                  <n-button size="tiny" @click="currentNode.tls_key_file=''" :render-icon="renderIcon(CloseFilled)"/>
                </n-flex>
              </n-flex>

            </n-form-item>

            <n-form-item label="TLS CA File" path="tls_ca_file">
              <!--CA 证书是用于验证服务器或客户端证书的根证书或中间证书。-->
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('tls_ca_file','*.crt;*.pem;*.cer;*.der')">.crt/pem/cer/der</n-button>
                <n-flex align="center" v-if="currentNode.tls_ca_file">
                  <p style="color: gray;">{{ currentNode.tls_ca_file }}</p>
                  <n-button size="tiny" @click="currentNode.tls_ca_file=''" :render-icon="renderIcon(CloseFilled)"/>
                </n-flex>
              </n-flex>
            </n-form-item>
          </div>


          <!-- 添加 SSH 代理配置 -->
          <n-form-item :label="t('conn.use_ssh')" path="use_ssh">
            <n-switch :round="false" checked-value="enable" unchecked-value="disable" v-model:value="currentNode.use_ssh" />
          </n-form-item>
          <div v-if="currentNode.use_ssh === 'enable'" style="margin-left: 10px">
            <n-form-item :label="t('conn.ssh_host')" path="ssh_host" >
              <n-input v-model:value="currentNode.ssh_host" placeholder="SSH Host (e.g., 192.168.1.100)" />
            </n-form-item>
            <n-form-item :label="t('conn.ssh_port')" path="ssh_port" >
              <n-input-number v-model:value="currentNode.ssh_port" :default-value="22" :min="1" :max="65535" />
            </n-form-item>
            <n-form-item :label="t('conn.ssh_host_fingerprint')" path="ssh_host_fingerprint"
                :validation-status="sshHostFingerprintMissing ? 'warning' : undefined">
              <n-input v-model:value="currentNode.ssh_host_fingerprint" placeholder="SHA256:…" />
              <template #feedback>
                {{ t('conn.ssh_host_fingerprint_help') }}
                <span v-if="sshHostFingerprintMissing"> {{ t('conn.ssh_host_fingerprint_warning') }}</span>
              </template>
            </n-form-item>
            <n-form-item :label="t('conn.ssh_user')" path="ssh_user">
              <n-input v-model:value="currentNode.ssh_user" placeholder="SSH Username" />
            </n-form-item>
            <n-form-item :label="t('conn.ssh_password')" path="ssh_password">
              <n-input v-model:value="currentNode.ssh_password" type="password" placeholder="SSH Password" />
            </n-form-item>
            <n-form-item :label="t('conn.ssh_key_file')" path="ssh_key_file" >
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('ssh_key_file')">SSH Key</n-button>
                <n-flex align="center" v-if="currentNode.ssh_key_file">
                  <p style="color: gray;">{{ currentNode.ssh_key_file }}</p>
                  <n-button size="tiny" @click="currentNode.ssh_key_file=''" :render-icon="renderIcon(CloseFilled)" />
                </n-flex>
              </n-flex>
            </n-form-item>
          </div>


          <n-form-item :label="t('conn.use_sasl')" path="sasl">
            <n-switch :round="false" checked-value="enable" unchecked-value="disable" v-model:value="currentNode.sasl"/>
          </n-form-item>

          <div v-if="currentNode.sasl === 'enable'" style="margin-left: 10px">
            <n-form-item :label="t('conn.sasl_mechanism')" path="sasl_mechanism">
              <n-select
                  v-model:value="currentNode.sasl_mechanism"
                  @update:value="onSaslMechanismChange"
                  :options="sasl_mechanism_options"
                  :placeholder="t('common.check')"
                  filterable
                  clearable
                  style="width: 200px"
              />
            </n-form-item>

            <n-form-item :label="t('conn.sasl_user')" path="sasl_user">
              <n-input v-model:value="currentNode.sasl_user" :placeholder="t('conn.sasl_user')"/>
            </n-form-item>

            <n-form-item :label="t('conn.sasl_pwd')" path="sasl_pwd">
              <n-input
                  v-model:value="currentNode.sasl_pwd"
                  type="password"
                  :placeholder="saslPwdPlaceholder"
              />
            </n-form-item>
            <n-text v-if="currentNode.sasl_mechanism === 'OAUTHBEARER'" depth="3" style="font-size: 12px">
              {{ t('conn.oauthTip') }}
            </n-text>
            <n-form-item v-if="currentNode.sasl_mechanism === 'AWS_MSK_IAM'"
                         :label="t('conn.sessionToken')" path="sasl_session_token">
              <n-input v-model:value="currentNode.sasl_session_token" type="password"
                       :placeholder="t('conn.sessionTokenOptional')"/>
            </n-form-item>
            <n-text v-if="currentNode.sasl_mechanism === 'AWS_MSK_IAM'" depth="3" style="font-size: 12px">
              {{ t('conn.mskTip') }}
            </n-text>
          </div>

          <n-form-item label="kerberos" path="sasl">
            <n-switch :round="false" checked-value="enable" unchecked-value="disable" v-model:value="currentNode.use_kerberos"
                      @update:value="onKerberosToggle"/>
          </n-form-item>

          <div v-if="currentNode.use_kerberos === 'enable'" style="margin-left: 10px">
            <n-form-item :label="t('conn.kerberos_user_keytab')" path="kerberos_user_keytab">
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('kerberos_user_keytab')">keytab</n-button>
                <n-flex align="center" v-if="currentNode.kerberos_user_keytab">
                  <p style="color: gray;">{{ currentNode.kerberos_user_keytab }}</p>
                  <n-button size="tiny" @click="currentNode.kerberos_user_keytab=''"
                            :render-icon="renderIcon(CloseFilled)"/>
                </n-flex>
              </n-flex>

            </n-form-item>

            <n-form-item :label="t('conn.kerberos_krb5_conf')" path="kerberos_krb5_conf">
              <n-flex vertical align="flex-start">
                <n-button @click="SelectFile('kerberos_krb5_conf')">krb5_conf</n-button>
                <n-flex align="center" v-if="currentNode.kerberos_krb5_conf">
                  <p style="color: gray;">{{ currentNode.kerberos_krb5_conf }}</p>
                  <n-button size="tiny" @click="currentNode.kerberos_krb5_conf=''"
                            :render-icon="renderIcon(CloseFilled)"/>
                </n-flex>
              </n-flex>
            </n-form-item>

            <n-form-item :label="t('conn.Kerberos_user')" path="Kerberos_user">
              <n-input v-model:value="currentNode.Kerberos_user"/>
            </n-form-item>

            <n-form-item :label="t('conn.Kerberos_realm')" path="Kerberos_realm">
              <n-input v-model:value="currentNode.Kerberos_realm"/>
            </n-form-item>

            <n-form-item :label="t('conn.kerberos_service_name')" path="kerberos_service_name">
              <n-input v-model:value="currentNode.kerberos_service_name"/>
            </n-form-item>
          </div>


        </n-form>
        <template #footer>
          <n-space justify="end">
            <n-button tertiary type="primary" @click="test_connect" :loading="test_connect_loading">{{
                t('conn.test')
              }}
            </n-button>
            <n-button @click="showEditDrawer = false">{{ t('common.cancel') }}</n-button>
            <n-button type="primary" @click="saveNode" :loading="savingNode">{{ t('common.save') }}</n-button>
          </n-space>
        </template>
      </n-drawer-content>
    </n-drawer>
  </div>
</template>

<script setup>
import {computed, onMounted, ref} from 'vue'
import {NButton, useMessage} from 'naive-ui'
import {renderIcon} from "../utils/common";
import {AddFilled, CloseFilled, FileDownloadOutlined, FileUploadOutlined, SearchOutlined} from "@vicons/material";
import emitter, { connectionSwitching, setConnectName } from "../utils/eventBus";
import {SetConnect, TestClient} from "../../wailsjs/go/service/Service";
import {
  DeleteConnection,
  ExportConnects,
  GetConfig,
  ImportConnects,
  OpenFileDialog,
  SaveConnection,
  SaveFileDialog
} from "../../wailsjs/go/config/AppConfig";
import {useI18n} from 'vue-i18n'

const {t} = useI18n()


const message = useMessage()

const Nodes = ref([])
const searchQuery = ref('')
const searchTerms = computed(() => searchQuery.value?.toLowerCase().match(/\S+/g) ?? [])

// 只索引连接元数据，密码和令牌不参与搜索。
const searchableFields = [
  'id', 'name', 'bootstrap_servers',
  'tls', 'skipTLSVerify', 'tls_cert_file', 'tls_key_file', 'tls_ca_file',
  'sasl', 'sasl_mechanism', 'sasl_user',
  'use_kerberos', 'kerberos_user_keytab', 'kerberos_krb5_conf', 'Kerberos_user', 'Kerberos_realm', 'kerberos_service_name',
  'use_ssh', 'ssh_host', 'ssh_port', 'ssh_user', 'ssh_key_file',
]
const searchableNodes = computed(() => Nodes.value.map(node => ({
  node,
  values: searchableFields.map(field => String(node[field] ?? '').toLowerCase()),
})))
const filteredNodes = computed(() => {
  const terms = searchTerms.value
  if (!terms.length) return Nodes.value
  return searchableNodes.value
      .filter(({values}) => terms.every(term => values.some(value => value.includes(term))))
      .map(({node}) => node)
})

const showEditDrawer = ref(false)
const newConnectionDraft = () => ({
  id: 0,
  name: '',
  bootstrap_servers: '',
  tls: 'disable',
  skipTLSVerify: 'true',
  tls_cert_file: '',
  tls_key_file: '',
  tls_ca_file: '',
  sasl: 'disable',
  sasl_mechanism: "PLAIN",
  sasl_user: '',
  sasl_pwd: '',
  sasl_session_token: '',
  use_kerberos: 'disable',
  kerberos_user_keytab: '',
  kerberos_krb5_conf: '',
  Kerberos_user: '',
  Kerberos_realm: '',
  kerberos_service_name: '',
  use_ssh: 'disable', // 新增 SSH 开关
  ssh_host: '',       // SSH 主机
  ssh_port: 22,       // SSH 端口
  ssh_host_fingerprint: '',
  ssh_user: '',       // SSH 用户名
  ssh_password: '',   // SSH 密码
  ssh_key_file: '',   // SSH 私钥文件
})
const currentNode = ref(newConnectionDraft())
const sshHostFingerprintMissing = computed(() => !currentNode.value.ssh_host_fingerprint?.trim())
const isEditing = ref(false)
const spin_loading = ref(false)
const test_connect_loading = ref(false)
const savingNode = ref(false)
const sasl_mechanism_options = [
  {
    label: 'PLAIN',
    value: 'PLAIN'
  },
  {
    label: 'SCRAM-SHA-256',
    value: 'SCRAM-SHA-256'
  },
  {
    label: 'SCRAM-SHA-512',
    value: 'SCRAM-SHA-512'
  },
  {
    label: 'GSSAPI',
    value: 'GSSAPI'
  },
  {
    label: 'OAUTHBEARER (static token)',
    value: 'OAUTHBEARER'
  },
  {
    label: 'AWS MSK IAM',
    value: 'AWS_MSK_IAM'
  },
]

const drawerTitle = computed(() => isEditing.value ? t('conn.edit') : t('conn.add_link'))

const saslPwdPlaceholder = computed(() => {
  if (currentNode.value.sasl_mechanism === 'OAUTHBEARER') return t('conn.oauthTokenPlaceholder')
  return t('conn.sasl_pwd')
})

const formRef = ref(null)

const setConnections = (connects) => {
  // 去掉没有名称的历史脏数据。
  Nodes.value = (connects ?? []).filter(node => node?.name)
}

const refreshNodeList = async () => {
  spin_loading.value = true
  try {
    const config = await GetConfig()
    setConnections(config.connects)
  } catch (error) {
    message.error(error?.message ?? String(error), {duration: 5000})
  } finally {
    spin_loading.value = false
  }
}

onMounted(refreshNodeList)

// 导出已保存的全部连接到 YAML 文件
const exportConnects = async () => {
  if (Nodes.value.length === 0) {
    message.warning(t('message.noConnToExport'))
    return
  }
  let path
  try {
    path = await SaveFileDialog({
      Title: t('conn.exportConn'),
      DefaultFilename: 'kafka-king-connections.yaml',
      Filters: [{DisplayName: 'YAML (*.yaml;*.yml)', Pattern: '*.yaml;*.yml'}],
    })
  } catch (e) {
    message.error(e.message, {duration: 5000})
    return
  }
  if (!path) return
  const res = await ExportConnects(path)
  if (res.err !== "") {
    message.error(res.err, {duration: 5000})
    return
  }
  message.success(t('message.exportConnOk', {count: res.result.count}))
  // 导出文件包含明文密码，单独提示一次，避免用户随手转发
  message.warning(t('message.exportConnPlaintextTip'), {duration: 8000})
}

// 从 YAML/JSON 文件导入连接，同名连接直接更新（保留本地 id）
const importConnects = async () => {
  let path
  try {
    path = await OpenFileDialog({
      Title: t('conn.importConn'),
      Filters: [{DisplayName: 'YAML/JSON (*.yaml;*.yml;*.json)', Pattern: '*.yaml;*.yml;*.json'}],
    })
  } catch (e) {
    message.error(e.message, {duration: 5000})
    return
  }
  if (!path) return

  spin_loading.value = true
  try {
    const res = await ImportConnects(path, true)
    if (res.err !== "") {
      message.error(res.err, {duration: 5000})
      return
    }
    message.success(t('message.importConnOk', {
      imported: res.result.imported,
      updated: res.result.updated,
      skipped: res.result.skipped,
    }))
    await refreshNodeList()
  } finally {
    spin_loading.value = false
  }
}

// 兼容旧配置：use_kerberos 仅表示“当前是否走 Kerberos”，真实认证始终以 sasl_mechanism 为准。
// 旧版配置没有该字段，或曾把它当纯展示开关，这里统一按认证方式回填，
// 避免出现“开关开着但实际没用 Kerberos”或“GSSAPI 连接的 keytab 被藏起来”。
function normalizeConn(node) {
  node.use_kerberos = (node.sasl === 'enable' && node.sasl_mechanism === 'GSSAPI') ? 'enable' : 'disable'
  return node
}

// 记住上一次的非 Kerberos 认证方式，关闭开关时恢复，避免把用户原来的配置抹掉
let lastSaslMechanism = 'PLAIN'

const onKerberosToggle = (val) => {
  if (val === 'enable') {
    if (currentNode.value.sasl_mechanism && currentNode.value.sasl_mechanism !== 'GSSAPI') {
      lastSaslMechanism = currentNode.value.sasl_mechanism
    }
    // Kerberos 走 SASL/GSSAPI，这里同步开 SASL 并切认证方式，开关才真正生效
    currentNode.value.sasl = 'enable'
    currentNode.value.sasl_mechanism = 'GSSAPI'
  } else if (currentNode.value.sasl_mechanism === 'GSSAPI') {
    currentNode.value.sasl_mechanism = lastSaslMechanism || 'PLAIN'
  }
}

const onSaslMechanismChange = (val) => {
  if (val === 'GSSAPI') {
    currentNode.value.use_kerberos = 'enable'
  } else {
    // 切到非 GSSAPI 时同步关掉开关，避免开关与实际认证方式不一致
    currentNode.value.use_kerberos = 'disable'
    if (val) {
      lastSaslMechanism = val
    }
  }
}

function editNode(node) {
  currentNode.value = normalizeConn({...node})
  isEditing.value = true
  showEditDrawer.value = true
}

// 新增
const addNewNode = async () => {
  currentNode.value = newConnectionDraft()
  isEditing.value = false
  showEditDrawer.value = true
}

// 保存
const saveNode = async () => {
  if (savingNode.value || spin_loading.value || !formRef.value) return
  savingNode.value = true
  try {
    try {
      await formRef.value.validate()
    } catch {
      message.error(t('message.mustFill'), {duration: 5000})
      return
    }

    const res = await SaveConnection({...currentNode.value}, isEditing.value)
    if (res.err) {
      message.error(t('message.saveErr') + '：' + res.err, {duration: 5000})
      return
    }
    setConnections(res.result.connects)
    showEditDrawer.value = false
    message.success(t('message.saveSuccess'))
  } catch (error) {
    message.error(t('message.saveErr') + '：' + (error?.message ?? String(error)), {duration: 5000})
  } finally {
    savingNode.value = false
  }
}

// 删除
const deleteNode = async (id) => {
  if (spin_loading.value || savingNode.value) return false
  spin_loading.value = true
  try {
    const res = await DeleteConnection(id)
    if (res.err) {
      message.error(t('message.saveErr') + '：' + res.err, {duration: 5000})
      return false
    }
    setConnections(res.result.connects)
    message.success(t('common.deleteFinish'))
    return true
  } catch (error) {
    message.error(t('message.saveErr') + '：' + (error?.message ?? String(error)), {duration: 5000})
    return false
  } finally {
    spin_loading.value = false
  }
}

// 测试连接
const test_connect = async () => {
  formRef.value?.validate(async (errors) => {
    if (!errors) {

      test_connect_loading.value = true
      try {
        const res = await TestClient(currentNode.value.name, currentNode.value)
        if (res.err !== "") {
          message.error(t('message.connectErr') + "：" + res.err, {duration:  5000})
        } else {
          message.success(t('message.connectSuccess'), {duration:  5000})
        }
      } catch (e) {
        message.error(e.message, {duration:  5000})
      }
      test_connect_loading.value = false
    } else {
      message.error(t('message.mustFill'), {duration:  5000})
    }
  })
}

// 选择节点连接
const selectNode = async (node) => {
  if (spin_loading.value || savingNode.value || connectionSwitching.value) return
  spin_loading.value = connectionSwitching.value = true
  try {
    const res = await SetConnect(node.name, node, false)
    if (res.err) {
      message.error(t('message.connectErr') + "：" + res.err, {duration: 5000})
      return
    }
    setConnectName(node.name)
    emitter.emit('selectNode', node)
    emitter.emit('menu_select', "node")
    message.success(t('message.connectSuccess'))
  } catch (error) {
    message.error(error?.message ?? String(error), {duration: 5000})
  } finally {
    spin_loading.value = connectionSwitching.value = false
  }
}

// 文件选择
const SelectFile = async (key, pattern) => {
  try {
    const trimmedPattern = typeof pattern === 'string' ? pattern.trim() : ''
    const options = trimmedPattern && trimmedPattern !== '*'
        ? {Filters: [{Pattern: trimmedPattern}]}
        : {}
    const filePath = await OpenFileDialog(options)
    if (filePath) {
      currentNode.value[key] = filePath
    }
  } catch (err) {
    console.error('Failed to open file dialog:', err)
  }
};

</script>

<style>
.conn_card {
  cursor: pointer;
  user-select: none;
  transition: transform 0.2s cubic-bezier(0.4, 0, 0.2, 1),
              box-shadow 0.2s cubic-bezier(0.4, 0, 0.2, 1),
              border-color 0.2s cubic-bezier(0.4, 0, 0.2, 1),
              background-color 0.2s cubic-bezier(0.4, 0, 0.2, 1);
}

.conn_card:hover {
  transform: translateY(-3px);
  border-color: #18a058 !important;
  --n-border-color: #18a058 !important;
  box-shadow: 0 6px 16px rgba(24, 160, 88, 0.16), 0 2px 6px rgba(0, 0, 0, 0.06);
}

.conn_card .n-card-header__main {
  margin-inline-end: 8px;
}

.conn_card:hover .n-card-header__main {
  color: #18a058;
  transition: color 0.2s ease;
}

.conn_card:active {
  transform: translateY(-1px);
}

.conn_card_hint {
  margin-top: 10px;
  font-size: 12px;
  color: #8c8c8c;
  display: flex;
  align-items: center;
  gap: 4px;
  transition: color 0.2s ease;
}

.conn_card_hint .conn_arrow {
  transition: transform 0.2s ease;
}

.conn_card:hover .conn_card_hint {
  color: #18a058;
}

.conn_card:hover .conn_arrow {
  transform: translateX(3px);
}

.lightTheme .conn_card {
  background-color: #fafafc;
}

.lightTheme .conn_card:hover {
  background-color: #ffffff;
  border-color: #18a058 !important;
  --n-border-color: #18a058 !important;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.08), 0 0 0 1px #18a058;
}

.darkTheme .conn_card:hover {
  border-color: #63e2b7 !important;
  --n-border-color: #63e2b7 !important;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.45), 0 0 8px rgba(99, 226, 183, 0.25);
}

.darkTheme .conn_card:hover .n-card-header__main {
  color: #63e2b7;
}

.darkTheme .conn_card:hover .conn_card_hint {
  color: #63e2b7;
}
</style>
