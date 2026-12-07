<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import MainHeader from "./MainHeader.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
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
import type { MCPServiceInput, MCPServiceProbe } from "../generated/mygo";
import { t } from "../i18n";

const saved = computed(() =>
  state.value?.mcpServices.find((s) => s.name === shell.mcp),
);

const transport = ref<"http" | "stdio">("http");
const name = ref("");
const url = ref("");
const auth = ref<"none" | "bearer" | "oauth">("none");
const token = ref("");
const command = ref("");
const argsText = ref("");
const envText = ref("");
const removedEnvKeys = ref<string[]>([]);
const selectedTools = ref<string[]>([]);
const catalogTools = ref<string[]>([]);
const enabled = ref(true);
const oauthSessionId = ref("");
const probe = ref<MCPServiceProbe>();
const testing = ref(false);
const saving = ref(false);
const formError = ref("");

let active = true;
onBeforeUnmount(() => {
  active = false;
});

function loadFromSaved() {
  const s = saved.value;
  formError.value = "";
  probe.value = undefined;
  oauthSessionId.value = "";
  token.value = "";
  envText.value = "";
  removedEnvKeys.value = [];
  if (!s) {
    transport.value = "http";
    name.value = "";
    url.value = "";
    auth.value = "none";
    command.value = "";
    argsText.value = "";
    selectedTools.value = [];
    catalogTools.value = [];
    enabled.value = true;
    return;
  }
  transport.value = s.command ? "stdio" : "http";
  name.value = s.name;
  url.value = s.url ?? "";
  auth.value = s.auth === "bearer" || s.auth === "oauth" ? s.auth : "none";
  command.value = s.command ?? "";
  argsText.value = (s.args ?? []).join("\n");
  selectedTools.value = (s.tools ?? []).slice();
  const catalog = s.catalogTools?.length ? s.catalogTools : s.tools;
  catalogTools.value = (catalog ?? []).slice();
  enabled.value = s.enabled;
}

watch([() => shell.mcp, () => saved.value?.name], () => loadFromSaved(), {
  immediate: true,
});

const keptEnvKeys = computed(() =>
  (saved.value?.envKeys ?? []).filter((k) => !removedEnvKeys.value.includes(k)),
);

const connectionDirty = computed(() => {
  const s = saved.value;
  if (!s) return true;
  if (transport.value === "http") {
    if (s.command) return true;
    const savedAuth =
      s.auth === "bearer" || s.auth === "oauth" ? s.auth : "none";
    return (
      url.value.trim() !== (s.url ?? "") ||
      auth.value !== savedAuth ||
      token.value !== "" ||
      oauthSessionId.value !== ""
    );
  }
  if (!s.command) return true;
  const args = argsText.value
    ? argsText.value.split("\n").filter((l) => l !== "")
    : [];
  return (
    command.value.trim() !== s.command ||
    args.join("\n") !== (s.args ?? []).join("\n") ||
    envText.value.trim() !== "" ||
    removedEnvKeys.value.length > 0
  );
});

const availableTools = computed(() => {
  if (probe.value) return probe.value.tools;
  return catalogTools.value;
});

const canTest = computed(() => {
  if (testing.value || saving.value || busy.value) return false;
  return transport.value === "http"
    ? url.value.trim() !== ""
    : command.value.trim() !== "";
});

const canSave = computed(() => {
  if (testing.value || saving.value || busy.value) return false;
  if (!name.value.trim() || selectedTools.value.length === 0) return false;
  if (!saved.value && !probe.value) return false;
  if (
    transport.value === "http" &&
    auth.value === "oauth" &&
    !oauthSessionId.value &&
    !(saved.value?.hasOAuth && !connectionDirty.value)
  ) {
    return false;
  }
  return true;
});

function parseEnv(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const idx = trimmed.indexOf("=");
    if (idx <= 0) continue;
    const key = trimmed.slice(0, idx).trim();
    const val = trimmed.slice(idx + 1);
    if (key) out[key] = val;
  }
  return out;
}

function buildInput(): MCPServiceInput {
  const args = argsText.value
    ? argsText.value.split("\n").filter((l) => l !== "")
    : [];
  return transport.value === "http"
    ? {
        name: name.value.trim(),
        previous: saved.value?.name ?? "",
        url: url.value.trim(),
        command: "",
        args: [],
        auth: auth.value,
        token: auth.value === "bearer" ? token.value : "",
        clearToken: false,
        env: {},
        removeEnvKeys: [],
        tools: selectedTools.value.slice(),
        catalogTools: availableTools.value.slice(),
        enabled: enabled.value,
        oauthSessionId: oauthSessionId.value,
      }
    : {
        name: name.value.trim(),
        previous: saved.value?.name ?? "",
        url: "",
        command: command.value.trim(),
        args,
        auth: "none",
        token: "",
        clearToken: false,
        env: parseEnv(envText.value),
        removeEnvKeys: removedEnvKeys.value.slice(),
        tools: selectedTools.value.slice(),
        catalogTools: availableTools.value.slice(),
        enabled: enabled.value,
        oauthSessionId: "",
      };
}

