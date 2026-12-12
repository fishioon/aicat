<script setup lang="ts">
import { computed } from "vue";
import { uiOf } from "../extensions";
import type { ExtensionState } from "../generated/mygo";
import Icon from "./Icon.vue";

const props = defineProps<{ extension: ExtensionState }>();
const image = computed(() => uiOf(props.extension).iconImage);
</script>
<template>
  <span class="xicon" :class="{ branded: !!image }" aria-hidden="true">
    <img v-if="image" class="extension-icon" :src="image" alt="" />
    <Icon v-else :name="extension.id" />
  </span>
</template>
