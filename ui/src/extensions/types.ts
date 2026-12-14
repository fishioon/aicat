import type { Component } from "vue";
import type { MenuEntry } from "../state/desktop";

interface ExtensionWorkArea {
  label: string;
  icon: string;
  run: () => void;
}

export interface ExtensionUI {
  iconImage?: string;
  status?(): { text: string; id?: string } | undefined;
  workArea?(): ExtensionWorkArea | undefined;
  menu?(): MenuEntry[];
  Body?: Component;
  Settings?: Component;
}
