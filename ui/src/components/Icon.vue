<script setup lang="ts">
import { computed } from "vue";
import { iconComponent, svg } from "../icons";

const props = defineProps<{ name: string; geometry?: string }>();
const markup = computed(() => (props.geometry ? svg(props.geometry) : ""));
const component = computed(() => iconComponent(props.name));
</script>
<template>
  <span v-if="props.geometry" class="icon" v-html="markup"></span>
  <span v-else class="icon lucide-icon" aria-hidden="true">
    <component :is="component" :stroke-width="2" />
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
