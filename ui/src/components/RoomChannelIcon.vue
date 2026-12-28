<script setup lang="ts">
import { computed } from "vue";
import { channelName, extensionOf } from "../state/desktop";
import { uiOf } from "../extensions";
import ChannelIcon from "./ChannelIcon.vue";

const props = defineProps<{ channel: string }>();
const name = computed(() => channelName(props.channel));
const image = computed(() => uiOf(extensionOf(props.channel)).iconImage);
</script>
<template>
  <span class="channel-icon" :title="name" :aria-label="name" role="img">
    <ChannelIcon :channel="channel" :src="image">
      <span class="initial">{{ Array.from(name)[0] }}</span>
    </ChannelIcon>
  </span>
</template>
<style scoped>
.channel-icon {
  display: grid;
  flex: none;
  width: var(--icon-sm);
  height: var(--icon-sm);
}
.initial {
  height: 100%;
  display: grid;
  place-items: center;
  font-size: 10px;
  line-height: 1;
  background: var(--line);
  border-radius: var(--r1);
}
</style>
