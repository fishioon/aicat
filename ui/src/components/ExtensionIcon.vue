<script setup lang="ts">
import { computed } from "vue";
import { uiOf } from "../extensions";
import type { ExtensionState } from "../generated/mygo";
import ChannelIcon from "./ChannelIcon.vue";
import Icon from "./Icon.vue";

const props = defineProps<{ extension: ExtensionState }>();
const image = computed(() => uiOf(props.extension).iconImage);
</script>
<template>
  <ChannelIcon
    v-if="extension.package || extension.packageFormat === 'http'"
    class="xicon"
    :class="{
      unframed: extension.packageFormat === 'agent' && !extension.iconImage,
    }"
    :channel="extension.id"
    :src="image"
  >
    <Icon :name="extension.id" />
  </ChannelIcon>
  <span v-else class="xicon" :class="{ branded: !!image }" aria-hidden="true">
    <img v-if="image" class="extension-icon" :src="image" alt="" />
    <Icon v-else :name="extension.id" />
  </span>
</template>
