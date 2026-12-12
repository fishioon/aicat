<script setup lang="ts">
import { computed, nextTick } from "vue";
import { t } from "../i18n";
import { shell, sidebarId } from "../state/desktop";
import IconButton from "./IconButton.vue";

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
  <IconButton
    id="sidebar-toggle"
    icon="sidebar"
    :label="label"
    :aria-expanded="!shell.sidebarHidden"
    :aria-controls="sidebarId"
    @click="toggle"
  />
</template>
