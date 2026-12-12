<script setup lang="ts">
import { computed, nextTick } from "vue";
import { t } from "../i18n";
import { shell, sidebarId } from "../state/desktop";
import Icon from "./Icon.vue";

const label = computed(() =>
  t(shell.sidebarHidden ? "展开侧边栏" : "收起侧边栏"),
);

async function toggle(event: MouseEvent) {
  shell.sidebarHidden = !shell.sidebarHidden;
  if (event.detail === 0) {
    await nextTick();
    document.getElementById("sidebar-toggle")?.focus();
  }
}
</script>

<template>
  <button
    id="sidebar-toggle"
    type="button"
    class="icon-btn"
    :aria-label="label"
    :title="label"
    :aria-expanded="!shell.sidebarHidden"
    :aria-controls="sidebarId"
    @click="toggle"
  >
    <Icon name="sidebar" />
  </button>
</template>
