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
  <n-page-header style="padding: 4px;--wails-draggable:drag">
    <template #avatar>
      <n-avatar :src="logo"/>
    </template>
    <template #title>
      <div>{{app_name}}</div>
    </template>
    <template #subtitle>
      <n-tooltip>
        <template #trigger>
          <n-tag :type=title_tag v-if="subtitle">{{subtitle}}</n-tag>
          <n-p v-else>{{t('header.desc')}}</n-p>
        </template>
      </n-tooltip>
    </template>
    <template #extra>
      <n-flex justify="flex-end" style="--wails-draggable:no-drag" class="right-section">

        <n-button v-if="locale === 'zh-CN'" quaternary :focusable="false" @click="openUrl(qq_url)">技术交流群</n-button>

        <n-tooltip placement="bottom" trigger="hover">
          <template #trigger>
            <n-button quaternary @click="openUrl(update_url)" :render-icon="renderIcon(HouseOutlined)"/>
          </template>
          <span>HomePage</span>
        </n-tooltip>

        <n-tooltip placement="bottom" trigger="hover">
          <template #trigger>
            <n-button quaternary :focusable="false" :loading="update_loading" @click="checkForUpdates"
                      :render-icon="renderIcon(SystemUpdateAltSharp)"/>
          </template>
          <span> Check Version：{{ currentVersion }} {{ check_msg }}</span>
        </n-tooltip>
        <n-button quaternary :focusable="false" @click="minimizeWindow" :render-icon="renderIcon(RemoveOutlined)"/>
        <n-button quaternary :focusable="false" @click="resizeWindow" :render-icon="renderIcon(MaxMinIcon)"/>
        <n-button quaternary class="close-btn" style="font-size: 22px" :focusable="false" @click="closeWindow">
          <n-icon>
            <CloseFilled/>
          </n-icon>
        </n-button>
      </n-flex>
    </template>
  </n-page-header>
</template>

<script setup>
import {NAvatar, NButton, NFlex, useNotification} from 'naive-ui'
import {
  CloseFilled,
  HouseOutlined,
  ContentCopyFilled,
  CropSquareFilled,
  RemoveOutlined,
  SystemUpdateAltSharp
} from '@vicons/material'
import logo from '../assets/images/appicon.png'
import {computed, h, onMounted, onUnmounted, ref, shallowRef} from "vue";
import {BrowserOpenURL, Quit, WindowMaximise, WindowMinimise, WindowUnmaximise} from "../../wailsjs/runtime";
import {CheckUpdate} from '../../wailsjs/go/system/Update'
import {isNewerStableRelease} from '../utils/releaseVersion.mjs'
import {openUrl, renderIcon} from "../utils/common";
import {GetAppName, GetVersion} from "../../wailsjs/go/config/AppConfig";
import emitter from "../utils/eventBus";
import {useI18n} from "vue-i18n";

const {t} = useI18n()

// defineProps(['options', 'value']);

// const MoonOrSunnyOutline = shallowRef(WbSunnyOutlined)
const isMaximized = ref(false);
const check_msg = ref("");
const app_name = ref("Kafka-King");
const title_tag = ref("success");
const MaxMinIcon = shallowRef(CropSquareFilled)
const update_url = "https://github.com/Bronya0/Kafka-King/releases"
const update_loading = ref(false)
// let theme = lightTheme
const qq_url = "https://qm.qq.com/cgi-bin/qm/qr?k=pDqlVFyLMYEEw8DPJlRSBN27lF8qHV2v&jump_from=webapi&authKey=Wle/K0ARM1YQWlpn6vvfiZuMedy2tT9BI73mUvXVvCuktvi0fNfmNR19Jhyrf2Nz"

const currentVersion = ref("")

const currentNodeName = ref(null)
const subtitle = computed(() => currentNodeName.value
    ? `${t('header.c_node')}：【${currentNodeName.value}】`
    : `${t('header.desc')} ${currentVersion.value}`)

const notification = useNotification()
let updateNotice
let unmounted = false

const loadAppName = async () => {
  try {
    const name = await GetAppName()
    if (!unmounted) app_name.value = name
  } catch {
    // Keep the default title if the binding is unavailable.
  }
}

const clearUpdateNotice = () => {
  updateNotice?.destroy()
  updateNotice = undefined
}

onMounted(async () => {
  emitter.on('selectNode', selectNode)
  await Promise.all([loadAppName(), checkForUpdates()])
})

onUnmounted(() => {
  unmounted = true
  emitter.off('selectNode', selectNode)
  clearUpdateNotice()
})

const selectNode = (node) => {
  currentNodeName.value = node.name
}

const checkForUpdates = async () => {
  if (unmounted || update_loading.value) return
  update_loading.value = true
  check_msg.value = ""
  try {
    clearUpdateNotice()

    const version = await GetVersion()
    if (unmounted) return
    const installed = typeof version === 'string' ? version.trim() : ""
    currentVersion.value = installed
    // Development builds have no release version to compare against.
    if (!installed) return

    const resp = await CheckUpdate()
    if (unmounted) return
    const tag = typeof resp?.tag_name === 'string' ? resp.tag_name.trim() : ""
    if (!tag) {
      check_msg.value = t('header.netErr')
      return
    }
    if (tag === installed || !isNewerStableRelease(installed, tag)) return

    const name = typeof resp.name === 'string' ? resp.name.trim() : ""
    check_msg.value = `${t('header.newVersion')}: ${name || tag}`
    const n = notification.success({
      title: check_msg.value,
      content: resp.body,
      onAfterLeave: () => {
        if (updateNotice === n) updateNotice = undefined
      },
      action: () => h(NFlex, {justify: "flex-end"}, () => [
        h(NButton, {
          type: 'primary',
          secondary: true,
          onClick: () => BrowserOpenURL(update_url),
        }, () => t('header.down')),
        h(NButton, {
          secondary: true,
          onClick: () => n.destroy(),
        }, () => t('common.cancel')),
      ]),
    })
    updateNotice = n
  } catch {
    if (!unmounted) check_msg.value = t('header.netErr')
  } finally {
    update_loading.value = false
  }
}

const minimizeWindow = () => {
  WindowMinimise()
}

const resizeWindow = () => {
  isMaximized.value = !isMaximized.value;
  if (isMaximized.value) {
    WindowMaximise();
    MaxMinIcon.value = ContentCopyFilled;
  } else {
    WindowUnmaximise();
    MaxMinIcon.value = CropSquareFilled;
  }
  console.log(isMaximized.value)

}

const closeWindow = () => {
  Quit()
}

</script>

<style scoped>

.close-btn:hover {
  background-color: red;
}
.right-section .n-button {
  padding: 0 8px;
}
</style>