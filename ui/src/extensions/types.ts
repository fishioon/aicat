import type { Component } from "vue";
import type { ExtensionState } from "../generated/mygo";
import type { MenuEntry } from "../state/desktop";

interface ExtensionWorkArea {
  label: string;
  icon: string;
  run: () => void;
}

export interface ExtensionUI {
  iconImage?: string;
  iconLayout?: "macos";
  ReplyAccess?: Component;
  recovery?(
    error: string,
    messages: ExtensionState["statusMessages"],
  ): Component | undefined;
  status?(): { text: string; id?: string } | undefined;
  workArea?(): ExtensionWorkArea | undefined;
  menu?(): MenuEntry[];
  Body?: Component;
  Settings?: Component;
}