function invalidateProbe() {
  probe.value = undefined;
  formError.value = "";
}

async function testConnection() {
  if (!canTest.value) return;
  testing.value = true;
  formError.value = "";
  try {
    const result = await host.testMCPService(buildInput());
    if (!active) return;
    probe.value = result;
    catalogTools.value = result.tools.slice();
    if (result.oauthSessionId) oauthSessionId.value = result.oauthSessionId;
    if (!name.value.trim()) name.value = result.name;
    selectedTools.value = selectedTools.value.filter((tool) =>
      result.tools.includes(tool),
    );
    say(t("已发现 {n} 个工具", { n: result.tools.length }));
  } catch (error) {
    if (!active) return;
    formError.value = error instanceof Error ? error.message : String(error);
  } finally {
    testing.value = false;
  }
}

async function save() {
  if (!canSave.value) return;
  const targetName = name.value.trim();
  saving.value = true;
  formError.value = "";
  try {
    await host.saveMCPService(buildInput());
    await refresh();
    if (active) {
      shell.mcp = targetName;
      token.value = "";
      envText.value = "";
      removedEnvKeys.value = [];
      oauthSessionId.value = "";
      say(t("已保存 MCP 服务 {name}", { name: targetName }));
    }
  } catch (error) {
    await refresh().catch(() => {});
    if (active) {
      formError.value = error instanceof Error ? error.message : String(error);
    } else {
      problem(error);
    }
  } finally {
    saving.value = false;
  }
}

async function toggleEnabled(next: boolean) {
  if (!saved.value) {
    enabled.value = next;
    return;
  }
  const targetName = saved.value.name;
  if (await run(() => host.setMCPServiceEnabled(targetName, next))) {
    enabled.value = next;
  }
}

function remove() {
  if (!saved.value) return;
  const targetName = saved.value.name;
  confirmDestructive(
    "删除 MCP 服务",
    "删除保存的连接配置和凭据。已接入的 Agent 将无法再调用该服务的工具。",
    async () => {
      if (await run(() => host.deleteMCPService(targetName))) {
        say(t("已删除 {name}", { name: targetName }));
        if (active && shell.route === "mcp" && shell.mcp === targetName)
          navigate("overview");
      }
    },
  );
}

function toggleAllTools(on: boolean) {
  selectedTools.value = on ? availableTools.value.slice() : [];
}

function markEnvRemoved(key: string) {
  if (!removedEnvKeys.value.includes(key)) {
    removedEnvKeys.value = [...removedEnvKeys.value, key];
    invalidateProbe();
  }
}

const testButtonLabel = computed(() => {
  if (testing.value) {
    return transport.value === "http" && auth.value === "oauth"
      ? t("等待浏览器授权…")
      : t("正在测试连接…");
  }
  if (transport.value === "http" && auth.value === "oauth") {
    if (saved.value?.needsReauth) return t("重新授权并测试");
    if (!oauthSessionId.value && !saved.value?.hasOAuth)
      return t("浏览器登录并测试");
  }
  return t("测试连接");
});
</script>

