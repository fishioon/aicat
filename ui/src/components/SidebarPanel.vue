<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import { t } from "../i18n";
import Icon from "./Icon.vue";

const props = defineProps<{
  heading: string;
  search?: { id: string; label: string };
}>();
const query = defineModel<string>("query", { default: "" });
const searchOpen = ref(false);
const searchInput = ref<HTMLInputElement | null>(null);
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
  <aside class="side">
    <div class="side-head">
      <span class="side-head-title">{{ heading }}</span>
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
      <label class="search">
        <Icon name="search" />
        <input
          :id="search.id"
          ref="searchInput"
          v-model="query"
          class="field"
          :aria-label="search.label"
          :placeholder="search.label"
          autocomplete="off"
          spellcheck="false"
          @focus="searchOpen = true"
          @keydown.esc.stop.prevent="closeSearch"
        />
      </label>
    </div>
    <div class="side-scroll">
      <slot />
    </div>
    <footer v-if="$slots.footer" class="side-foot">
      <slot name="footer" />
    </footer>
  </aside>
</template>
