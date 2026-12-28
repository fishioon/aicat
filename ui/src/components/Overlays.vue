<script setup lang="ts">
import { ref, watch, nextTick, onMounted, onUnmounted } from "vue";
import {
  menu,
  busy,
  modal,
  closeDialog,
  notice,
  noticeKind,
  problem,
} from "../state/desktop";
import { t } from "../i18n";
const dialog = ref<HTMLDialogElement>();
const popupRef = ref<HTMLElement>();
const input = ref("");
watch(modal, async (value) => {
  input.value = value?.input ?? "";
  await nextTick();
  if (value && !dialog.value?.open) dialog.value?.showModal();
  if (!value) dialog.value?.close();
});
let returnFocus: HTMLElement | null = null;
watch(menu, async (value, old) => {
  if (value && !old) returnFocus = document.activeElement as HTMLElement;
  await nextTick();
  if (value)
    popupRef.value
      ?.querySelector<HTMLButtonElement>("button:not(:disabled)")
      ?.focus();
  else if (old) {
    returnFocus?.focus?.({ preventScroll: true });
    returnFocus = null;
  }
});
async function invoke(action: (() => unknown) | undefined) {
  try {
    await action?.();
  } catch (error) {
    problem(error);
  }
}
function outside(event: PointerEvent) {
  if (event.button !== 0) return;
  if (!(event.target instanceof Element) || !event.target.closest("#popup"))
    menu.value = null;
}
function key(event: KeyboardEvent) {
  const buttons = [
    ...popupRef.value!.querySelectorAll<HTMLButtonElement>(
      "button:not(:disabled)",
    ),
  ];
  const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
  if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    event.preventDefault();
    const step = event.key === "ArrowDown" ? 1 : -1;
    buttons[(index + step + buttons.length) % buttons.length]?.focus();
  } else if (event.key === "Tab") menu.value = null;
}
onMounted(() => document.addEventListener("pointerdown", outside, true));
onUnmounted(() => document.removeEventListener("pointerdown", outside, true));
</script>
<template>
  <div
    v-if="menu"
    id="popup"
    ref="popupRef"
    class="menu"
    role="menu"
    :style="{ left: menu.x + 'px', top: menu.y + 'px' }"
    @keydown="key"
  >
    <button
      v-for="item in menu.entries"
      :key="item.label"
      role="menuitem"
      :disabled="item.disabled || (item.requiresIdle && busy)"
      :data-action="item.id ?? ''"
      @click="
        menu = null;
        invoke(item.run);
      "
    >
      {{ t(item.label) }}
    </button>
  </div>
  <dialog
    id="dialog"
    ref="dialog"
    aria-labelledby="dialog-title"
    @cancel="closeDialog"
  >
    <template v-if="modal">
      <h2 id="dialog-title">{{ t(modal.title) }}</h2>
      <p v-if="modal.message">{{ modal.message }}</p>
      <template v-if="modal.details?.length">
        <details v-if="modal.details.length > 3">
          <summary>{{ t("查看全部工具") }}</summary>
          <pre class="wrap">{{ modal.details.join("\n") }}</pre>
        </details>
        <pre v-else class="wrap">{{ modal.details.join("\n") }}</pre>
      </template>
      <input
        v-if="modal.input !== undefined"
        :id="modal.inputId"
        v-model="input"
        class="field"
        style="width: 100%; margin-top: 12px"
        :placeholder="
          modal.placeholder == null ? 'example.com' : t(modal.placeholder)
        "
        @input="modal.input = input"
      />
      <footer>
        <button
          v-for="action in modal.actions"
          :key="action.label"
          :autofocus="!!modal.details && action.run === closeDialog"
          :disabled="busy && action.run !== closeDialog"
          class="btn"
          :class="action.tone"
          @click="invoke(action.run)"
        >
          {{ t(action.label) }}
        </button>
      </footer>
    </template>
  </dialog>
  <div
    id="notice"
    class="toast"
    :class="noticeKind"
    role="status"
    aria-live="polite"
    :hidden="!notice"
  >
    {{ notice }}
  </div>
</template>

<style scoped>
#dialog h2 {
  overflow-wrap: anywhere;
}
#dialog details,
#dialog pre {
  margin-top: 10px;
}
#dialog pre {
  font: var(--t12) / 1.6 var(--code);
  background: var(--sunken);
  padding: 8px 10px;
  border-radius: var(--r2);
  white-space: pre-wrap;
  max-height: 35vh;
  overflow: auto;
}
#dialog summary {
  cursor: pointer;
}
</style>
