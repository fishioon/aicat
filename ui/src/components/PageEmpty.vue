<script setup lang="ts">
import BrandMark from "./BrandMark.vue";

defineProps<{ title: string; description?: string; hideMark?: boolean }>();
</script>

<template>
  <section class="page-empty wrap">
    <div class="empty-heading">
      <BrandMark v-if="!hideMark" />
      <h2>{{ title }}</h2>
    </div>
    <div class="empty-content">
      <p v-if="description">{{ description }}</p>
      <slot />
    </div>
  </section>
</template>

<style scoped>
.page-empty {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  grid-template-rows: 1fr 1fr;
  justify-items: center;
  gap: 8px;
  height: 100%;
  min-height: 0;
  overflow: auto;
  padding: 24px;
  color: var(--ink-2);
  text-align: center;
  text-wrap: balance;
}
.empty-heading {
  align-self: end;
  display: grid;
  justify-items: center;
  gap: 12px;
}
h2 {
  font: 600 var(--t18) / 24px var(--ui);
  color: var(--ink);
}
.empty-content {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 16px;
  max-width: min(100%, 460px);
  min-width: 0;
  font-size: var(--t13);
  line-height: 20px;
}
.empty-content :slotted(.btn) {
  height: auto;
  min-height: var(--control-lg);
  padding-inline: 18px;
  max-width: 100%;
  justify-content: center;
  white-space: normal;
}
</style>
