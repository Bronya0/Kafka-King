<template>
  <n-flex vertical>
    <n-flex align="center">
      <h2>{{ t('acl.title') }}</h2>
      <n-button @click="refreshAcls" :disabled="connectionSwitching" text :render-icon="renderIcon(RefreshOutlined)">{{ t('common.refresh') }}</n-button>
      <n-text>{{ t('common.count') }}：{{ acls.length }}</n-text>
      <n-button @click="openAdd" :disabled="!canWrite" :render-icon="renderIcon(AddFilled)">{{ t('acl.add') }}</n-button>
    </n-flex>
    <n-input v-model:value="searchText" clearable placeholder="search" style="max-width: 20%"/>

    <n-spin :show="loading" :description="t('common.connecting')">
      <n-data-table
          :columns="refColumns(columns)"
          :data="filteredAcls"
          :row-key="rowKey"
          size="small"
          :bordered="false"
          striped
          :pagination="pagination"
      />
    </n-spin>
  </n-flex>

  <n-modal :show="Boolean(addDraft)" :onUpdateShow="addDraft?.dismiss" preset="dialog" :title="t('acl.add')">
    <n-form
        :model="aclForm"
        :disabled="!canWrite"
        label-placement="top"
        style="text-align: left;"
        require-mark-placement="right-hanging"
    >
      <n-form-item :label="t('acl.principal')" path="principal">
        <n-input v-model:value="aclForm.principal" :placeholder="t('acl.principalPlaceholder')"/>
      </n-form-item>
      <n-form-item :label="t('acl.resourceType')" path="resourceType">
        <n-select
            v-model:value="aclForm.resourceType"
            :options="resourceTypeOptions"
            :placeholder="t('acl.resourceTypePlaceholder')"
        />
      </n-form-item>
      <n-form-item :label="t('acl.resourceName')" path="resourceName">
        <n-input v-model:value="aclForm.resourceName" :placeholder="t('acl.resourceNamePlaceholder')"/>
      </n-form-item>
      <n-form-item :label="t('acl.operation')" path="operation">
        <n-select
            v-model:value="aclForm.operation"
            :options="operationOptions"
            :placeholder="t('acl.operationPlaceholder')"
        />
      </n-form-item>
      <n-form-item :label="t('acl.permissionType')" path="permissionType">
        <n-select
            v-model:value="aclForm.permissionType"
            :options="permissionTypeOptions"
            :placeholder="t('acl.permissionTypePlaceholder')"
        />
      </n-form-item>
      <n-form-item label="host" path="host">
        <n-input v-model:value="aclForm.host" placeholder="host"/>
      </n-form-item>
    </n-form>
    <template #action>
      <n-button :onClick="addDraft?.dismiss">{{ t('common.cancel') }}</n-button>
      <n-button type="primary" :disabled="!canWrite" :loading="Boolean(requests.write)" :onClick="addDraft?.submit">
        {{ t('common.enter') }}
      </n-button>
    </template>
  </n-modal>

  <n-modal :show="Boolean(pendingDelete)" :onUpdateShow="pendingDelete?.dismiss"
           preset="dialog" type="warning" :title="t('acl.delete')">
    <p>{{ t('common.deleteOk') }}</p>
    <ul v-if="pendingDelete" style="overflow-wrap: anywhere;">
      <li>{{ t('aside.cluster') }}: {{ JSON.stringify(pendingDelete.connection) }}</li>
      <li v-for="{key, title, label} in aclFields" :key="key">
        {{ label ? t(label) : title }}: {{ JSON.stringify(pendingDelete.acl[key]) }}
      </li>
    </ul>
    <template #action>
      <n-button :onClick="pendingDelete?.dismiss">{{ t('common.cancel') }}</n-button>
      <n-button type="error" :disabled="!canWrite" :onClick="pendingDelete?.confirm">{{ t('common.enter') }}</n-button>
    </template>
  </n-modal>
</template>

