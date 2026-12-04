<script setup lang="ts">
import { t } from "../i18n";
defineProps<{
  title?: string;
  titleId?: string;
  titleClass?: string;
}>();
</script>

<template>
  <header class="main-header">
    <slot name="leading">
      <div
        class="mh-left"
        id="breadcrumb"
        :aria-label="title ? t('当前位置') + ' ' + title : undefined"
      >
        <h1 :id="titleId" class="mh-title" :class="titleClass" :title="title">
          <slot name="title">{{ title }}</slot>
        </h1>
        <slot name="context" />
      </div>
    </slot>
    <span class="grow"></span>
    <div v-if="$slots.actions" class="mh-right">
      <slot name="actions" />
    </div>
  </header>
</template>
