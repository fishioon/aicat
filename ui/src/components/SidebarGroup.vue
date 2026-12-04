<script setup lang="ts">
import Icon from "./Icon.vue";

defineProps<{
  label: string;
  count: number;
  expanded: boolean;
  buttonId?: string;
  countId?: string;
}>();
defineEmits<{ toggle: [event: MouseEvent] }>();
</script>

<template>
  <section class="side-group">
    <button
      :id="buttonId"
      type="button"
      class="side-group-btn group-title"
      :aria-expanded="expanded"
      :title="label"
      @click="$emit('toggle', $event)"
    >
      <span class="label">{{ label }}</span>
      <Icon name="chev" />
      <span :id="countId" class="count num">{{ count }}</span>
    </button>
    <slot v-if="expanded" />
  </section>
</template>
