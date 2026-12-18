<script setup lang="ts">
import { computed } from "vue";
import { iconFor } from "../icons";

const props = defineProps<{ name: string }>();
const icon = computed(() => iconFor(props.name));
</script>
<template>
  <span
    class="icon"
    :class="{ 'lucide-icon': typeof icon !== 'string' }"
    aria-hidden="true"
  >
    <svg
      v-if="typeof icon === 'string'"
      viewBox="0 0 20 20"
      fill="none"
      stroke="currentColor"
      stroke-width="1"
      stroke-linecap="round"
      stroke-linejoin="round"
      v-html="icon"
    />
    <component v-else :is="icon" :stroke-width="2" />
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
