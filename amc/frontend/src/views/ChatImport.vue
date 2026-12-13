<script setup>
import { computed, inject } from 'vue'
import AppIcon from '../components/AppIcon.vue'
import WeChat from './WeChat.vue'
import QQ from './QQ.vue'

// 由 App.vue 提供的当前子标签；命令面板跳转到 wechat / qq 时会先设置它。
const chatImportTab = inject('chatImportTab', null)
const current = computed(() => (chatImportTab && chatImportTab.value) || 'wechat')

function setTab(key) {
  if (chatImportTab) chatImportTab.value = key
}
</script>

<template>
  <div class="page">
    <div class="row between wrap" style="margin-bottom:10px">
      <div class="tabs" style="margin:0" role="tablist" aria-label="聊天导入来源">
        <button class="chip" role="tab" :aria-selected="current === 'wechat'" :class="{ active: current === 'wechat' }" @click="setTab('wechat')">
          <AppIcon name="chat" :size="13" /> 微信
        </button>
        <button class="chip" role="tab" :aria-selected="current === 'qq'" :class="{ active: current === 'qq' }" @click="setTab('qq')">
          <AppIcon name="chat" :size="13" /> QQ
        </button>
      </div>
      <span class="small muted">直连读取本机聊天库 · 仅分析你本人账号</span>
    </div>
    <!-- 用 v-if 切分，避免两个页面同时挂载、同时扫描本机进程 -->
    <WeChat v-if="current === 'wechat'" />
    <QQ v-else />
  </div>
</template>