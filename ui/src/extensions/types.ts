import type { Component } from "vue";
import type { MenuEntry } from "../state/desktop";

export interface ExtensionWorkArea {
  label: string;
  icon: string;
  run: () => void;
}

export interface ExtensionUI {
  icon?: string;
  iconImage?: string;
  iconImageDark?: string;
  status?(): { text: string; id?: string } | undefined;
  workAreas?(): ExtensionWorkArea[];
  menu?(): MenuEntry[];
  Body?: Component;
  Settings?: Component;
  Diagnostics?: Component;
}
