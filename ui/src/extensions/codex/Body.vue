<script setup lang="ts">
import { state } from "../../state/desktop";
import CodexRuntime from "../../components/CodexRuntime.vue";
import RoomDefaultModel from "../../components/RoomDefaultModel.vue";
</script>

<template>
  <div class="codex-settings">
    <RoomDefaultModel v-if="state?.roomDefaultAgent === 'codex'" />
    <CodexRuntime />
  </div>
</template>

<style scoped>
.codex-settings :deep(.row) {
  padding: 22px 0;
}
.codex-settings :deep(.row h2) {
  font-size: var(--t14);
  font-weight: 570;
  margin: 0 0 5px;
}
.codex-settings :deep(.row p) {
  max-width: none;
}
.codex-settings :deep(.row .field) {
  max-width: 100%;
  height: var(--control-md);
}
@container (max-width: 465px) {
  .codex-settings :deep(.row) {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
    justify-items: start;
  }
  .codex-settings :deep(.ctl) {
    max-width: 100%;
  }
}
</style>
