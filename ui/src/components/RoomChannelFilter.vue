<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import { Check, ChevronDown, Layers } from "@lucide/vue";
import { channelName } from "../state/desktop";
import { t } from "../i18n";
import IconButton from "./IconButton.vue";
import RoomChannelIcon from "./RoomChannelIcon.vue";

const props = defineProps<{
  channels: { id: string; name: string; count: number }[];
  total: number;
}>();
const selected = defineModel<string[]>({ required: true });
const open = ref(false);
const root = ref<HTMLElement>();
const trigger = ref<HTMLButtonElement>();
const popup = ref<HTMLElement>();
const label = computed(() => {
  const ids = selected.value;
  if (!ids.length) return t("全部渠道");
  return ids.length === 1
    ? channelName(ids[0])
    : t("已选 {n} 个渠道", { n: ids.length });
});
const options = computed(() => [
  { id: "", name: t("全部渠道"), count: props.total },
  ...props.channels,
]);
function checked(id: string) {
  return id ? selected.value.includes(id) : !selected.value.length;
}
function close() {
  open.value = false;
  trigger.value?.focus();
}
function select(id: string) {
  if (!id) {
    selected.value = [];
    close();
    return;
  }
  selected.value = checked(id)
    ? selected.value.filter((v) => v !== id)
    : [...selected.value, id];
}
function outside(event: PointerEvent) {
  if (!root.value?.contains(event.target as Node)) open.value = false;
}
watch(open, async (value, _, onCleanup) => {
  if (!value) return;
  document.addEventListener("pointerdown", outside, true);
  onCleanup(() => document.removeEventListener("pointerdown", outside, true));
  await nextTick();
  popup.value
    ?.querySelector<HTMLButtonElement>('[aria-checked="true"]')
    ?.focus();
});
function step(delta: number) {
  const buttons = Array.from(popup.value!.querySelectorAll("button"));
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement);
  buttons[(current + delta + buttons.length) % buttons.length]?.focus();
}
</script>
<template>
  <div ref="root" class="channel-filter">
    <button
      id="room-channel-filter"
      ref="trigger"
      type="button"
      class="btn ghost"
      :class="{ filtered: selected.length }"
      :title="
        selected.length ? selected.map(channelName).join(', ') : t('筛选渠道')
      "
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="open = !open"
      @keydown.down.prevent="open = true"
    >
      <span>{{ label }}</span><ChevronDown :size="14" />
    </button>
    <IconButton
      v-if="selected.length"
      id="room-channel-clear"
      icon="x"
      :label="t('清除筛选')"
      @click="select('')"
    />
    <div
      v-if="open"
      ref="popup"
      class="menu channels"
      role="menu"
      :aria-label="t('筛选渠道')"
      @keydown.esc.stop.prevent="close"
      @keydown.down.prevent="step(1)"
      @keydown.up.prevent="step(-1)"
      @keydown.tab="open = false"
    >
      <button
        v-for="option in options"
        :key="option.id"
        type="button"
        role="menuitemcheckbox"
        :data-channel="option.id"
        :aria-checked="checked(option.id)"
        :title="option.name"
        @click="select(option.id)"
      >
        <RoomChannelIcon
          v-if="option.id"
          :channel="option.id"
          aria-hidden="true"
        />
        <Layers v-else :size="16" aria-hidden="true" />
        <span>{{ option.name }}</span>
        <span class="num">{{ option.count }}</span>
        <i><Check v-if="checked(option.id)" :size="12" :stroke-width="3" /></i>
      </button>
    </div>
  </div>
</template>
<style scoped>
.channel-filter {
  position: relative;
  display: flex;
  align-items: center;
  flex: none;
  margin: 1px 0 5px;
}
.channel-filter .btn {
  padding: 0 8px;
  min-width: 0;
  color: var(--ink-2);
}
.channel-filter .filtered,
.channels button[aria-checked="true"] {
  color: var(--brand-ink);
  background: var(--brand-soft);
}
.channel-filter .icon-btn {
  color: var(--brand-ink);
}
.channel-filter button > span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.channel-filter svg,
.channels .num {
  flex: none;
}
.channels {
  position: absolute;
  left: 1px;
  top: calc(100% + 4px);
  width: min(100%, 300px);
  max-height: calc(100vh - 180px);
  overflow: auto;
  padding: 5px;
  border-radius: 14px;
}
.channels button {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 34px;
  padding: 0 9px;
  border-radius: 9px;
}
.channels button:first-child {
  position: relative;
  margin-bottom: 9px;
}
.channels button:first-child::after {
  content: "";
  position: absolute;
  inset: auto 8px -5px;
  height: 1px;
  background: var(--line);
}
.channels button + button {
  margin-top: 2px;
}
.channels .channel-icon {
  width: var(--icon-md);
  height: var(--icon-md);
}
.channels .num {
  margin-left: auto;
  color: var(--ink-2);
  font-size: var(--t12);
}
.channels i {
  display: grid;
  place-items: center;
  flex: none;
  width: 15px;
  height: 15px;
  border-radius: 4px;
  border: 1px solid var(--ink-3);
}
.channels [aria-checked="true"] i {
  background: var(--brand-ink);
  border-color: var(--brand-ink);
  color: var(--on-action);
}
</style>
