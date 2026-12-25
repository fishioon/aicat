<script setup lang="ts">
import { computed } from "vue";
import Icon from "./Icon.vue";

const props = defineProps<{
  label: string;
  count: number;
  expanded: boolean;
  buttonId?: string;
  countId?: string;
}>();
const expandable = computed(() => props.count > 0);
defineEmits<{ toggle: [event: MouseEvent] }>();
</script>

<template>
  <section class="side-group">
    <div class="fx">
      <component
        :is="expandable ? 'button' : 'div'"
        :id="buttonId"
        :type="expandable ? 'button' : undefined"
        class="side-group-btn group-title"
        :aria-expanded="expandable ? expanded : undefined"
        :title="label"
        @click="expandable && $emit('toggle', $event)"
      >
        <span class="label">{{ label }}</span>
        <Icon name="chev" />
        <span v-if="!$slots.actions" :id="countId" class="count num">{{
          count
        }}</span>
      </component>
      <slot name="actions" />
    </div>
    <slot v-if="expandable && expanded" />
  </section>
</template>
