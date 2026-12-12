import { ref, shallowRef, watch } from "vue";

// Changing the selection starts a new read immediately. Updates for the
// same selection share one in-flight request and one pending refresh.
export function useList<T>(
  read: (id: string) => Promise<T[]>,
  revision: () => number | undefined,
  selection: () => string | undefined = () => "",
) {
  const items = shallowRef<T[]>([]);
  const loading = ref(false);
  const error = ref("");
  const retry = ref(0);

  watch(
    selection,
    (id, _, onCleanup) => {
      items.value = [];
      loading.value = false;
      error.value = "";
      if (id === undefined) return;
      let active = true;
      let pending = false;
      const refresh = async () => {
        pending = true;
        if (loading.value) return;
        loading.value = true;
        while (pending && active) {
          pending = false;
          try {
            const result = await read(id);
            if (!active) return;
            items.value = result;
            error.value = "";
          } catch (e) {
            if (active) error.value = String(e);
          }
        }
        if (active) loading.value = false;
      };
      const stop = watch([revision, retry], refresh, { immediate: true });
      onCleanup(() => {
        active = false;
        stop();
      });
    },
    { immediate: true },
  );
  return { items, loading, error, reload: () => retry.value++ };
}
