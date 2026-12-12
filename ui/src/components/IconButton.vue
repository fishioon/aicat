<script setup lang="ts">
import Icon from "./Icon.vue";

defineProps<{ icon: string; label: string; hideTitle?: boolean }>();
defineEmits<{ click: [event: MouseEvent] }>();
</script>

<template>
  <button
    type="button"
    class="icon-btn"
    :aria-label="label"
    :title="hideTitle ? undefined : label"
    @click="$emit('click', $event)"
  >
    <Icon :name="icon" />
  </button>
</template>