<script setup>
import {computed, h, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, shallowReactive, shallowRef, watch} from "vue";
import {NButton, NDataTable, NForm, NFormItem, NInput, NSelect, useMessage} from 'naive-ui';
import {AddFilled, RefreshOutlined} from '@vicons/material';
import {CreateAcl, DeleteAcl, GetAcls} from "../../wailsjs/go/service/Service";
import {useI18n} from "vue-i18n";
import {refColumns, renderIcon} from "../utils/common";
import emitter, {connectionSwitching, getConnectName} from "../utils/eventBus";

const {t} = useI18n();
const message = useMessage();

const connectionName = ref(getConnectName());
const requests = shallowReactive({list: null, write: null});
const loading = computed(() => Boolean(requests.list));
const canWrite = computed(() => Boolean(connectionName.value) && !connectionSwitching.value && !requests.write);
const acls = shallowRef([]);
const listReady = ref(false);
const searchText = ref(null);
const addDraft = shallowRef(null);
const pendingDelete = shallowRef(null);
let pageActive = true;

const filteredAcls = computed(() => {
  const query = searchText.value?.toLowerCase();
  return query ? acls.value.filter(row => Object.values(row).some(value =>
      String(value).toLowerCase().includes(query))) : acls.value;
});

const emptyAcl = () => ({
  principal: '',
  resourceType: '',
  resourceName: '',
  operation: '',
  permissionType: '',
  host: '*',
});
const aclForm = ref(emptyAcl());

const resourceTypeOptions = [
  {label: 'Topic', value: 'TOPIC'},
  {label: 'Group', value: 'GROUP'},
  {label: 'Cluster', value: 'CLUSTER'},
  {label: 'Transactional ID', value: 'TRANSACTIONAL_ID'},
  {label: 'Delegation Token', value: 'DELEGATION_TOKEN'}
];

const operationOptions = [
  {label: 'Read', value: 'READ'},
  {label: 'Write', value: 'WRITE'},
  {label: 'Create', value: 'CREATE'},
  {label: 'Delete', value: 'DELETE'},
  {label: 'Alter', value: 'ALTER'},
  {label: 'Describe', value: 'DESCRIBE'},
  {label: 'Cluster Action', value: 'CLUSTER_ACTION'},
  {label: 'Describe Configs', value: 'DESCRIBE_CONFIGS'},
  {label: 'Alter Configs', value: 'ALTER_CONFIGS'},
  {label: 'Idempotent Write', value: 'IDEMPOTENT_WRITE'}
];

const permissionTypeOptions = [
  {label: 'Allow', value: 'ALLOW'},
  {label: 'Deny', value: 'DENY'}
];

const aclFields = [
  {title: 'Principal', key: 'principal', label: 'acl.principal'},
  {title: 'Host', key: 'host'},
  {title: 'Resource Type', key: 'resourceType', label: 'acl.resourceType'},
  {title: 'Resource Name', key: 'resourceName', label: 'acl.resourceName'},
  {title: 'Operation', key: 'operation', label: 'acl.operation'},
  {title: 'Pattern Type', key: 'patternType'},
  {title: 'Permission Type', key: 'permissionType', label: 'acl.permissionType'},
];
const rowKey = row => JSON.stringify(aclFields.map(({key}) => row[key]));
const canDelete = row => canWrite.value && listReady.value && !addDraft.value &&
    aclFields.every(({key}) => typeof row[key] === 'string');
const isCurrentRow = row => pageActive && canDelete(row) && filteredAcls.value.includes(row);

const columns = [
  ...aclFields.map(({title, key}) => ({title, key, width: 100})),
  {
    title: t('common.action'),
    key: 'actions',
    width: 100,
    render: row => h(NButton, {
      type: 'error',
      disabled: !canDelete(row),
      onClick: () => openDelete(row),
    }, {default: () => t('common.delete')}),
  }
];

