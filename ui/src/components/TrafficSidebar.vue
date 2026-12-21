<script setup lang="ts">
import { reactive } from "vue";
import {
  shell,
  navigate,
  popup,
  state,
  type TrafficFilter,
} from "../state/desktop";
import { groups } from "../state/sidebar";
import { recordCount, pinDomain } from "../state/traffic";
import { t } from "../i18n";
import Icon from "./Icon.vue";
import SidebarPanel from "./SidebarPanel.vue";
import SidebarItem from "./SidebarItem.vue";
import SidebarGroup from "./SidebarGroup.vue";
const expanded = reactive(new Set(["pins", "domains", "apps"]));
function toggle(key: string) {
  if (expanded.has(key)) expanded.delete(key);
  else expanded.add(key);
}
function choose(filter: TrafficFilter) {
  if (
    shell.trafficFilter?.group !== filter?.group ||
    shell.trafficFilter?.key !== filter?.key
  )
    navigate("traffic", { trafficFilter: filter });
}
function domainMenu(event: MouseEvent, domain: string) {
  event.preventDefault();
  popup({ x: event.clientX, y: event.clientY }, [
    {
      label: state.value?.pinnedDomains.includes(domain) ? "取消固定" : "固定",
      requiresIdle: true,
      run: () => pinDomain(domain),
    },
  ]);
}
</script>

<template>
  <SidebarPanel
    id="traffic-sidebar"
    :heading="t('流量')"
    :aria-label="t('筛选')"
  >
    <SidebarItem
      id="all-domains"
      class="all-requests"
      :label="t('全部请求')"
      :current="!shell.trafficFilter"
      @click="choose(null)"
    >
      <template #icon><Icon name="requests" /></template>
      <span class="count num">{{ recordCount }}</span>
    </SidebarItem>
    <div id="domains">
      <SidebarGroup
        v-for="group in groups"
        :key="group.key"
        :data-group="group.key"
        :label="t(group.title, {}, 'traffic-sidebar')"
        :expanded="expanded.has(group.key)"
        :count="group.items.length"
        :count-id="group.key === 'domains' ? 'domain-count' : undefined"
        @toggle="$event.detail < 2 && toggle(group.key)"
      >
        <ul class="side-group-list">
          <li v-for="item in group.items" :key="item.key">
            <SidebarItem
              :label="item.label"
              :current="
                shell.trafficFilter?.group === group.key &&
                shell.trafficFilter.key === item.key
              "
              :data-app="group.key === 'apps' ? item.key : undefined"
              :data-host="group.key !== 'apps' ? item.key : undefined"
              @click="choose({ group: group.key, key: item.key })"
              @contextmenu="
                group.key !== 'apps' && domainMenu($event, item.key)
              "
            >
              <template #icon>
                <Icon :name="group.key === 'apps' ? 'application' : 'domain'" />
              </template>
              <i
                v-if="item.errors"
                class="sd bad"
                :title="t('{n} 个出错', { n: item.errors })"
              ></i>
              <span class="count num">{{ item.count }}</span>
            </SidebarItem>
          </li>
        </ul>
      </SidebarGroup>
    </div>
  </SidebarPanel>
</template>
