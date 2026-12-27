<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import {
  state,
  shell,
  navigate,
  run,
  confirmDestructive,
  say,
  problem,
  refresh,
  busy,
} from "../state/desktop";
import { host } from "../host";
import { t, locale } from "../i18n";
import MainHeader from "./MainHeader.vue";
import { accountProviders, openProvider } from "../state/room-models";
import ProviderLogin from "./ProviderLogin.vue";
import ProviderIcon from "./ProviderIcon.vue";

const saved = computed(() =>
  state.value?.providers.find((p) => p.id === shell.provider),
);
const native = computed(() =>
  accountProviders.value.find((x) => x.account.id === shell.provider),
);
const account = computed(() => native.value?.account);
const managing = ref(false);
const catalog = computed(() =>
  account.value
    ? account.value.models.map((m) => ({
        id: m.model,
        name: m.displayName,
        kind: "chat",
      }))
    : (saved.value?.models.models ?? []),
);
const name = ref("");
const baseUrl = ref("");
const key = ref("");
const saving = ref(false);
const saveError = ref("");
const syncing = ref(false);
const modelQuery = ref("");
let active = true;
onBeforeUnmount(() => (active = false));

watch(
  [() => shell.provider, () => saved.value?.baseUrl, () => saved.value?.name],
  () => {
    name.value = saved.value?.name ?? "";
    baseUrl.value = saved.value?.baseUrl ?? "";
    key.value = "";
  },
  { immediate: true },
);
watch([name, baseUrl, key], () => (saveError.value = ""));
watch(
  () => shell.provider,
  () => (modelQuery.value = ""),
);

const highlightSave = computed(
  () =>
    !saved.value ||
    name.value !== saved.value.name ||
    baseUrl.value !== saved.value.baseUrl ||
    key.value !== "",
);
const incomplete = computed(() => !name.value.trim() || !baseUrl.value.trim());
const modelBusy = computed(
  () =>
    busy.value ||
    saving.value ||
    syncing.value ||
    !!saved.value?.syncing ||
    managing.value ||
    !!account.value?.checking,
);
const enabled = computed(
  () => new Set(account.value?.enabled ?? saved.value?.enabled),
);
const shownModels = computed(() => {
  const q = modelQuery.value.trim().toLowerCase();
  const all = catalog.value;
  return q
    ? all.filter((m) => (m.id + " " + (m.name ?? "")).toLowerCase().includes(q))
    : all;
});
const shownEnabled = computed(
  () => shownModels.value.filter((m) => enabled.value.has(m.id)).length,
);

async function save() {
  if (modelBusy.value) return;
  const label = name.value.trim(),
    provider = shell.provider;
  saving.value = true;
  saveError.value = "";
  try {
    const id = await host.saveProvider({
      id: saved.value?.id ?? "",
      name: name.value,
      baseUrl: baseUrl.value,
      key: key.value,
    });
    await refresh();
    if (active && shell.provider === provider) {
      shell.provider = id;
      key.value = "";
    }
    say(t("已保存供应商 {name}", { name: label }));
  } catch (error) {
    await refresh().catch(() => {});
    if (active && shell.provider === provider)
      saveError.value = error instanceof Error ? error.message : String(error);
    else problem(error);
  } finally {
    saving.value = false;
  }
}

function remove() {
  const id = shell.provider,
    label = saved.value?.name ?? "";
  confirmDestructive(
    "移除供应商",
    "删除保存的接口地址和 API Key。指向 aicat 的 Agent 将无法再调用这个供应商。",
    async () => {
      if (await run(() => host.deleteProvider(id))) {
        say(t("已移除 {name}", { name: label }));
        if (active && shell.route === "provider" && shell.provider === id)
          navigate("overview");
      }
    },
  );
}

async function sync() {
  if (modelBusy.value) return;
  const id = shell.provider;
  syncing.value = true;
  try {
    if (native.value)
      await host.providerAccount(native.value.agent.id, "refresh");
    else await host.syncProviderModels(id);
    await refresh();
    const n = catalog.value.length;
    say(t("已同步 {n} 个模型", { n }));
  } catch (error) {
    await refresh().catch(() => {});
    problem(error);
  } finally {
    syncing.value = false;
  }
}

