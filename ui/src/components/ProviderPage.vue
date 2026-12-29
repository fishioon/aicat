<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch, watchEffect } from "vue";
import {
  state,
  providerDirty,
  errorMessage,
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
import ProviderIcon from "./ProviderIcon.vue";

const saved = computed(() =>
  state.value?.providers.find((p) => p.id === shell.provider),
);
const name = ref("");
const baseUrl = ref("");
const key = ref("");
const saving = ref(false);
const saveError = ref("");
const syncing = ref(false);
const modelQuery = ref("");
let active = true;
onBeforeUnmount(() => {
  active = false;
  providerDirty.value = false;
});
watchEffect(() => {
  providerDirty.value =
    !saving.value &&
    (name.value !== (saved.value?.name ?? "") ||
      baseUrl.value !== (saved.value?.baseUrl ?? "") ||
      key.value !== "");
});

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

const highlightSave = computed(() => !saved.value || providerDirty.value);
const needsKey = computed(
  () =>
    !!saved.value?.keyHint &&
    baseUrl.value.trim().replace(/\/+$/, "") !== saved.value.baseUrl,
);
const incomplete = computed(
  () =>
    !name.value.trim() ||
    !baseUrl.value.trim() ||
    (needsKey.value && !key.value.trim()),
);
const modelBusy = computed(
  () => busy.value || saving.value || syncing.value || !!saved.value?.syncing,
);
const enabled = computed(() => new Set(saved.value?.enabled));
const shownModels = computed(() => {
  const q = modelQuery.value.trim().toLowerCase();
  const all = saved.value?.models.models ?? [];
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
      name.value = saved.value?.name ?? label;
      baseUrl.value = saved.value?.baseUrl ?? baseUrl.value;
      key.value = "";
    }
    say(t("已保存供应商 {name}", { name: label }));
  } catch (error) {
    await refresh().catch(() => {});
    if (active && shell.provider === provider)
      saveError.value = errorMessage(error);
    else problem(t(errorMessage(error).split("\n", 1)[0]));
  } finally {
    saving.value = false;
  }
}

function remove() {
  const id = shell.provider,
    label = saved.value?.name ?? "";
  confirmDestructive(
    t("移除供应商「{name}」？", { name: label }),
    "删除保存的接口地址和 API Key。指向 aicat 的 Agent 将无法再调用这个供应商。",
    async () => {
      if (await run(() => host.deleteProvider(id))) {
        say(t("已移除 {name}", { name: label }));
        if (active && shell.route === "provider" && shell.provider === id)
          navigate("overview");
      }
    },
    t("移除 {name}", { name: label }),
  );
}

async function sync() {
  if (modelBusy.value) return;
  const id = shell.provider;
  syncing.value = true;
  try {
    await host.syncProviderModels(id);
    await refresh();
    const n =
      state.value?.providers.find((p) => p.id === id)?.models.models.length ??
      0;
    say(t("已同步 {n} 个模型", { n }));
  } catch (error) {
    await refresh().catch(() => {});
    if (!saved.value?.models.error || shell.provider !== id) problem(error);
  } finally {
    syncing.value = false;
  }
}

const modelStatus = computed(() => {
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
  if (saveError.value) {
    const [summary, ...detail] = saveError.value.split("\n");
    return { kind: "bad", text: t(summary), detail: detail.join("\n") };
  }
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
        detail: p.models.error,
        text: t("{host} 拒绝了密钥，请检查 API Key。", where),
      };
    if (k === "network")
      return {
        kind: "bad",
        detail: p.models.error,
        text: t("连不上 {host}。请检查接口地址和网络。", where),
      };
    return {
      kind: "warn",
      detail: p.models.error,
      text: t("未找到模型列表，请检查接口地址。"),
    };
  }
  return p.models.syncedAt
    ? { kind: "ok", text: t("模型列表可用") }
    : undefined;
});

