<script setup lang="ts">
import { SlidersHorizontal } from "@lucide/vue";
import { navIconPaths, type NavIconName } from "../nav-icons";

const props = defineProps<{ name: NavIconName }>();
</script>
<template>
  <span class="nav-icon" aria-hidden="true">
    <SlidersHorizontal
      v-if="props.name === 'settings'"
      :size="18"
      :stroke-width="2"
    />
    <svg
      v-else
      width="20"
      height="20"
      viewBox="0 0 20 20"
      fill="none"
      stroke="currentColor"
      stroke-width="1"
      stroke-linecap="round"
      stroke-linejoin="round"
      v-html="navIconPaths[props.name]"
    />
  </span>
</template>
<style scoped>
.nav-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  line-height: 0;
  flex: none;
}
.nav-icon :deep(svg) {
  display: block;
}
</style>
