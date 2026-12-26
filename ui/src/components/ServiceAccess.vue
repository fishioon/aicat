<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { host } from "../host";
import { t } from "../i18n";
import { errorMessage, proxyAddress } from "../state/desktop";
import {
  defaultAgent,
  allModels,
  providerAction,
  visibleAccounts,
} from "../state/room-models";
import Seg from "./Seg.vue";
import Icon from "./Icon.vue";
import IconButton from "./IconButton.vue";

const options = [
  ["models", "模型 API"],
  ["mcp", "MCP 服务"],
] as const;
const active = ref<"models" | "mcp">("models");
const dialog = ref<HTMLDialogElement>();
const url = computed(
  () =>
    "http://" + proxyAddress() + (active.value === "models" ? "/v1" : "/mcp"),
);
const selection = ref("");
const model = computed(() => {
  const ids = allModels.value;
  const preferred = defaultAgent.value?.defaultModel;
  if (ids.has(selection.value)) return selection.value;
  if (preferred && ids.has(preferred)) return preferred;
  return ids.values().next().value ?? "";
});
const example = computed(() => {
  if (active.value !== "models") return "Authorization: Bearer <token>";
  const source = visibleAccounts.value.find(({ account }) =>
    model.value.startsWith(account.id + "/"),
  );
  const chat = source && !source.account.apis.includes("responses");
  const input = chat
    ? { messages: [{ role: "user", content: "Hello" }] }
    : { input: "Hello" };
  return `POST ${url.value}/${chat ? "chat/completions" : "responses"}\nContent-Type: application/json\n\n${JSON.stringify({ model: model.value, ...input }, null, 2)}`;
});
const feedback = ref("");
let feedbackTimer: ReturnType<typeof setTimeout> | undefined;
onUnmounted(() => clearTimeout(feedbackTimer));
function open() {
  feedback.value = "";
  dialog.value?.showModal();
}

defineExpose({ open });

async function copyField(text?: string) {
  clearTimeout(feedbackTimer);
  try {
    if (text === undefined) await host.copyMCPToken();
    else await host.copyText(text);
    feedback.value = text === undefined ? t("已复制令牌") : t("已复制");
    feedbackTimer = setTimeout(() => (feedback.value = ""), 2200);
  } catch (error) {
    feedback.value = errorMessage(error);
  }
}
</script>

<template>
  <dialog id="service-access" ref="dialog" aria-labelledby="access-title">
    <div class="fx between">
      <h2 id="access-title">{{ t("接入指南") }}</h2>
      <span role="status" class="t12">{{ feedback }}</span>
      <IconButton icon="x" :label="t('关闭')" @click="dialog?.close()" />
    </div>
    <Seg
      class="service-switch"
      v-model="active"
      :options="options"
      label="本机接入"
      id-prefix="service-"
      @update:model-value="feedback = ''"
    />
    <p>
      {{
        active === "models"
          ? t("在本机应用中选择 OpenAI 兼容接口，填入以下地址和模型 ID。")
          : t("仅限本机。令牌允许应用查询流量、发送消息，请只分享给可信应用。")
      }}
    </p>
    <dl>
      <dt>{{ active === "models" ? "Base URL" : "URL" }}</dt>
      <dd>
        <code class="sel-text wrap">{{ url }}</code>
        <IconButton
          icon="copy"
          :id="'copy-' + active + '-url'"
          :label="t('复制地址')"
          @click="copyField(url)"
        />
      </dd>
      <template v-if="active === 'models'">
        <dt>
          <label :for="model ? 'api-model' : undefined">{{
            t("模型 ID")
          }}</label>
        </dt>
        <dd v-if="model">
          <select
            class="field"
            id="api-model"
            :value="model"
            @change="
              selection = ($event.target as HTMLSelectElement).value;
              feedback = '';
            "
          >
            <option v-for="id in allModels" :key="id" :value="id">
              {{ id }}
            </option>
          </select>
          <IconButton
            id="copy-model"
            icon="copy"
            :label="t('复制模型 ID')"
            @click="copyField(model)"
          />
        </dd>
        <dd v-else>
          {{ t("暂无可用的对话模型。") }}
          <button
            class="link"
            @click="
              dialog?.close();
              providerAction.run();
            "
          >
            {{ providerAction.label }}
          </button>
        </dd>
        <dt>API Key</dt>
        <dd>{{ t("无需密钥。若应用要求必填，可填 aicat。") }}</dd>
      </template>
      <template v-else>
        <dt>{{ t("传输方式") }}</dt>
        <dd>Streamable HTTP</dd>
        <dt>Bearer Token</dt>
        <dd>
          <code>••••••••••••</code>
          <button id="copy-mcp-token" class="btn" @click="copyField()">
            <Icon name="copy" />{{ t("复制令牌") }}
          </button>
        </dd>
      </template>
    </dl>
    <details :key="active" v-if="active === 'mcp' || model">
      <summary>
        {{ active === "models" ? t("查看调用示例") : t("查看请求头示例") }}
      </summary>
      <pre class="sel-text wrap">{{ example }}</pre>
    </details>
  </dialog>
</template>

<style scoped>
.service-switch {
  display: flex;
  margin: 20px 0 14px;
}
.service-switch :deep(button) {
  flex: 1;
}
dialog code,
pre {
  font: var(--t12) / 1.6 var(--code);
}
dialog {
  width: min(488px, 92vw);
  padding: 24px;
}
#copy-mcp-token {
  color: var(--brand-ink);
}
dl {
  border-top: 1px solid var(--line);
  padding: 6px 0;
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  margin: 18px 0 0;
}
dt,
dd {
  display: flex;
  align-items: center;
  min-height: 46px;
  padding: 8px 0;
}
dt {
  color: var(--ink-2);
  padding-right: 16px;
}
dd {
  gap: 8px;
  justify-content: space-between;
}
select.field {
  max-width: none;
  flex: 1;
  min-width: 0;
}
details {
  border-top: 1px solid var(--line);
  padding-top: 12px;
}
summary {
  cursor: pointer;
  color: var(--ink-2);
}
pre {
  white-space: pre-wrap;
  background: var(--sunken);
  padding: 12px;
  margin-top: 10px;
  border-radius: var(--r1);
}
[role="status"] {
  margin: 0 8px 0 auto;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
</style>
