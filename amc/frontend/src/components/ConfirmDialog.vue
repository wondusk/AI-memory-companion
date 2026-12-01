<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import AppIcon from './AppIcon.vue'

const props = defineProps({
  title: { type: String, default: '确认操作' },
  message: { type: String, default: '' },
  confirmText: { type: String, default: '确定' },
  cancelText: { type: String, default: '取消' },
  danger: { type: Boolean, default: false },
})
const emit = defineEmits(['resolve'])
const okBtn = ref(null)
const cancelBtn = ref(null)
const prevFocus = document.activeElement

function ok() { emit('resolve', true) }
function cancel() { emit('resolve', false) }
function onKey(e) {
  if (e.key === 'Escape') {
    e.preventDefault()
    cancel()
    return
  }
  if (e.key === 'Tab') {
    e.preventDefault()
    const next = document.activeElement === okBtn.value ? cancelBtn.value : okBtn.value
    next?.focus()
  }
}

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  await nextTick()
  ;(props.danger ? cancelBtn.value : okBtn.value)?.focus()
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  if (prevFocus && typeof prevFocus.focus === 'function') prevFocus.focus()
})
</script>

<template>
  <div class="modal-mask" @mousedown.self="cancel">
    <div class="modal-card" role="dialog" aria-modal="true" :aria-label="title">
      <div class="modal-head">
        <span class="modal-icon" :class="{ danger }">
          <AppIcon :name="danger ? 'trash' : 'spark'" :size="18" />
        </span>
        <h3>{{ title }}</h3>
      </div>
      <div class="modal-body">{{ message }}</div>
      <div class="modal-actions">
        <button ref="cancelBtn" class="btn ghost" @click="cancel">{{ cancelText }}</button>
        <button ref="okBtn" class="btn" :class="danger ? 'danger' : 'primary'" @click="ok">{{ confirmText }}</button>
      </div>
    </div>
  </div>
</template>