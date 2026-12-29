<script setup lang="ts">
import PageEmpty from "./PageEmpty.vue";
import MainHeader from "./MainHeader.vue";
import Icon from "./Icon.vue";
import { onMounted, ref, watch } from "vue";
import {
  type MCPServiceInput,
  type MCPServiceProbe,
  type MCPServiceState,
} from "../generated/mygo";
import { t } from "../i18n";
import { modal, closeDialog } from "../state/desktop";
import { host } from "../host";

defineProps<{ title: string }>();
const scroll = ref<HTMLElement>();
const add = ref<HTMLButtonElement>();
let listTop = 0;
const targets = ref<MCPServiceState[]>([]);
const draft = ref<MCPServiceInput>();
const transport = ref<"http" | "stdio">("http");
const args = ref("");
const busy = ref(false);
const problem = ref("");
const probe = ref<MCPServiceProbe>();

async function refresh() {
  targets.value = await host.mcpServices();
}

async function act(action: () => Promise<void>, closeEditor = false) {
  if (busy.value) return;
  busy.value = true;
  problem.value = "";
  try {
    await action();
    if (closeEditor) draft.value = undefined;
  } catch (error) {
    problem.value = String(error);
  } finally {
    busy.value = false;
  }
}

watch(
  draft,
  (value, previous) => {
    const panel = scroll.value;
    if (!panel) return;
    if (value) {
      panel.scrollTop = 0;
      panel
        .querySelector<HTMLInputElement>(
          "#mcp-service-url, #mcp-service-command",
        )
        ?.focus({ preventScroll: true });
    } else {
      panel.scrollTop = listTop;
      const name = previous?.previous;
      const row =
        name &&
        panel.querySelector<HTMLButtonElement>(
          `[data-target="${CSS.escape(name)}"] .ctl button`,
        );
      (row || add.value)?.focus({ preventScroll: true });
    }
  },
  { flush: "post" },
);

function cancel() {
  problem.value = "";
  draft.value = undefined;
}

function edit(target?: MCPServiceState) {
  listTop = scroll.value?.scrollTop ?? 0;
  problem.value = "";
  draft.value = {
    tailnet: target?.tailnet,
    name: target?.name ?? "",
    previous: target?.name ?? "",
    url: target?.url ?? "",
    command: target?.command ?? "",
    args: [],
    token: "",
    tools: target?.tools?.slice() ?? [],
    enabled: target?.enabled ?? true,
  };
  transport.value = target?.command ? "stdio" : "http";
  args.value = target?.args?.join("\n") ?? "";
  probe.value = undefined;
}

function changeEndpoint(input: MCPServiceInput, clearToken = true) {
  probe.value = undefined;
  if (clearToken) input.token = "";
  input.tailnet = undefined;
}

function request(input: MCPServiceInput): MCPServiceInput {
  const http = transport.value === "http";
  return {
    ...input,
    name: input.name.trim(),
    url: http ? input.url.trim() : "",
    token: http ? input.token : "",
    command: http ? "" : input.command.trim(),
    args: !http && args.value ? args.value.split("\n") : [],
  };
}

function test(input: MCPServiceInput) {
  void act(async () => {
    const result = await host.testMCPService(request(input));
    probe.value = result;
    if (JSON.stringify(input.tailnet) !== JSON.stringify(result.tailnet))
      input.tailnet = undefined;
    if (!input.name.trim()) input.name = result.name;
    input.tools = input.tools.filter((tool) => result.tools.includes(tool));
  });
}

function save(input: MCPServiceInput) {
  void act(async () => {
    await host.saveMCPService(request(input));
    await refresh();
  }, true);
}

function toggle(target: MCPServiceState, next: boolean) {
  void act(async () => {
    await host.setMCPServiceEnabled(target.name, next);
    await refresh();
  });
}

