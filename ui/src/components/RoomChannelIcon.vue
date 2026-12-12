<script setup lang="ts">
import { computed } from "vue";
import { Bot, MessageCircleMore } from "@lucide/vue";
import { channelName, extensionOf } from "../state/desktop";
import { uiOf } from "../extensions";

const props = defineProps<{ channel: string }>();
const name = computed(() => channelName(props.channel));
const image = computed(() => uiOf(extensionOf(props.channel)).iconImage);
</script>
<template>
  <span class="channel-icon" :title="name" :aria-label="name" role="img">
    <Bot v-if="channel === 'wecom'" class="bot" />
    <MessageCircleMore v-else-if="channel === 'wechat-linux'" class="wechat" />
    <img v-else-if="image" :src="image" alt="" />
    <span v-else class="initial">{{ Array.from(name)[0] }}</span>
  </span>
</template>
<style scoped>
.channel-icon {
  display: grid;
  flex: none;
  width: 14px;
  height: 14px;
}
.channel-icon > * {
  width: 100%;
  height: 100%;
}
.bot {
  color: light-dark(#7352b4, #c5a9ff);
}
.wechat {
  color: var(--ok);
}
.initial {
  display: grid;
  place-items: center;
  font-size: 10px;
  line-height: 1;
  background: var(--line);
  border-radius: var(--r1);
}
</style>
