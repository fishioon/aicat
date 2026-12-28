import { ref } from "vue";
import type { RoomPatch, View } from "../generated/mygo";
import { host } from "../host";
import { t } from "../i18n";
import { confirmDestructive, problem, say } from "./desktop";

export function useRoomActions() {
  const saving = ref(false);
  async function save(operation: () => Promise<void>) {
    if (saving.value) return false;
    saving.value = true;
    try {
      await operation();
      return true;
    } catch (error) {
      problem(error);
      return false;
    } finally {
      saving.value = false;
    }
  }

  function updateSettings(roomID: string, patch: RoomPatch, message: string) {
    return save(async () => {
      await host.updateRoomSettings(roomID, patch);
      say(message);
    });
  }

  function updateAccountTriggers(
    id: string,
    kind: string,
    patch: RoomPatch,
    message: string,
  ) {
    return save(async () => {
      await host.updateAccountTriggers(id, kind, patch);
      say(message);
    });
  }

  function toggleSchedule(item: View, enabled: boolean) {
    return save(async () => {
      const updated = await host.setScheduleEnabled(
        item.room_id,
        item.id,
        enabled,
      );
      say(t(updated.schedule.enabled ? "定时规则已启用" : "定时规则已停用"));
    });
  }

  function removeSchedule(item: View, message: string, removed?: () => void) {
    if (saving.value) return;
    confirmDestructive(t("删除定时规则"), message, () =>
      save(async () => {
        await host.deleteSchedule(item.room_id, item.id);
        removed?.();
        say(t("定时规则已删除"));
      }),
    );
  }

  return {
    saving,
    updateAccountTriggers,
    updateSettings,
    toggleSchedule,
    removeSchedule,
  };
}