async function setModels(ids: string[], on: boolean) {
  if (modelBusy.value || !saved.value) return;
  const next = new Set(enabled.value);
  for (const id of ids) on ? next.add(id) : next.delete(id);
  const models = saved.value.models.models
    .map((m) => m.id)
    .filter((id) => next.has(id));
  const id = saved.value.id;
  await run(() => host.setProviderModels(id, models));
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
      :title="saved ? saved.name : t('添加供应商')"
      title-class="provider-heading"
    >
      <template #title
        ><ProviderIcon v-if="saved" :image="saved.icon" />{{
          saved ? saved.name : t("添加供应商")
        }}</template
      >
    </MainHeader>
    <div class="main-scroll">
      <div class="ov">
        <div class="provider-content">
          <form @submit.prevent="!incomplete && save()">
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
                  saved?.keyHint && !needsKey
                    ? t('已保存 ····{hint}，留空保持不变', {
                        hint: saved.keyHint,
                      })
                    : 'API Key'
                "
                autocomplete="off"
              />
            </div>
            <p class="provider-key-note">
              {{
                needsKey
                  ? t("更改接口地址后，请重新输入 API Key。")
                  : t("密钥仅保存在本机。")
              }}
            </p>
            <div class="acts">
              <button
                id="provider-save"
                type="submit"
                class="btn"
                :class="{ primary: highlightSave }"
                :disabled="incomplete || modelBusy"
              >
                {{ t(saving ? "正在保存…" : saved ? "保存连接设置" : "添加") }}
              </button>
              <button
                v-if="saved"
                id="provider-delete"
                :disabled="modelBusy"
                type="button"
                class="btn danger"
                @click="remove"
              >
                {{ t("移除供应商…") }}
              </button>
            </div>
          </form>
          <div
            v-if="status"
            id="provider-status"
            class="note"
            :class="status.kind"
          >
            {{ status.text }}
            <span
              v-if="status.kind === 'ok' && modelStatus"
              id="provider-models-status"
            >
              · {{ modelStatus }}</span
            >
            <details v-if="status.detail" :key="status.detail">
              <summary>{{ t("诊断详情") }}</summary>
              <pre class="wrap">{{ status.detail }}</pre>
            </details>
          </div>
          <section
            v-if="saved"
            class="model-list"
            id="provider-models"
            :aria-busy="modelBusy"
          >
            <header>
              <strong>{{ t("模型列表") }}</strong>
              <span v-if="saved.models.models.length" class="model-immediate">{{
                t("勾选立即生效")
              }}</span>
              <span v-if="status?.kind !== 'ok'" id="provider-models-status">{{
                modelStatus
              }}</span>
              <button
                id="provider-sync"
                class="btn"
                :disabled="modelBusy"
                @click="sync"
              >
                {{ t("重新同步") }}
              </button>
            </header>
            <details v-if="saved.models.error" id="provider-models-error">
              <summary>{{ t("供应商的回答") }}</summary>
              {{ saved.models.error }}
            </details>
            <template v-if="saved.models.models.length">
              <div
                v-if="
                  saved.models.models.length > 1 ||
                  modelQuery ||
                  saved.models.error
                "
                class="model-tools"
              >
                <span id="provider-models-enabled">{{
                  modelQuery.trim()
                    ? t("匹配 {total} 项 · 已启用 {n} 项", {
                        total: shownModels.length,
                        n: shownEnabled,
                      })
                    : t("已启用 {n} / {total}", {
                        n: saved.enabled.length,
                        total: saved.models.models.length,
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
                  {{ t("全部启用") }}
                </button>
                <button
                  id="provider-models-none"
                  class="btn"
                  :disabled="modelBusy || !shownEnabled"
                  @click="tickShown(false)"
                >
                  {{ t("全部停用") }}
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
                    /><span>{{ m.id }}</span>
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
              <p v-if="saved.picked">
                {{ t("新增模型会自动启用，已禁用的模型保持关闭。") }}
              </p>
            </template>
          </section>
        </div>
      </div>
    </div>
  </div>
</template>
