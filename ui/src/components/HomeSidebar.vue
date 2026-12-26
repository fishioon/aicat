<script setup lang="ts">
import { ref } from "vue";
import { navigate, proxyAddress, shell, state } from "../state/desktop";
import { copy } from "../state/traffic";
import { t } from "../i18n";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
import IconButton from "./IconButton.vue";
import Icon from "./Icon.vue";
import ProviderIcon from "./ProviderIcon.vue";
import { visibleAccounts, openProvider } from "../state/room-models";
const providersOpen = ref(true);
</script>
<template>
  <SidebarPanel
    :heading="t('主页')"
    id="module-sidebar"
    :aria-label="t('主页')"
  >
    <SidebarItem
      id="home-overview"
      :current="shell.route === 'overview'"
      @click="navigate('overview')"
      :label="t('概览与用量')"
    >
      <template #icon> <Icon name="usage" /></template>
    </SidebarItem>
    <SidebarGroup
      :label="t('供应商')"
      :expanded="providersOpen"
      :count="(state?.providers.length ?? 0) + visibleAccounts.length"
      @toggle="providersOpen = !providersOpen"
    >
      <template #actions>
        <IconButton
          id="connect-provider"
          icon="plus"
          :label="t('添加供应商')"
          @click="navigate('provider', { provider: '' })"
        />
      </template>
      <div class="side-group-list">
        <SidebarItem
          v-for="{ account: p } in visibleAccounts"
          :key="p.id"
          :data-provider-id="p.id"
          :current="shell.route === 'provider' && shell.provider === p.id"
          :label="p.name"
          @click="openProvider(p.id)"
        >
          <template #icon><ProviderIcon fallback="person" /></template>
          <span v-if="p.checking" class="dim">{{ t("正在检查…") }}</span>
          <template v-else-if="p.models.length"
            ><i class="side-dot healthy" :title="t('已连通')"></i
            ><span class="count num"
              >{{ p.enabled.length }}/{{ p.models.length }}</span
            ></template
          >
          <span v-else class="dim">{{
            p.linked ? t("需要处理") : t("未登录")
          }}</span>
        </SidebarItem>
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