<template>
  <div class="main main-col" id="mcp-page">
    <MainHeader :title="saved ? saved.name : t('添加 MCP 服务')">
      <template #actions v-if="saved">
        <ToggleSwitch
          :checked="saved.enabled"
          :disabled="busy || saving || testing"
          :label="t('启用')"
          @change="toggleEnabled"
        />
      </template>
    </MainHeader>
    <div class="main-scroll">
      <div class="ov">
        <div class="provider-content">
          <p v-if="formError" class="status-line bad" role="alert">
            {{ formError }}
          </p>
          <p
            v-else-if="saved?.needsReauth"
            class="status-line bad"
            role="status"
          >
            {{ t("OAuth 授权已失效，请点击“重新授权并测试”。") }}
          </p>
          <p v-else-if="saved?.error" class="status-line bad" role="status">
            {{ saved.error }}
          </p>
          <form id="mcp-service-form" @submit.prevent="save()">
            <div class="form provider-form">
              <label for="mcp-transport">{{ t("连接方式") }}</label>
              <select
                id="mcp-transport"
                v-model="transport"
                class="field"
                :disabled="testing || saving"
                @change="invalidateProbe"
              >
                <option value="http">Streamable HTTP</option>
                <option value="stdio">stdio</option>
              </select>

              <template v-if="transport === 'http'">
                <label for="mcp-service-url">{{ t("服务地址") }}</label>
                <input
                  id="mcp-service-url"
                  v-model="url"
                  type="url"
                  class="field code"
                  placeholder="https://"
                  autocomplete="off"
                  spellcheck="false"
                  :disabled="testing || saving"
                  required
                  @input="invalidateProbe"
                />

                <label for="mcp-service-auth">{{ t("认证方式") }}</label>
                <select
                  id="mcp-service-auth"
                  v-model="auth"
                  class="field"
                  :disabled="testing || saving"
                  @change="invalidateProbe"
                >
                  <option value="none">{{ t("无认证") }}</option>
                  <option value="bearer">{{ t("Bearer 令牌") }}</option>
                  <option value="oauth">{{ t("OAuth 浏览器登录") }}</option>
                </select>

                <template v-if="auth === 'bearer'">
                  <label for="mcp-service-token">{{ t("Bearer 令牌") }}</label>
                  <input
                    id="mcp-service-token"
                    v-model="token"
                    type="password"
                    autocomplete="new-password"
                    class="field code"
                    :placeholder="
                      saved?.hasToken ? t('已保存，留空保持不变') : ''
                    "
                    :disabled="testing || saving"
                    @input="invalidateProbe"
                  />
                </template>
              </template>

              <template v-else>
                <label for="mcp-service-command">{{ t("启动命令") }}</label>
                <input
                  id="mcp-service-command"
                  v-model="command"
                  class="field code"
                  placeholder="npx"
                  autocomplete="off"
                  spellcheck="false"
                  :disabled="testing || saving"
                  required
                  @input="invalidateProbe"
                />

                <label for="mcp-service-args">{{
                  t("参数（每行一个）")
                }}</label>
                <textarea
                  id="mcp-service-args"
                  v-model="argsText"
                  class="field code"
                  rows="3"
                  :disabled="testing || saving"
                  @input="invalidateProbe"
                ></textarea>

                <label for="mcp-service-env">{{
                  t("环境变量（每行 KEY=VALUE）")
                }}</label>
                <textarea
                  id="mcp-service-env"
                  v-model="envText"
                  class="field code"
                  rows="3"
                  placeholder="API_KEY=..."
                  :disabled="testing || saving"
                  @input="invalidateProbe"
                ></textarea>
              </template>

              <label for="mcp-service-name">{{ t("工具前缀") }}</label>
              <input
                id="mcp-service-name"
                v-model="name"
                class="field code"
                autocomplete="off"
                spellcheck="false"
                :disabled="testing || saving"
                required
              />
            </div>

            <div
              v-if="transport === 'stdio' && keptEnvKeys.length"
              class="acts"
            >
              <span>{{ t("已保存环境变量：") }}</span>
              <button
                v-for="key in keptEnvKeys"
                :key="key"
                type="button"
                class="btn"
                :disabled="testing || saving"
                @click="markEnvRemoved(key)"
              >
                <code>{{ key }}</code> ×
              </button>
            </div>

            <p
              v-if="transport === 'http' && auth === 'oauth'"
              class="provider-key-note"
            >
              {{
                oauthSessionId
                  ? t("浏览器授权已完成，保存后生效。")
                  : saved?.hasOAuth && !saved.needsReauth
                    ? t("已保存 OAuth 凭据，过期前自动刷新。")
                    : t("点击测试连接将打开默认浏览器完成 OAuth 授权。")
              }}
            </p>
            <p v-else class="provider-key-note">
              {{ t("凭据仅保存在本机。") }}
            </p>
            <p v-if="saved" class="provider-key-note">
              {{ t("修改前缀会改变 Agent 调用的工具名。") }}
            </p>

            <div class="acts">
              <button
                id="mcp-test-btn"
                type="button"
                class="btn"
                :disabled="!canTest"
                @click="testConnection"
              >
                {{ testButtonLabel }}
              </button>
              <span v-if="probe" role="status">{{
                probe.title || t("已连接")
              }}</span>
            </div>

            <fieldset v-if="availableTools.length" class="wide">
              <legend>{{ t("开放给已接入此 aicat 的 Agent") }}</legend>
              <div class="acts">
                <button
                  type="button"
                  class="btn"
                  :disabled="testing || saving"
                  @click="toggleAllTools(true)"
                >
                  {{ t("全选") }}
                </button>
                <button
                  type="button"
                  class="btn"
                  :disabled="testing || saving"
                  @click="toggleAllTools(false)"
                >
                  {{ t("全不选") }}
                </button>
              </div>
              <div v-for="tool in availableTools" :key="tool">
                <label>
                  <input
                    v-model="selectedTools"
                    type="checkbox"
                    :value="tool"
                    :disabled="testing || saving"
                  />
                  <code>{{
                    name.trim() ? name.trim() + "_" + tool : tool
                  }}</code>
                </label>
              </div>
            </fieldset>
            <p v-else-if="probe">{{ t("服务没有提供工具。") }}</p>

            <div class="acts">
              <button
                id="mcp-save-btn"
                type="submit"
                class="btn primary"
                :disabled="!canSave"
              >
                {{ t("保存服务") }}
              </button>
              <button
                v-if="saved"
                id="mcp-delete-btn"
                type="button"
                class="btn"
                :disabled="testing || saving || busy"
                @click="remove"
              >
                {{ t("删除") }}
              </button>
            </div>
          </form>
        </div>
      </div>
    </div>
  </div>
</template>
