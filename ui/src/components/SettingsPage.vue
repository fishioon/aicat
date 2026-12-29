<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  state,
  shell,
  settingsSections,
  navigate,
  run,
  confirmDestructive,
  busy,
  say,
  toggleSystemProxy,
} from "../state/desktop";
import { setNpmRegistry, registryLocked } from "../state/packages";
import { host } from "../host";
import { agentStatus } from "../extensions/groups";
import { t } from "../i18n";
import { installedAgents, defaultAgent, openAgent } from "../state/room-models";
import WorkScreen from "./WorkScreen.vue";
import ToggleSwitch from "./ToggleSwitch.vue";
import MainHeader from "./MainHeader.vue";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import Icon from "./Icon.vue";
import Seg from "./Seg.vue";
import MCPServices from "./MCPServices.vue";

defineProps<{ title: string }>();

async function changeDefaultAgent(event: Event) {
  const field = event.target as HTMLSelectElement;
  const id = field.value;
  field.value = state.value!.roomDefaultAgent;
  if (await run(() => host.setDefaultAgent(id))) say(t("设置已保存"));
}

const listener = ref("127.0.0.1");
const port = ref("");
watch(
  () => state.value?.savedAddress,
  (addr) => {
    const m = addr?.match(/^(?:\[([^\]]+)\]|([^:]+)):(\d+)$/);
    listener.value = m?.[1] || m?.[2] || "127.0.0.1";
    port.value = m?.[3] || "";
  },
  { immediate: true },
);
const invalidPort = computed(
  () => !/^\d+$/.test(port.value) || +port.value < 1 || +port.value > 65535,
);
const addresses = computed(() => [
  ...new Set([...(state.value?.addresses ?? []), listener.value]),
]);
const listenerAddress = computed(
  () =>
    (listener.value.includes(":") ? `[${listener.value}]` : listener.value) +
    ":" +
    port.value,
);
const listenerChanged = computed(
  () => listenerAddress.value !== state.value?.savedAddress,
);
async function applyListener() {
  if (busy.value || invalidPort.value || !listenerChanged.value) return;
  const addr = listenerAddress.value;
  if (await run(() => host.setListener(addr)))
    say(
      addr === state.value?.gateway.addr
        ? t("已恢复当前监听地址")
        : t("已保存 {addr}，重启后生效", { addr }),
    );
}

function restart() {
  confirmDestructive(
    "重启 aicat",
    "重启会断开当前连接并中断正在执行的任务。确定现在重启吗？",
    () => run(() => host.restart(), "activity"),
  );
}

const prefRows = [
  {
    key: "language" as const,
    label: "界面语言",
    prefix: "preference-language-",
    options: [
      ["system", "跟随系统"],
      ["zh-Hans", "简体中文"],
      ["en", "English"],
    ] as const,
  },
  {
    key: "theme" as const,
    label: "主题",
    prefix: "preference-theme-",
    options: [
      ["system", "跟随系统"],
      ["light", "浅色"],
      ["dark", "深色"],
    ] as const,
  },
];
const setPreference = (key: "language" | "theme", value: string) =>
  void run(() =>
    host.setPreferences({ ...state.value!.preferences, [key]: value }),
  );

const npmRegistries = [
  ["npm", "官方源"],
  ["npmmirror", "国内镜像"],
] as const;
const cert = computed(() => state.value!.certificate);
const certState = computed(() =>
  cert.value.pendingDeletion
    ? "pending"
    : !cert.value.exists
      ? "none"
      : cert.value.expired
        ? "expired"
        : cert.value.trusted
          ? "trusted"
          : "untrusted",
);
const installing = ref(false);
async function install(replace = false) {
  installing.value = true;
  try {
    if (
      await run(async () => {
        if (replace) await host.deleteCertificate();
        await host.installCertificate();
      })
    )
      if (state.value?.certificate.trusted) say(t("证书已安装并被系统信任"));
  } finally {
    installing.value = false;
  }
}
const deleteCertificate = () =>
  confirmDestructive(
    "删除本机根证书",
    "撤销当前用户信任，并删除本机根证书与私钥。HTTPS 恢复直通。",
    () => run(() => host.deleteCertificate()),
  );
const replaceCertificate = () =>
  confirmDestructive(
    "更换过期证书",
    "删除过期的本机根证书并安装新证书。使用旧证书的连接将断开。",
    () => install(true),
  );
