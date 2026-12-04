<script setup lang="ts">
defineProps<{ label: string; current?: boolean }>();
</script>

<template>
  <button
    type="button"
    class="side-item"
    :aria-current="current ? 'true' : undefined"
    :title="label"
  >
    <span v-if="$slots.icon" class="side-item-icon" aria-hidden="true">
      <slot name="icon" />
    </span>
    <span class="label">{{ label }}</span>
    <slot />
  </button>
</template>
