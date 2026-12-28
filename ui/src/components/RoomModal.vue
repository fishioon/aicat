<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { t } from "../i18n";
import { notice, noticeKind } from "../state/desktop";
import IconButton from "./IconButton.vue";

defineProps<{ title: string }>();
defineEmits<{ dismiss: [] }>();
const dialog = ref<HTMLDialogElement>();
onMounted(() => dialog.value?.showModal());
onBeforeUnmount(() => dialog.value?.close());
</script>

<template>
  <dialog
    ref="dialog"
    class="room-modal"
    :aria-label="title"
    @cancel.prevent="$emit('dismiss')"
    @click.self="$emit('dismiss')"
  >
    <div class="room-modal-box col">
      <header class="room-modal-head fx between">
        <h3 class="trunc">{{ title }}</h3>
        <div class="fx g4 ink3">
          <kbd class="t11">Esc</kbd>
          <IconButton icon="x" :label="t('关闭')" @click="$emit('dismiss')" />
        </div>
      </header>
      <div class="room-modal-body col scroll">
        <slot />
        <p
          v-if="noticeKind === 'bad' && notice"
          class="room-error wrap"
          role="alert"
        >
          {{ notice }}
        </p>
      </div>
      <footer class="room-modal-foot fx g8"><slot name="actions" /></footer>
    </div>
  </dialog>
</template>
