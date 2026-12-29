<script setup lang="ts">
import { computed, ref } from "vue";

const props = defineProps<{ channel: string; src?: string }>();
const failed = ref<string>();
const showImage = computed(() => props.src && props.src !== failed.value);
</script>

<template>
  <span :class="{ 'channel-app': showImage }" aria-hidden="true">
    <template v-if="showImage">
      <img :src="src" alt="" @error="failed = src" />
      <span v-if="channel === 'wecom'" class="bot-badge"></span>
    </template>
    <slot v-else />
  </span>
</template>

<style scoped>
.channel-app {
  position: relative;
  border: 0;
  background: transparent;
}
img,
.channel-app::after {
  position: absolute;
  inset: 0;
}
.channel-app:not(.macos-icon) img,
.channel-app:not(.macos-icon)::after {
  border-radius: 23%;
}
img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}
.channel-app:not(.macos-icon)::after {
  content: "";
  box-shadow: inset 0 0 0 var(--hairline) var(--line);
}
.channel-app.macos-icon {
  overflow: hidden;
  border-radius: 0;
}
/* The macOS tile occupies the central 824 px of a 1024 px canvas. */
.macos-icon img {
  transform: scale(calc(1024 / 824));
}
.bot-badge {
  position: absolute;
  z-index: 1;
  bottom: -1px;
  right: -1px;
  width: max(10px, 46%);
  aspect-ratio: 1;
  background: url("../extensions/wecom/assets/bot.svg") center / contain
    no-repeat;
}
</style>