const modelStatus = computed(() => {
  if (account.value)
    return syncing.value
      ? t("正在同步…")
      : t("由 {agent} 提供", { agent: native.value!.agent.name });
  const p = saved.value;
  if (!p) return "";
  if (p.syncing || syncing.value) return t("正在同步…");
  if (!p.models.syncedAt) return p.models.error ? "" : t("尚未同步");
  return t("{n} 个模型 · {time} 同步", {
    n: p.models.models.length,
    time: new Date(p.models.syncedAt).toLocaleString(locale.value),
  });
});

const status = computed(() => {
  if (saving.value)
    return { kind: "plain", text: t("正在验证接口地址和密钥…") };
  if (saveError.value) return { kind: "bad", text: saveError.value };
  const p = saved.value;
  if (!p) return undefined;
  if (p.syncing || syncing.value)
    return { kind: "plain", text: t("正在验证接口地址和密钥…") };
  if (p.models.error) {
    const where = { host: new URL(p.baseUrl).host };
    const k = p.models.errorKind || "endpoint";
    if (k === "auth")
      return {
        kind: "bad",
        text: t("{host} 拒绝了密钥，请检查 API Key。", where),
      };
    if (k === "network")
      return {
        kind: "bad",
        text: t("连不上 {host}。请检查接口地址和网络。", where),
      };
    return { kind: "warn", text: t("未找到模型列表，请检查接口地址。") };
  }
  return p.models.syncedAt
    ? { kind: "ok", text: t("模型列表可用") }
    : undefined;
});

async function setModels(ids: string[], on: boolean) {
  if (modelBusy.value || (!saved.value && !account.value)) return;
  const next = new Set(enabled.value);
  for (const id of ids) on ? next.add(id) : next.delete(id);
  const models = catalog.value.map((m) => m.id).filter((id) => next.has(id));
  const id = shell.provider,
    agent = native.value?.agent.id;
  await run(() =>
    agent
      ? host.setAccountModels(agent, models)
      : host.setProviderModels(id, models),
  );
}

async function toggleModel(model: string, event: Event) {
  const input = event.target as HTMLInputElement;
  const focused = document.activeElement === input;
  await setModels([model], input.checked);
  if (input.isConnected) {
    input.checked = enabled.value.has(model);
    if (focused && document.activeElement === document.body)
      input.focus({ preventScroll: true });
  }
}

const tickShown = (on: boolean) =>
  void setModels(
    shownModels.value.map((m) => m.id),
    on,
  );
