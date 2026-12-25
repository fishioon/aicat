<script setup lang="ts">
import { ref } from "vue";
import { ArrowUpRight } from "@lucide/vue";
import { host } from "../host";
import { t } from "../i18n";
import { problem, state } from "../state/desktop";

const props = defineProps<{ id: string }>();
const opening = ref(false);
async function open() {
  if (opening.value) return;
  opening.value = true;
  try {
    const id = props.id;
    const url = await host.channelWebURL(id);
    if (props.id === id && state.value?.messageChannels[id]?.canOpenWeb)
      await host.openLink(url);
  } catch (error) {
    problem(error);
  } finally {
    opening.value = false;
  }
}
</script>
<template>
  <button
    v-if="state?.messageChannels[id]?.canOpenWeb"
    type="button"
    class="open-web fx g4"
    :disabled="opening"
    :aria-busy="opening"
    @click="open"
  >
    {{ t("打开网页") }}<ArrowUpRight :size="14" aria-hidden="true" />
  </button>
</template>
<style scoped>
.open-web {
  color: var(--brand-ink);
  font: 500 var(--t12) var(--ui);
  white-space: nowrap;
  flex: none;
}
.open-web:enabled:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}
</style>
