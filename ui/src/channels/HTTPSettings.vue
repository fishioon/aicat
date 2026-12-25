<script setup lang="ts">
import HTTPFields from "./HTTPFields.vue";
import { computed, ref, watch } from "vue";
import ChannelInitialization from "../components/ChannelInitialization.vue";
import { useHTTPRegistration } from "./registration";
import { host } from "../host";
import {
  busy,
  confirmDestructive,
  navigate,
  run,
  say,
  state,
} from "../state/desktop";
import type { ExtensionState } from "../generated/mygo";
import { t } from "../i18n";

const emit = defineEmits<{ saved: [id: string, enable: boolean] }>();
const props = defineProps<{ extension: ExtensionState }>();
const ext = computed(() => props.extension);
const channel = computed(() =>
  ext.value ? state.value?.messageChannels[ext.value.id] : undefined,
);
const name = ref("");
const url = ref("");
const token = ref("");
const username = ref("");
watch(
  () => channel.value?.username,
  (v) => (username.value = v ?? ""),
  { immediate: true },
);
const nameChanged = computed(
  () => name.value.trim() !== (ext.value?.customName ?? ""),
);
const connectionChanged = computed(
  () =>
    username.value.trim() !== channel.value?.username ||
    url.value.trim() !== (channel.value?.endpoint ?? "") ||
    !!token.value,
);
const dirty = computed(() => nameChanged.value || connectionChanged.value);
const renameOnly = computed(
  () => ext.value?.enabled || (nameChanged.value && !connectionChanged.value),
);
defineExpose({ dirty });

watch(
  () => ext.value?.customName,
  (v) => (name.value = v ?? ""),
  { immediate: true },
);
watch(
  () => channel.value?.endpoint,
  (v) => (url.value = v ?? ""),
  { immediate: true },
);

const { register, login, cancel } = useHTTPRegistration();
function save() {
  const id = ext.value?.id;
  if (!id) return;
  const rename = renameOnly.value;
  return register(
    id,
    name.value.trim(),
    url.value.trim(),
    username.value.trim(),
    token.value,
    (savedId) => {
      token.value = "";
      if (rename) say(t("渠道名称已保存"));
      else emit("saved", savedId, true);
    },
  );
}

function remove() {
  const x = ext.value;
  if (!x) return;
  confirmDestructive(
    "删除 HTTP 消息源",
    "移除该 HTTP 消息源配置，已保存的 Room 消息记录会保留。",
    async () => {
      if (await run(() => host.removeHTTPChannel(x.id))) {
        navigate("extensions", {});
        say(t("已删除 {name}", { name: x.name }));
      }
    },
  );
}
</script>

<template>
  <div id="http-channel-settings">
    <h2>{{ t("连接设置") }}</h2>
    <form
      class="form"
      id="http-channel-config"
      @input="cancel"
      @submit.prevent="save"
    >
      <HTTPFields
        prefix="http-channel"
        :enabled="ext.enabled"
        :endpoint="channel?.endpoint"
        v-model:name="name"
        v-model:url="url"
        v-model:username="username"
        v-model:token="token"
      />
      <p class="wide t12 ink2">
        {{
          t(
            ext.enabled
              ? "停用后可修改服务地址和登录凭据。"
              : "更换服务地址后，请重新输入凭据。",
          )
        }}
      </p>
      <div class="acts wide">
        <button
          id="http-channel-save"
          class="btn primary"
          :disabled="busy || !url.trim() || (ext?.enabled && !nameChanged)"
        >
          {{ renameOnly ? t("保存名称") : t("保存并启用") }}
        </button>
        <button
          v-if="!ext?.enabled && channel?.endpoint"
          id="http-channel-remove"
          class="btn"
          type="button"
          :disabled="busy"
          @click="remove"
        >
          {{ t("删除渠道") }}
        </button>
      </div>
    </form>
    <ChannelInitialization v-if="login" :progress="login" />
  </div>
</template>
