import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { baseParse, NodeTypes } from "@vue/compiler-dom";
import { parse } from "vue/compiler-sfc";

const root = fileURLToPath(new URL("../src/", import.meta.url));
const owners = new Map([
  ["main-header", "MainHeader"],
  ["mh-left", "MainHeader"],
  ["mh-right", "MainHeader"],
  ["mh-title", "MainHeader"],
  ["search", "SearchField"],
  ["switch", "ToggleSwitch"],
  ["side-head", "SidebarPanel"],
  ["side-search", "SidebarPanel"],
  ["side-scroll", "SidebarPanel"],
  ["side-foot", "SidebarPanel"],
  ["side-group", "SidebarGroup"],
  ["side-group-btn", "SidebarGroup"],
  ["side-item", "SidebarItem"],
]);
const diagnostics = [];

function inspect(node, file, offset) {
  if (node.type === NodeTypes.ELEMENT) {
    const required = new Set();
    for (const prop of node.props) {
      if (prop.type !== NodeTypes.ATTRIBUTE) continue;
      if (prop.name === "class") {
        for (const name of (prop.value?.content ?? "").split(/\s+/)) {
          if (owners.has(name)) required.add(owners.get(name));
        }
      }
      if (prop.name === "role" && prop.value?.content === "switch") {
        required.add("ToggleSwitch");
      }
    }
    for (const owner of required) {
      if (relative(root, file) !== `components/${owner}.vue`) {
        diagnostics.push(`${relative(root, file)}:${node.loc.start.line + offset}: Use <${owner}> instead of duplicating its markup.`);
      }
    }
  }
  for (const child of node.children ?? []) inspect(child, file, offset);
}

function walk(directory) {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const file = join(directory, entry.name);
    if (entry.isDirectory()) walk(file);
    else if (entry.isFile() && entry.name.endsWith(".vue")) {
      const { descriptor, errors } = parse(readFileSync(file, "utf8"), { filename: file });
      if (errors.length) throw new Error(`${relative(root, file)}: ${errors.join("; ")}`);
      if (descriptor.template) {
        inspect(baseParse(descriptor.template.content), file, descriptor.template.loc.start.line - 1);
      }
    }
  }
}

walk(root);
if (diagnostics.length) {
  console.error(diagnostics.join("\n"));
  process.exitCode = 1;
} else console.log("Shared UI markup ownership checked.");
