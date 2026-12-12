<script setup lang="ts">
defineProps<{ channel: string; src: string }>();
</script>

<template>
  <span class="channel-app" aria-hidden="true">
    <img :src="src" alt="" />
    <span v-if="channel === 'wecom'" class="bot-badge"></span>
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
  border-radius: 23%;
}
img {
  width: 100%;
  height: 100%;
}
.channel-app::after {
  content: "";
  box-shadow: inset 0 0 0 var(--hairline) var(--line);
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
