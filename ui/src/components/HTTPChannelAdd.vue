<script setup lang="ts">
import { ref } from "vue";
import { ArrowUpRight } from "@lucide/vue";
import { t } from "../i18n";
import { host } from "../host";
import ChannelInitialization from "./ChannelInitialization.vue";
import { useHTTPRegistration } from "../channels/registration";
import { shell, busy, problem } from "../state/desktop";

const emit = defineEmits<{ added: [id: string] }>();

const name = ref("");
const rawURL = ref("");
const username = ref("");
const token = ref("");

const supportedServices = [
  {
    name: "Linux 微信",
    summary:
      "在本地容器或远程服务器上运行 Linux 微信，通过 HTTP v1 接入消息与发送。",
    url: "https://github.com/fishioon/aicat-wechat-linux",
  },
];

const { register, login, cancel } = useHTTPRegistration();
function addHTTPChannel() {
  return register(
    "",
    name.value.trim(),
    rawURL.value.trim(),
    username.value.trim(),
    token.value.trim(),
    (id) => {
      shell.httpChannelAddOpen = false;
      emit("added", id);
    },
  );
}
</script>

<template>
  <div class="xd">
    <header class="xd-head-below col">
      <h1 class="xd-page-title">{{ t("接入 HTTP 消息源") }}</h1>
      <p class="lede">
        {{ t("连接本机容器或远程服务器上运行的标准 AICat HTTP v1 消息服务。") }}
      </p>
    </header>
    <section class="extension-panel">
      <form
        class="form"
        id="http-channel-add-form"
        @input="cancel"
        @submit.prevent="addHTTPChannel"
      >
        <label for="http-add-name">{{ t("渠道名称") }}</label>
        <input
          id="http-add-name"
          class="field"
          v-model="name"
          :disabled="busy"
          :placeholder="t('留空自动使用服务名称')"
          autocomplete="off"
        />
        <label for="http-add-url">{{ t("服务地址") }}</label>
        <input
          id="http-add-url"
          class="field"
          v-model="rawURL"
          :disabled="busy"
          placeholder="http://127.0.0.1:8080"
          autocomplete="off"
          spellcheck="false"
          required
        />
        <label for="http-add-username">Username</label>
        <input
          id="http-add-username"
          class="field"
          v-model="username"
          :disabled="busy"
          placeholder="alice"
          autocomplete="off"
          spellcheck="false"
          required
        />
        <label for="http-add-token">Token</label>
        <input
          id="http-add-token"
          class="field"
          v-model="token"
          :disabled="busy"
          type="password"
          autocomplete="new-password"
          :placeholder="t('Bearer Token（可选）')"
        />
        <div class="acts wide">
          <button
            id="http-channel-add"
            class="btn primary"
            :disabled="busy || !rawURL.trim() || !username.trim()"
          >
            {{ t("添加消息源") }}
          </button>
          <button
            class="btn"
            type="button"
            @click="shell.httpChannelAddOpen = false"
          >
            {{ t("返回扩展") }}
          </button>
        </div>
      </form>
      <ChannelInitialization v-if="login" :progress="login" />

      <div class="supported-services">
        <h2 class="supported-title">{{ t("支持该协议的服务") }}</h2>
        <ul class="supported-list">
          <li
            v-for="item in supportedServices"
            :key="item.url"
            class="supported-item"
          >
            <div class="supported-info">
              <div class="supported-name">{{ t(item.name) }}</div>
              <p class="t12 ink3">{{ t(item.summary) }}</p>
            </div>
            <a
              class="supported-link"
              :href="item.url"
              @click.prevent="host.openLink(item.url).catch(problem)"
            >
              <span>GitHub</span>
              <ArrowUpRight :size="14" aria-hidden="true" />
            </a>
          </li>
        </ul>
      </div>
    </section>
  </div>
</template>

<style scoped>
.supported-services {
  margin-top: 24px;
  padding-top: 18px;
  border-top: 1px solid var(--line);
}
.supported-title {
  margin: 0 0 10px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink-2);
}
.supported-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.supported-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: 8px;
}
.supported-info p {
  margin: 2px 0 0;
}
.supported-name {
  font-weight: 550;
}
.supported-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex: none;
  font-size: 13px;
  color: var(--brand-ink);
  text-decoration: none;
}
.supported-link:hover {
  text-decoration: underline;
}
</style>