const certActions = [
  {
    id: "certificate-export",
    label: "导出公开证书",
    run: () => run(() => host.exportCertificate()),
  },
  {
    id: "certificate-keychain",
    label: "打开钥匙串",
    run: () => run(() => host.openKeychain()),
  },
  {
    id: "certificate-recheck",
    label: "重新检测",
    run: () => run(() => host.recheckCertificate()),
  },
  {
    id: "certificate-delete",
    label: "删除证书",
    danger: true,
    run: deleteCertificate,
  },
];
const day = (value: string) => (value ? value.slice(0, 10) : "");
</script>
<template>
  <div class="split" v-if="state">
    <SidebarPanel
      :heading="t('设置')"
      id="module-sidebar"
      :aria-label="t('设置分类')"
    >
      <SidebarItem
        v-for="{ route, icon, label } in settingsSections"
        :key="route"
        :id="'settings-' + route"
        :current="shell.route === route"
        :label="t(label)"
        @click="navigate(route)"
      >
        <template #icon><Icon :name="icon" /></template>
      </SidebarItem>
    </SidebarPanel>
    <section class="main main-col">
      <MCPServices v-if="shell.route === 'mcp'" :title="title" />
      <MainHeader v-else :title="title" />
      <div v-if="shell.route !== 'mcp'" class="main-scroll">
        <div class="doc" v-if="shell.route === 'general'">
          <div class="rows">
            <div v-for="item in prefRows" :key="item.key" class="row">
              <div>
                <h2>{{ t(item.label) }}</h2>
              </div>
              <div class="ctl">
                <Seg
                  :model-value="state.preferences[item.key]"
                  :options="item.options"
                  :disabled="busy"
                  :label="item.label"
                  :id-prefix="item.prefix"
                  @update:model-value="setPreference(item.key, $event)"
                />
              </div>
            </div>
            <div class="row">
              <div>
                <h2>
                  <label for="default-agent">{{ t("默认 Agent") }}</label>
                </h2>
                <p v-if="defaultAgent?.installed && !defaultAgent.ready">
                  {{ agentStatus(defaultAgent) }}
                  <button class="link" @click="openAgent(defaultAgent.id)">
                    {{ t("查看扩展") }}
                  </button>
                </p>
                <p v-else>{{ t("未单独指定 Agent 的会话使用此设置。") }}</p>
              </div>
              <div class="ctl">
                <select
                  v-if="installedAgents.length"
                  id="default-agent"
                  class="field"
                  :disabled="busy"
                  :value="state.roomDefaultAgent"
                  @change="changeDefaultAgent"
                >
                  <option
                    v-if="!defaultAgent?.installed"
                    disabled
                    :value="state.roomDefaultAgent"
                  >
                    {{
                      !state.roomDefaultAgent
                        ? t("未设置默认 Agent")
                        : t("{model}（不可用）", {
                            model: defaultAgent?.name ?? state.roomDefaultAgent,
                          })
                    }}
                  </option>
                  <option
                    v-for="item in installedAgents"
                    :key="item.id"
                    :value="item.id"
                  >
                    {{ item.name }}
                  </option>
                </select>
                <button
                  v-else
                  class="btn"
                  id="default-agent"
                  @click="openAgent('')"
                >
                  {{ t("安装 Agent") }}
                </button>
              </div>
            </div>
            <div class="row">
              <div>
                <h2>{{ t("npm 下载源") }}</h2>
                <p>
                  {{
                    t("安装和更新扩展时使用 {source}。", {
                      source: state.npmRegistryURL,
                    })
                  }}
                </p>
              </div>
              <div class="ctl">
                <Seg
                  :model-value="state.npmRegistry"
                  :options="npmRegistries"
                  :disabled="registryLocked"
                  label="npm 下载源"
                  id-prefix="npm-registry-"
                  @update:model-value="setNpmRegistry"
                />
              </div>
            </div>
            <WorkScreen />
          </div>
        </div>
        <div class="doc" v-else>
          <p class="lede">
            {{ t("只有明确配置了代理的客户端，流量才会经过 aicat。") }}
          </p>
          <div class="rows">
            <div class="row">
              <div>
                <h2>{{ t("监听地址") }}</h2>
                <p>
                  {{
                    t(
                      "代理、API 和 MCP 共用这个地址。API 和 MCP 始终只接受本机请求。",
                    )
                  }}
                </p>
                <p
                  v-if="state.savedAddress !== state.gateway.addr"
                  id="listener-pending"
                >
                  {{
                    t("当前监听 {current}，重启后使用 {saved}", {
                      current: state.gateway.addr,
                      saved: state.savedAddress,
                    })
                  }}
                </p>
                <p v-if="state.gateway.error" class="error">
                  {{ state.gateway.error }}
                </p>
              </div>
              <div class="ctl">
                <select
                  id="listener-address"
                  :disabled="busy"
                  v-model="listener"
                  class="field"
                  :aria-label="t('监听 IP')"
                >
                  <option v-for="ip in addresses" :key="ip" :value="ip">
                    {{ ip }}
                  </option>
                </select>
                <input
                  id="listener-port"
                  :disabled="busy"
                  v-model="port"
                  class="field num"
                  style="width: 72px"
                  inputmode="numeric"
                  :aria-label="t('端口')"
                  :aria-invalid="invalidPort"
                  :aria-describedby="invalidPort ? 'listener-error' : undefined"
                  @keydown.enter="applyListener"
                />
                <button
                  id="listener-apply"
                  class="btn"
                  :disabled="busy || invalidPort || !listenerChanged"
                  @click="applyListener"
                >
                  {{ t("保存") }}
                </button>
                <button
                  v-if="state.savedAddress !== state.gateway.addr"
                  id="listener-restart"
                  class="btn primary"
                  :disabled="busy || listenerChanged"
                  @click="restart"
                >
                  {{ t("重启生效") }}
                </button>
              </div>
              <p v-if="invalidPort" id="listener-error" class="wide error">
                {{ t("端口需要是 1 到 65535 之间的数字") }}
              </p>
            </div>
            <div class="row" id="certificate">
              <div>
                <h2>{{ t("根证书") }}</h2>
                <p>
                  {{
                    t(
                      "解密 HTTPS 需要系统信任 aicat 的根证书。私钥只保存在这台 Mac 上。",
                    )
                  }}
                </p>
              </div>
              <div class="ctl" id="certificate-status">
                <span v-if="certState === 'trusted'" class="state ok">{{
                  t("已信任")
                }}</span>
                <span v-else-if="installing" class="waiting" role="status"
                  ><i class="spin"></i>{{ t("等待 macOS 授权…") }}</span
                >
                <template v-else-if="certState === 'pending'"
                  ><span class="state warn">{{ t("删除未完成") }}</span
                  ><button
                    id="certificate-delete"
                    :disabled="busy"
                    class="btn danger"
                    @click="deleteCertificate"
                  >
                    {{ t("重试删除") }}
                  </button></template
                >
                <template v-else
                  ><span v-if="certState === 'expired'" class="state warn">{{
                    t("已过期")
                  }}</span
                  ><span
                    v-else-if="certState === 'untrusted'"
                    class="state idle"
                    >{{ t("未信任") }}</span
                  ><button
                    v-if="certState === 'expired'"
                    id="certificate-replace"
                    class="btn"
                    :disabled="busy || !cert.supported"
                    @click="replaceCertificate"
                  >
                    {{ t("更换证书") }}</button
                  ><button
                    v-else
                    id="certificate-install"
                    class="btn"
                    :disabled="busy || !cert.supported"
                    @click="install()"
                  >
                    {{ t("安装证书") }}
                  </button></template
                >
              </div>
              <p v-if="state.certificateError" class="wide error">
                {{ state.certificateError }}
              </p>
              <div
                class="wide"
                v-if="cert.exists && certState !== 'pending' && !installing"
              >
                <details id="certificate-details" class="grow">
                  <summary>{{ t("证书详情") }}</summary>
                  <div class="wide">
                    <dl class="cert">
                      <dt>{{ t("名称", {}, "certificate") }}</dt>
                      <dd>{{ cert.name }}</dd>
                      <dt>{{ t("有效期") }}</dt>
                      <dd class="num">
                        {{
                          t("{from} 至 {to}", {
                            from: day(cert.notBefore),
                            to: day(cert.notAfter),
                          })
                        }}
                      </dd>
                      <dt>SHA-256</dt>
                      <dd>
                        <code>{{ cert.fingerprint }}</code>
                      </dd>
                    </dl>
                  </div>
                  <div class="wide">
                    <button
                      v-for="act in certActions"
                      :key="act.id"
                      :id="act.id"
                      :disabled="busy"
                      class="btn"
                      :class="{ danger: act.danger }"
                      @click="act.run"
                    >
                      {{ t(act.label) }}
                    </button>
                  </div>
                </details>
              </div>
            </div>
            <div class="row">
              <div>
                <h2 id="system-proxy-title">{{ t("系统代理") }}</h2>
                <p>
                  {{
                    t(
                      "开启后，这台 Mac 上遵循系统代理的应用都会经过 aicat。退出 aicat 时恢复原来的设置。",
                    )
                  }}
                </p>
                <template v-if="state.proxy.problem">
                  <p class="error">
                    {{ t("请检查系统网络设置，确认代理地址和端口正确。") }}
                  </p>
                  <details>
                    <summary>{{ t("诊断详情") }}</summary>
                    <p class="wrap">{{ state.proxy.problem }}</p>
                  </details>
                </template>
              </div>
              <div class="ctl">
                <ToggleSwitch
                  :label="t('系统代理')"
                  id="system-proxy-toggle"
                  :checked="state.proxy.enabled"
                  aria-labelledby="system-proxy-title"
                  :disabled="
                    busy || !state.proxy.supported || state.proxy.ownedElsewhere
                  "
                  @change="toggleSystemProxy()"
                />
              </div>
              <div v-if="state.proxy.recovery" class="wide">
                <button
                  id="system-proxy-restore"
                  :disabled="busy"
                  class="btn"
                  @click="toggleSystemProxy(false)"
                >
                  {{ t("恢复原设置") }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
#default-agent {
  max-width: min(240px, 32vw);
  text-overflow: ellipsis;
}
</style>
