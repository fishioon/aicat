<script setup lang="ts">
const props = defineProps<{
  checked: boolean;
  label: string;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [checked: boolean] }>();
</script>

<template>
  <button
    type="button"
    role="switch"
    class="switch"
    :aria-label="label"
    :aria-checked="checked"
    :disabled="disabled"
    @click="emit('change', !props.checked)"
  ></button>
</template>
