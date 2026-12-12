<script setup lang="ts">
import { isWindows, shell, sidebarId } from "../state/desktop";
import SidebarToggle from "./SidebarToggle.vue";
import SearchField from "./SearchField.vue";
import { computed, nextTick, ref } from "vue";
import { t } from "../i18n";
import Icon from "./Icon.vue";

const props = defineProps<{
  id: string;
  heading: string;
  search?: { id: string; label: string };
}>();
const query = defineModel<string>("query", { default: "" });
const scroll = ref<HTMLElement>();
defineExpose({ scrollToTop: () => scroll.value?.scrollTo(0, 0) });
const searchOpen = ref(false);
const searchInput = ref<InstanceType<typeof SearchField> | null>(null);
const searchButton = ref<HTMLButtonElement | null>(null);
const searching = computed(() => searchOpen.value || !!query.value);
const searchLabel = computed(() =>
  searching.value ? t("关闭搜索") : props.search?.label,
);

async function toggleSearch() {
  if (searching.value) {
    closeSearch();
    return;
  }
  searchOpen.value = true;
  await nextTick();
  searchInput.value?.focus();
}

function closeSearch() {
  query.value = "";
  searchOpen.value = false;
  searchButton.value?.focus();
}
</script>

<template>
  <aside :id="id" class="side">
    <div class="side-head">
      <span class="side-head-title">{{ heading }}</span>
      <SidebarToggle
        v-if="isWindows && !shell.sidebarHidden && id === sidebarId"
      />
      <div v-if="search || $slots.actions" class="side-head-acts">
        <button
          v-if="search"
          :id="search.id + '-toggle'"
          ref="searchButton"
          type="button"
          class="icon-btn"
          :aria-label="searchLabel"
          :title="searchLabel"
          :aria-controls="search.id"
          :aria-expanded="searching"
          @click="toggleSearch"
        >
          <Icon :name="searching ? 'x' : 'search'" />
        </button>
        <slot name="actions" />
      </div>
    </div>
    <div v-if="search" v-show="searching" class="side-search">
      <SearchField
        :id="search.id"
        ref="searchInput"
        v-model="query"
        :label="search.label"
        @focus="searchOpen = true"
        @escape.stop.prevent="closeSearch"
      />
    </div>
    <slot name="filters" />
    <div ref="scroll" class="side-scroll">
      <slot />
    </div>
    <footer v-if="$slots.footer" class="side-foot">
      <slot name="footer" />
    </footer>
  </aside>
</template>
