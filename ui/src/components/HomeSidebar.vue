<script setup lang="ts">
import { ref } from "vue";
import { navigate, proxyAddress, shell, state } from "../state/desktop";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
import Icon from "./Icon.vue";
import ProviderIcon from "./ProviderIcon.vue";
const providersOpen = ref(true);
const mcpOpen = ref(true);
</script>
<template>
  <SidebarPanel
    :heading="t('主页')"
    id="module-sidebar"
    :aria-label="t('主页')"
  >
    <template #actions>
      <button
        id="home-add-provider"
        type="button"
        class="icon-btn"
        :aria-label="t('添加供应商')"
        :title="t('添加供应商')"
        @click="navigate('provider', { provider: '' })"
      >
        <Icon name="plus" />
      </button>
    </template>
    <SidebarItem
      id="home-overview"
      :current="shell.route === 'overview'"
      @click="navigate('overview')"
      :label="t('概览与用量')"
    >
      <template #icon> <Icon name="usage" /></template>
    </SidebarItem>
    <SidebarItem
      id="home-connect"
      :current="shell.route === 'connect'"
      @click="navigate('connect')"
      :label="t('接入 Agent')"
    >
      <template #icon> <Icon name="plug" /></template>
    </SidebarItem>
    <SidebarGroup
      :label="t('供应商')"
      :expanded="providersOpen"
      :count="state?.providers.length ?? 0"
      @toggle="providersOpen = !providersOpen"
    >
      <div class="side-group-list">
        <SidebarItem
          v-for="p in state?.providers"
          :key="p.id"
          :data-provider-id="p.id"
          :current="shell.route === 'provider' && shell.provider === p.id"
          @click="navigate('provider', { provider: p.id })"
          :label="p.name"
        >
          <template #icon>
            <ProviderIcon fallback="server" :image="p.icon"
          /></template>
          <i
            class="side-dot"
            :class="{
              healthy: !p.syncing && !p.models.error && p.models.syncedAt,
            }"
            :title="
              p.syncing
                ? t('正在同步…')
                : p.models.error
                  ? t('需要处理')
                  : p.models.syncedAt
                    ? t('已连通')
                    : t('尚未同步')
            "
          ></i>
          <span class="count num"
            >{{ p.enabled.length }}/{{ p.models.models.length }}</span
          >
        </SidebarItem>
      </div>
    </SidebarGroup>
    <SidebarGroup
      :label="t('MCP 服务')"
      :expanded="mcpOpen"
      :count="state?.mcpServices.length ?? 0"
      @toggle="mcpOpen = !mcpOpen"
    >
      <div class="side-group-list">
        <SidebarItem
          v-for="s in state?.mcpServices"
          :key="s.name"
          :data-mcp-target="s.name"
          :current="shell.route === 'mcp' && shell.mcp === s.name"
          @click="navigate('mcp', { mcp: s.name })"
          :label="s.name"
        >
          <template #icon><Icon name="plug" /></template>
          <i
            class="side-dot"
            :class="{ healthy: s.ready }"
            :title="
              s.ready
                ? t('已连接')
                : s.needsReauth
                  ? t('需要重新授权')
                  : s.enabled
                    ? t('未连接')
                    : t('已停用')
            "
          ></i>
          <span class="count num">{{ s.tools.length }}</span>
        </SidebarItem>
      </div>
    </SidebarGroup>
    <SidebarItem
      id="home-add-mcp"
      :current="shell.route === 'mcp' && shell.mcp === ''"
      @click="navigate('mcp', { mcp: '' })"
      :label="t('添加 MCP 服务')"
    >
      <template #icon><Icon name="plus" /></template>
    </SidebarItem>

    <template #footer>
      <button
        class="btn ghost code home-address"
        :title="proxyAddress()"
        @click="copy('home-address', proxyAddress())"
      >
        {{ proxyAddress() }}
      </button>
    </template>
  </SidebarPanel>
</template>
