<script setup lang="ts">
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
    <p v-if="!ext?.enabled">
      {{
        t(
          "先在本机或远程服务器启动兼容 AICat HTTP v1 规范的消息服务，填写服务地址和服务要求的凭据。更换地址时请重新输入凭据。",
        )
      }}
    </p>
    <form
      class="form"
      id="http-channel-config"
      @input="cancel"
      @submit.prevent="save"
    >
      <label for="http-channel-name">{{ t("渠道名称") }}</label>
      <input
        id="http-channel-name"
        class="field"
        v-model="name"
        :disabled="busy"
        :placeholder="t('留空自动使用服务名称')"
        autocomplete="off"
      />
      <template v-if="!ext?.enabled">
        <label for="http-channel-username">{{ t("账号") }}</label>
        <input
          id="http-channel-username"
          class="field"
          v-model="username"
          :disabled="busy"
          autocomplete="username"
          required
        />
        <label for="http-channel-url">{{ t("服务地址") }}</label>
        <input
          id="http-channel-url"
          class="field"
          v-model="url"
          :disabled="busy"
          placeholder="http://127.0.0.1:8080"
          autocomplete="off"
          spellcheck="false"
          required
        />
        <label for="http-channel-token">Password</label>
        <input
          id="http-channel-token"
          class="field"
          v-model="token"
          :disabled="busy"
          type="password"
          autocomplete="new-password"
          :placeholder="
            channel?.endpoint && channel.endpoint === url.trim()
              ? t('留空保留原凭据')
              : t('密码或 API Key（可选）')
          "
        />
      </template>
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
