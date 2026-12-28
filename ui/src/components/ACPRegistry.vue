<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import type { ACPEntry } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import { errorMessage, extensionOf, shell, state } from "../state/desktop";
import {
  cancelInstall,
  installPackage,
  isInstalling,
  pendingSource,
} from "../state/packages";
import InstallProgress from "./InstallProgress.vue";
import ProjectLink from "./ProjectLink.vue";
import SearchField from "./SearchField.vue";

const emit = defineEmits<{ installed: [id: string] }>();
const entries = ref<ACPEntry[]>([]);
const query = ref("");
const loading = ref(false);
const failure = ref("");
const result = ref<HTMLElement>();
const installing = computed(() => isInstalling());
const matches = computed(() => {
  const term = query.value.trim().toLowerCase();
  return entries.value.filter((e) =>
    [e.name, e.id, e.package].some((v) => v.toLowerCase().includes(term)),
  );
});

const activeEntry = computed(() =>
  matches.value.find(
    (entry) => pendingSource.value?.source === "acp:" + entry.id,
  ),
);

async function refresh() {
  failure.value = "";
  loading.value = true;
  try {
    entries.value = await host.listACPAgents();
  } catch (error) {
    failure.value = errorMessage(error);
  } finally {
    loading.value = false;
  }
}
onMounted(refresh);

async function install(entry: ACPEntry) {
  failure.value = "";
  try {
    const id = await installPackage({
      source: "acp:" + entry.id,
      acpPackage: entry.package + "@" + entry.version,
    });
    if (id && shell.customInstallOpen === "acp") emit("installed", id);
  } catch (error) {
    failure.value = errorMessage(error);
    result.value?.scrollIntoView({ block: "start" });
  }
}
</script>

<template>
  <div class="ext-dir">
    <header class="ext-dir-head">
      <div>
        <div class="acp-heading fx g8">
          <h1 class="ext-dir-title">ACP Registry</h1>
          <ProjectLink
            name="ACP Registry"
            repository="https://github.com/agentclientprotocol/registry"
          />
        </div>
        <p class="ext-dir-sub">
          {{ t("仅显示官方目录中提供 npm 包的稳定版。") }}
        </p>
      </div>
      <div class="ext-dir-toolbar fx g8">
        <SearchField
          id="acp-search"
          v-model="query"
          :label="t('搜索 Agent 或 npm 包')"
        />
        <button
          class="btn ext-pill-btn"
          :disabled="loading || installing"
          @click="refresh"
        >
          {{ t("刷新目录") }}
        </button>
      </div>
    </header>
    <section class="ext-dir-section">
      <p class="ext-dir-sub">
        {{
          t(
            "安装和更新会以当前用户身份启动 Agent，检测 ACP、HTTP MCP 和会话恢复。仅安装信任的包。",
          )
        }}
      </p>
    </section>
    <section ref="result" class="ext-dir-section">
      <InstallProgress
        v-if="installing && !activeEntry"
        custom
        :agent="!!pendingSource?.acpPackage"
        :operation="state?.extensionInstallation"
        @cancel="cancelInstall()"
      />
      <p v-if="failure" role="alert" class="acp-error">{{ t(failure) }}</p>
      <p v-if="loading" class="ext-dir-empty">{{ t("加载中…") }}</p>
      <p v-else-if="!matches.length && !failure" class="ext-dir-empty">
        {{ t("未找到匹配的 Agent") }}
      </p>
      <template v-else>
        <article v-for="entry in matches" :key="entry.id" class="acp-entry fx">
          <div class="flex-1 min0">
            <div class="ext-dir-name-line fx">
              <span class="ext-dir-name">{{ entry.name }}</span>
              <span class="ext-badge t11 ink3">{{ entry.version }}</span>
              <ProjectLink
                :name="entry.name"
                :repository="entry.repository"
                :website="entry.website"
              />
            </div>
            <p class="t12 ink2 mt2">{{ entry.description }}</p>
            <code class="t12 ink3">{{
              [entry.package, ...(entry.args || [])].join(" ")
            }}</code>
          </div>
          <InstallProgress
            v-if="entry === activeEntry"
            :button-id="'acp-install-' + entry.id"
            custom
            agent
            :operation="state?.extensionInstallation"
            @cancel="cancelInstall()"
          />
          <button
            v-else-if="extensionOf('acp-' + entry.id)?.installed"
            class="btn ext-pill-btn"
            @click="emit('installed', 'acp-' + entry.id)"
          >
            {{ t("详情") }}
          </button>
          <button
            v-else
            :id="'acp-install-' + entry.id"
            class="btn ext-pill-btn"
            :disabled="installing"
            @click="install(entry)"
          >
            {{ t("安装并检测") }}
          </button>
        </article>
      </template>
    </section>
  </div>
</template>

<style scoped>
.acp-heading,
.ext-dir-name-line {
  flex-wrap: wrap;
}
.ext-dir-toolbar :deep(.search input) {
  padding-right: 10px;
}
.acp-entry {
  gap: 16px;
  padding: 14px 0;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
}
.acp-error {
  overflow-wrap: anywhere;
  color: var(--bad);
}
</style>