</script>
<template>
  <div class="main main-col" id="provider">
    <MainHeader
      :title="account?.name ?? saved?.name ?? t('添加供应商')"
      title-class="provider-heading"
    >
      <template #title
        ><ProviderIcon v-if="account" fallback="person" /><ProviderIcon
          v-else-if="saved"
          :image="saved.icon"
        />{{ account?.name ?? saved?.name ?? t("添加供应商") }}</template
      >
    </MainHeader>
    <div class="main-scroll">
      <div class="ov">
        <div class="provider-content">
          <ProviderLogin
            v-if="native"
            :key="native.agent.id"
            v-bind="native"
            @pending="managing = $event"
          />
          <template v-if="!saved && !account">
            <div
              v-for="entry in accountProviders"
              :key="entry.account.id"
              class="row"
            >
              <div>
                <h2>{{ entry.account.name }}</h2>
                <p>{{ t("由 {agent} 提供", { agent: entry.agent.name }) }}</p>
              </div>
              <button
                type="button"
                class="btn"
                :data-add-provider="entry.account.id"
                @click="openProvider(entry.account.id)"
              >
                {{
                  entry.account.listed
                    ? t("查看配置")
                    : entry.account.linked
                      ? t("使用已登录账号")
                      : t("账号登录")
                }}
              </button>
            </div>
            <h2 class="api-title">{{ t("使用 API Key") }}</h2>
          </template>
          <form v-if="!account" @submit.prevent="!incomplete && save()">
            <div class="form provider-form">
              <label for="provider-name">{{ t("名称", {}, "provider") }}</label>
              <input
                id="provider-name"
                v-model="name"
                :disabled="saving"
                class="field"
                maxlength="40"
                autocomplete="off"
                spellcheck="false"
                required
              />
              <label for="provider-url">{{ t("接口地址") }}</label>
              <input
                id="provider-url"
                v-model="baseUrl"
                :disabled="saving"
                class="field code"
                placeholder="https://"
                autocomplete="off"
                spellcheck="false"
                required
              />
              <label for="provider-key">API Key</label>
              <input
                id="provider-key"
                v-model="key"
                :disabled="saving"
                class="field code"
                type="password"
                :placeholder="
                  saved
                    ? t('已保存 ····{hint}，留空保持不变', {
                        hint: saved.keyHint,
                      })
                    : 'API Key'
                "
                autocomplete="off"
              />
            </div>
            <p class="provider-key-note">{{ t("密钥仅保存在本机。") }}</p>
            <div class="acts">
              <button
                id="provider-save"
                type="submit"
                class="btn"
                :class="{ primary: highlightSave }"
                :disabled="incomplete || modelBusy"
              >
                {{ t(saving ? "正在保存…" : saved ? "保存" : "添加") }}
              </button>
              <button
                v-if="saved"
                id="provider-delete"
                :disabled="modelBusy"
                type="button"
                class="btn danger"
                @click="remove"
              >
                {{ t("移除") }}
              </button>
            </div>
          </form>
          <p
            v-if="status"
            id="provider-status"
            class="note"
            :class="status.kind"
          >
            {{ status.text }}
          </p>
          <section
            v-if="saved || (account?.listed && account.models.length)"
            class="model-list"
            id="provider-models"
            :aria-busy="modelBusy"
          >
            <header>
              <strong>{{ t("模型列表") }}</strong>
              <span id="provider-models-status">{{ modelStatus }}</span>
              <button
                id="provider-sync"
                class="btn"
                :disabled="modelBusy"
                @click="sync"
              >
                {{ t("重新同步") }}
              </button>
            </header>
            <details v-if="saved?.models.error" id="provider-models-error">
              <summary>{{ t("供应商的回答") }}</summary>
              {{ saved.models.error }}
            </details>
            <template v-if="catalog.length">
              <div class="model-tools">
                <span id="provider-models-enabled">{{
                  t("已启用 {n} / {total}", {
                    n: enabled.size,
                    total: catalog.length,
                  })
                }}</span>
                <input
                  id="provider-models-filter"
                  v-model="modelQuery"
                  class="field"
                  :placeholder="t('筛选模型')"
                  autocomplete="off"
                  spellcheck="false"
                />
                <button
                  id="provider-models-all"
                  class="btn"
                  :disabled="modelBusy || shownEnabled === shownModels.length"
                  @click="tickShown(true)"
                >
                  {{ t("全选") }}
                </button>
                <button
                  id="provider-models-none"
                  class="btn"
                  :disabled="modelBusy || !shownEnabled"
                  @click="tickShown(false)"
                >
                  {{ t("全不选") }}
                </button>
              </div>
              <ul>
                <li
                  v-for="m in shownModels"
                  :key="m.id"
                  :title="m.name || m.id"
                >
                  <label class="code">
                    <input
                      type="checkbox"
                      :value="m.id"
                      :checked="enabled.has(m.id)"
                      :disabled="modelBusy"
                      @change="toggleModel(m.id, $event)"
                    /><span>{{ account ? m.name || m.id : m.id }}</span>
                    <small v-if="m.kind === 'image'" class="dim">{{
                      t("生图")
                    }}</small>
                    <small v-else-if="m.kind === 'other'" class="dim">{{
                      t("其他")
                    }}</small>
                  </label>
                </li>
              </ul>
              <p v-if="!shownModels.length" class="dim">
                {{ t("没有匹配的模型") }}
              </p>
              <p v-if="saved?.picked || account?.listed">
                {{ t("新增模型会自动启用，已禁用的模型保持关闭。") }}
              </p>
            </template>
          </section>
        </div>
      </div>
    </div>
  </div>
</template>
<style scoped>
.api-title {
  font: 500 var(--t13) var(--ui);
  margin: 24px 0 16px;
}
</style>