function remove(target: MCPServiceInput) {
  // The form may have an unsaved prefix and a different set of tools.
  const name = target.previous;
  const saved = targets.value.find((server) => server.name === name);
  const tools = saved?.tools?.map((tool) => name + "_" + tool);
  modal.value = {
    title: t("删除服务「{name}」？", { name }),
    message: tools?.length
      ? t("已接入的 Agent 将无法再调用以下 {n} 个工具。", { n: tools.length })
      : t("已接入的 Agent 将无法再使用此服务。"),
    details: tools,
    actions: [
      { label: "取消", run: closeDialog },
      {
        label: "删除服务",
        tone: "danger",
        run: () => {
          closeDialog();
          return act(async () => {
            await host.deleteMCPService(name);
            await refresh();
          }, true);
        },
      },
    ],
  };
}

onMounted(() => act(refresh));
</script>

<template>
  <MainHeader :title="title" class="mcp-header" title-class="trunc">
    <template v-if="draft" #title>
      <span class="ink2 trunc">{{ title }}</span> <span class="ink3">/</span>
      <span class="trunc">{{
        draft.previous
          ? t("编辑 {name}", { name: draft.previous })
          : t("添加 MCP 服务")
      }}</span>
    </template>
    <template v-if="!draft && targets.length" #actions>
      <button
        id="mcp-add"
        ref="add"
        class="btn primary"
        type="button"
        :disabled="busy"
        :aria-label="t('添加 MCP 服务')"
        @click="edit()"
      >
        <Icon name="plus" /><span>{{ t("添加服务") }}</span>
      </button>
    </template>
  </MainHeader>
  <div class="main-scroll" ref="scroll">
    <p v-if="!draft && !targets.length && busy" class="doc" role="status">
      {{ t("正在加载…") }}
    </p>
    <PageEmpty
      v-else-if="!draft && !targets.length && !problem"
      id="mcp-services"
      :title="t('还没有添加外部 MCP 服务')"
      :description="t('添加后，你可以选择让 Agent 使用哪些工具。')"
    >
      <button type="button" ref="add" class="btn primary" @click="edit()">
        {{ t("添加 MCP 服务") }}
      </button>
    </PageEmpty>
    <div v-else id="mcp-services" class="doc">
      <button
        v-if="!draft && !targets.length && problem"
        class="btn"
        @click="act(refresh)"
      >
        {{ t("重试") }}
      </button>
      <p v-if="!draft" class="lede">
        {{
          t(
            "aicat 已内置 MCP。你可以在这里添加外部服务，选择要共享给 Agent 的工具。",
          )
        }}
      </p>
      <p v-if="problem" class="error" role="alert">{{ problem }}</p>
      <div v-if="!draft && targets.length" class="rows">
        <div
          v-for="target in targets"
          :key="target.name"
          class="row"
          :data-target="target.name"
        >
          <div>
            <h2>{{ target.name }}</h2>
            <p>
              {{
                target.ready
                  ? t("已连接")
                  : target.enabled
                    ? t("未连接")
                    : t("已停用")
              }}
            </p>
            <p v-if="target.tailnet">
              SSH · {{ target.tailnet.domains.join(", ") }} →
              {{ target.tailnet.controlURL }}
            </p>
            <p v-if="target.error" class="error" role="status">
              {{ target.error }}
            </p>
          </div>
          <div class="ctl">
            <button
              type="button"
              class="btn"
              :disabled="busy"
              @click="edit(target)"
            >
              {{ t("编辑") }}
            </button>
            <button
              type="button"
              class="btn"
              :disabled="busy"
              @click="toggle(target, !target.enabled)"
            >
              {{ target.enabled ? t("停用") : t("启用") }}
            </button>
            <button
              v-if="target.enabled && !target.ready"
              class="btn"
              type="button"
              :disabled="busy"
              @click="toggle(target, true)"
            >
              {{ t("重试") }}
            </button>
          </div>
        </div>
      </div>
      <form
        v-if="draft"
        id="mcp-service-form"
        class="form"
        @submit.prevent="save(draft)"
      >
        <label for="mcp-transport">{{ t("连接方式") }}</label>
        <select
          id="mcp-transport"
          v-model="transport"
          class="field"
          :disabled="busy"
          @change="changeEndpoint(draft)"
        >
          <option value="http">Streamable HTTP</option>
          <option value="stdio">stdio</option>
        </select>
        <template v-if="transport === 'http'">
          <label for="mcp-service-url">{{ t("服务地址") }}</label>
          <input
            id="mcp-service-url"
            v-model="draft.url"
            type="url"
            class="field"
            :disabled="busy"
            required
            @input="changeEndpoint(draft)"
          />
          <label for="mcp-service-token">{{ t("Bearer 令牌（可选）") }}</label>
          <input
            id="mcp-service-token"
            v-model="draft.token"
            type="password"
            autocomplete="new-password"
            class="field"
            :disabled="busy"
            @input="changeEndpoint(draft, false)"
          />
          <small class="wide">{{
            t("会话调用此服务时会发送会话和成员身份信息。请只添加可信服务。")
          }}</small>
        </template>
        <template v-else>
          <label for="mcp-service-command">{{ t("启动命令") }}</label>
          <input
            id="mcp-service-command"
            v-model="draft.command"
            class="field"
            :disabled="busy"
            required
            @input="changeEndpoint(draft, false)"
          />
          <label for="mcp-service-args">{{ t("参数（每行一个）") }}</label>
          <textarea
            id="mcp-service-args"
            v-model="args"
            class="field"
            :disabled="busy"
            @input="changeEndpoint(draft, false)"
          ></textarea>
        </template>
        <div class="acts wide">
          <button
            type="button"
            class="btn"
            :disabled="
              busy ||
              !(transport === 'http' ? draft.url.trim() : draft.command.trim())
            "
            @click="test(draft)"
          >
            {{ t("测试连接") }}
          </button>
          <span v-if="probe" role="status">{{
            probe.title || t("已连接")
          }}</span>
        </div>
        <label for="mcp-service-name">{{ t("工具前缀") }}</label>
        <input
          id="mcp-service-name"
          v-model="draft.name"
          class="field"
          :disabled="busy"
          required
        />
        <small v-if="draft.previous" class="wide">{{
          t("修改前缀会改变 Agent 调用的工具名。")
        }}</small>
        <fieldset v-if="probe" class="wide">
          <legend>{{ t("开放给已接入此 aicat 的 Agent") }}</legend>
          <label v-if="probe.tailnet">
            <input
              type="checkbox"
              :disabled="busy"
              :checked="!!draft.tailnet"
              @change="
                draft.tailnet = draft.tailnet ? undefined : probe.tailnet
              "
            />
            {{ t("允许私聊通过此 Tailnet 连接 SSH") }}
            <code
              >{{ probe.tailnet.controlURL }} →
              {{ probe.tailnet.domains.join(", ") }}</code
            >
          </label>
          <div v-for="tool in probe.tools" :key="tool">
            <label>
              <input
                v-model="draft.tools"
                type="checkbox"
                :value="tool"
                :disabled="busy"
              />
              <code>{{ draft.name ? draft.name + "_" + tool : tool }}</code>
            </label>
          </div>
          <p v-if="!probe.tailnet && probe.tools.length === 0">
            {{ t("服务没有提供工具。") }}
          </p>
        </fieldset>
        <div class="acts wide">
          <button
            type="submit"
            class="btn primary"
            :disabled="
              busy ||
              !probe ||
              (!draft.tools.length && !draft.tailnet) ||
              !draft.name.trim()
            "
          >
            {{ t("保存服务") }}
          </button>
          <button type="button" class="btn" :disabled="busy" @click="cancel">
            {{ t("取消") }}
          </button>
          <button
            v-if="draft.previous"
            type="button"
            class="btn"
            :disabled="busy"
            @click="remove(draft)"
          >
            {{ t("删除") }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<style>
.mcp-header {
  container-type: inline-size;
}
@container (max-width:300px) {
  .mcp-header #mcp-add span:not(.icon),
  .mcp-header .mh-title:has(.trunc) > span:not(:last-child) {
    display: none;
  }
}
</style>
