<script setup lang="ts">
import { ref } from "vue";
import Icon from "./Icon.vue";

defineProps<{
  id: string;
  label: string;
  shortcut?: string;
  type?: "search" | "text";
}>();
const query = defineModel<string>({ required: true });
const emit = defineEmits<{ focus: []; escape: [event: KeyboardEvent] }>();
const input = ref<HTMLInputElement | null>(null);
defineExpose({ focus: () => input.value?.focus() });
</script>

<template>
  <label class="search">
    <Icon name="search" />
    <input
      :id="id"
      :type="type"
      ref="input"
      v-model="query"
      class="field"
      :aria-label="label"
      :placeholder="label"
      autocomplete="off"
      spellcheck="false"
      @focus="emit('focus')"
      @keydown.esc="emit('escape', $event)"
    />
    <kbd v-if="shortcut">{{ shortcut }}</kbd>
  </label>
</template>
