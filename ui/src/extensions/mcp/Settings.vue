<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import {
  Desktop,
  type MCPServiceInput,
  type MCPServiceProbe,
  type MCPServiceState,
} from "../../generated/mygo";
import { t } from "../../i18n";
import { state } from "../../state/desktop";

const enabled = computed(
  () =>
    state.value?.extensions.some(
      (extension) => extension.id === "mcp" && extension.enabled,
    ) ?? false,
);
const targets = ref<MCPServiceState[]>([]);
const draft = ref<MCPServiceInput>();
const transport = ref<"http" | "stdio">("http");
const args = ref("");
const busy = ref(false);
const problem = ref("");
const probe = ref<MCPServiceProbe>();

async function refresh() {
  targets.value = await Desktop.mcpServices();
}

async function act(action: () => Promise<void>) {
  busy.value = true;
  problem.value = "";
  try {
    await action();
  } catch (error) {
    problem.value = String(error);
  } finally {
    busy.value = false;
  }
}

function edit(target?: MCPServiceState) {
  problem.value = "";
  draft.value = {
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

function request(input: MCPServiceInput): MCPServiceInput {
  return transport.value === "http"
    ? {
        ...input,
        name: input.name.trim(),
        url: input.url.trim(),
        command: "",
        args: [],
      }
    : {
        ...input,
        name: input.name.trim(),
        url: "",
        token: "",
        command: input.command.trim(),
        args: args.value ? args.value.split("\n") : [],
      };
}

function test(input: MCPServiceInput) {
  void act(async () => {
    const result = await Desktop.testMCPService(request(input));
    probe.value = result;
    if (!input.name.trim()) input.name = result.name;
    input.tools = input.tools.filter((tool) => result.tools.includes(tool));
  });
}

function save(input: MCPServiceInput) {
  void act(async () => {
    await Desktop.saveMCPService(request(input));
    draft.value = undefined;
    await refresh();
  });
}

function toggle(target: MCPServiceState, next: boolean) {
  void act(async () => {
    await Desktop.setMCPServiceEnabled(target.name, next);
    await refresh();
  });
}

function remove(target: MCPServiceInput) {
  void act(async () => {
    await Desktop.deleteMCPService(target.previous);
    draft.value = undefined;
    await refresh();
  });
}

onMounted(() => void act(refresh));
watch(enabled, () => void act(refresh));
</script>

<template>
  <div id="mcp-services">
    <p v-if="problem" role="alert">{{ problem }}</p>
    <p v-if="!enabled">{{ t("启用扩展后可添加 MCP 服务。") }}</p>
    <div
      v-for="target in targets"
      :key="target.name"
      class="acts"
      :data-target="target.name"
    >
      <strong>{{ target.name }}</strong>
      <span>{{
        target.ready
          ? t("已连接")
          : target.enabled && enabled
            ? t("未连接")
            : t("已停用")
      }}</span>
      <span v-if="target.error" role="status">{{ target.error }}</span>
      <button
        type="button"
        class="btn"
        :disabled="!enabled || busy"
        @click="edit(target)"
      >
        {{ t("编辑") }}
      </button>
      <button
        type="button"
        class="btn"
        :disabled="!enabled || busy"
        @click="toggle(target, !target.enabled)"
      >
        {{ target.enabled ? t("停用") : t("启用") }}
      </button>
      <button
        v-if="target.enabled && !target.ready"
        class="btn"
        type="button"
        :disabled="!enabled || busy"
        @click="toggle(target, true)"
      >
        {{ t("重试") }}
      </button>
    </div>
    <button
      v-if="!draft"
      class="btn"
      type="button"
      :disabled="!enabled || busy"
      @click="edit()"
    >
      {{ t("添加 MCP 服务") }}
    </button>
    <form
      v-if="draft && enabled"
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
        @change="probe = undefined"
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
          @input="probe = undefined"
        />
        <label for="mcp-service-token">{{ t("Bearer 令牌（可选）") }}</label>
        <input
          id="mcp-service-token"
          v-model="draft.token"
          type="password"
          autocomplete="new-password"
          class="field"
          :disabled="busy"
          @input="probe = undefined"
        />
      </template>
      <template v-else>
        <label for="mcp-service-command">{{ t("启动命令") }}</label>
        <input
          id="mcp-service-command"
          v-model="draft.command"
          class="field"
          :disabled="busy"
          required
          @input="probe = undefined"
        />
        <label for="mcp-service-args">{{ t("参数（每行一个）") }}</label>
        <textarea
          id="mcp-service-args"
          v-model="args"
          class="field"
          :disabled="busy"
          @input="probe = undefined"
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
        <span v-if="probe" role="status">{{ probe.title || t("已连接") }}</span>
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
        <p v-if="probe.tools.length === 0">{{ t("服务没有提供工具。") }}</p>
      </fieldset>
      <div class="acts wide">
        <button
          type="submit"
          class="btn primary"
          :disabled="
            busy || !probe || !draft.tools.length || !draft.name.trim()
          "
        >
          {{ t("保存服务") }}
        </button>
        <button
          type="button"
          class="btn"
          :disabled="busy"
          @click="draft = undefined"
        >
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
</template>
