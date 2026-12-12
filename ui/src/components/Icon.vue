<script setup lang="ts">
import { iconComponent } from "../icons";
defineProps<{ name: string }>();
</script>
<template>
  <span class="icon lucide-icon" aria-hidden="true">
    <component :is="iconComponent(name)" :stroke-width="2" />
  </span>
</template>
<style scoped>
.icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  vertical-align: middle;
  line-height: 0;
  flex: none;
}
.lucide-icon {
  padding: 1px;
}
.icon :deep(svg) {
  display: block;
  width: 100%;
  height: 100%;
}
</style>
