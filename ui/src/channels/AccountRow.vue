<script setup lang="ts">
import { computed } from "vue";
import type { ExtensionState, MessagesState } from "../generated/mygo";
import { t } from "../i18n";
import ExtensionHint from "../components/ExtensionHint.vue";
import ToggleSwitch from "../components/ToggleSwitch.vue";
import ChannelWebButton from "../components/ChannelWebButton.vue";

const props = defineProps<{
  account: ExtensionState;
  channel: MessagesState;
  selected: boolean;
  disabled: boolean;
  locked: boolean;
  status: string;
  hint?: string;
}>();
defineEmits<{ select: []; toggle: [] }>();

const name = computed(() => {
  const c = props.channel;
  return c.accountName || c.username || c.accountId;
});
const details = computed(() => {
  const { username, organizationId, accountId } = props.channel;
  const member = username && username !== name.value ? username : accountId;
  return [
    member !== name.value && member,
    organizationId && t("企业 ID {id}", { id: organizationId }),
  ]
    .filter(Boolean)
    .join(" · ");
});
const title = computed(() => {
  const { username, accountId, organizationId } = props.channel;
  return [...new Set([name.value, username, accountId, organizationId])]
    .filter(Boolean)
    .join(" · ");
});
</script>

<template>
  <div class="account-row" :data-account="account.id" :class="{ selected }">
    <div class="fx g8">
      <button
        type="button"
        class="account-name fx g8 flex-1 min0"
        :aria-current="selected ? 'true' : undefined"
        :title="title"
        :disabled="locked"
        @click="$emit('select')"
      >
        <span class="account-avatar" aria-hidden="true">{{
          Array.from(name)[0]?.toUpperCase()
        }}</span>
        <span class="col g4 min0">
          <span class="trunc">{{ name }}</span>
          <span v-if="details" class="account-details ink2 t12">{{
            details
          }}</span>
        </span>
      </button>
      <ChannelWebButton v-if="account.enabled" :id="account.id" />
      <button
        v-if="account.enabling"
        :id="'feature-' + account.id"
        class="btn"
        @click="$emit('toggle')"
      >
        {{ t("取消启用") }}
      </button>
      <template v-else>
        <span class="xd-state-text ink2 t12 flex-none">{{ status }}</span>
        <ToggleSwitch
          :id="'feature-' + account.id"
          :checked="account.enabled"
          :label="t(account.enabled ? '停用 {name}' : '启用 {name}', { name })"
          :disabled="disabled || locked"
          @change="$emit('toggle')"
        />
      </template>
    </div>
    <p v-if="hint" class="account-hint ink2 t12">
      <ExtensionHint :text="hint" />
    </p>
  </div>
</template>

<style scoped>
.account-row {
  padding: 0 10px;
  margin-inline: -10px;
  border-radius: var(--r2);
}
.account-hint {
  padding: 0 0 10px 40px;
  line-height: 1.6;
}
.account-name {
  min-height: 56px;
  padding-block: 8px;
  text-align: left;
}
.account-details {
  white-space: normal;
  overflow-wrap: anywhere;
  line-height: 1.4;
}
.account-name :first-child.trunc {
  font-weight: 550;
}
.account-name:hover .trunc:first-child,
.selected .trunc:first-child {
  color: var(--brand-ink);
}
.account-row.selected {
  background: var(--active);
}
.account-avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 50%;
  color: var(--brand-ink);
  background: var(--brand-soft);
  font-weight: 550;
}
</style>