const pagination = ref({
  page: 1,
  pageSize: 10,
  showSizePicker: true,
  pageSizes: [5, 10, 20, 30, 40],
  onUpdatePage: page => { pagination.value.page = page; },
  onUpdatePageSize: pageSize => {
    pagination.value.pageSize = pageSize;
    pagination.value.page = 1;
  },
});

const dismissDelete = () => { pendingDelete.value = null; };
const closeActions = () => {
  dismissDelete();
  addDraft.value = null;
};

// Only the current request can apply results or release its loading/write lock.
// Every selectNode invalidates both tokens, even when the nickname is unchanged.
const runLatest = async (kind, invoke, apply) => {
  const token = Symbol(kind);
  requests[kind] = token;
  try {
    const res = await invoke();
    if (requests[kind] !== token) return;
    if (res.err) throw new Error(res.err);
    apply(res);
  } catch (e) {
    if (requests[kind] === token) message.error(e?.message ?? String(e), {duration: 5000});
  } finally {
    if (requests[kind] === token) requests[kind] = null;
  }
};

const getAcls = () => {
  dismissDelete();
  // Keep the old list visible during refresh, but don't act on it until a successful read.
  listReady.value = false;
  return runLatest('list', GetAcls, res => {
    acls.value = Array.isArray(res.results) ? res.results : [];
    const lastPage = Math.max(1, Math.ceil(filteredAcls.value.length / pagination.value.pageSize));
    pagination.value.page = Math.min(pagination.value.page, lastPage);
    listReady.value = true;
  });
};

const refreshAcls = () => {
  if (pageActive && !connectionSwitching.value) return getAcls();
};

const writeAcl = (invoke, successKey, onSuccess) => runLatest('write', invoke, () => {
  onSuccess?.();
  message.success(t(successKey));
  void getAcls();
});

const openAdd = () => {
  if (!pageActive || !canWrite.value || addDraft.value) return;
  dismissDelete();
  aclForm.value = emptyAcl();
  const connection = connectionName.value;
  const draft = {
    dismiss() {
      if (addDraft.value === draft) addDraft.value = null;
    },
    submit() {
      if (addDraft.value !== draft || !pageActive || !canWrite.value || getConnectName() !== connection) return;
      const acl = {...aclForm.value};
      return writeAcl(() => CreateAcl(acl), 'message.addOk', draft.dismiss);
    },
  };
  addDraft.value = draft;
};

const openDelete = row => {
  if (pendingDelete.value || !isCurrentRow(row)) return;
  const connection = connectionName.value;
  const acl = Object.freeze(Object.fromEntries(aclFields.map(({key}) => [key, row[key]])));
  const confirmation = {
    connection,
    acl,
    dismiss() {
      if (pendingDelete.value === confirmation) dismissDelete();
    },
    confirm() {
      if (pendingDelete.value !== confirmation || getConnectName() !== connection ||
          !isCurrentRow(row) || rowKey(row) !== rowKey(acl)) return;
      dismissDelete();
      return writeAcl(() => DeleteAcl(acl), 'common.deleteFinish');
    },
  };
  pendingDelete.value = confirmation;
};

const selectNode = () => {
  requests.list = requests.write = null;
  closeActions();
  connectionName.value = getConnectName();
  acls.value = [];
  searchText.value = null;
  pagination.value.page = 1;
  void getAcls();
};

watch(searchText, () => {
  dismissDelete();
  pagination.value.page = 1;
}, {flush: 'sync'});
watch(() => [pagination.value.page, pagination.value.pageSize], dismissDelete, {flush: 'sync'});
onMounted(() => {
  emitter.on('selectNode', selectNode);
  void getAcls();
});
onActivated(() => { pageActive = true; });
onDeactivated(() => {
  pageActive = false;
  closeActions();
});
onBeforeUnmount(() => {
  pageActive = false;
  emitter.off('selectNode', selectNode);
  closeActions();
  requests.list = requests.write = null;
});
</script>
