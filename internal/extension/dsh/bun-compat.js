// DSH 0.4.0-rc.1 reaches into V8 to install its per-profile package resolver.
// Supply the loader interface used by ACP, keeping DSH's routing decisions.
// See https://github.com/deepseek-ai/deepseek-harness/discussions/15197
import { plugin } from "bun";
import { readFileSync } from "node:fs";
import { Module, isBuiltin } from "node:module";
import { dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

function resolve(specifier, parent) {
  if (isBuiltin(specifier) || specifier.startsWith("bun:")) {
    return { url: specifier, format: "builtin" };
  }
  const base = parent ? dirname(fileURLToPath(parent)) : process.cwd();
  const url = specifier.startsWith("file:")
    ? specifier
    : pathToFileURL(Bun.resolveSync(specifier, base)).href;
  const format = url.endsWith(".json") ? "json" : url.endsWith(".cjs") ? "commonjs" : "module";
  return { url, format };
}

const esm = {
  version: "v2",
  resolveSync(parent, { specifier }) {
    return resolve(specifier, parent);
  },
  async import(specifier, parent, attributes) {
    const { url } = this.resolveSync(parent, { specifier, attributes });
    return import(url);
  },
};

export function loaders() {
  return {
    esm,
    esmDefaultResolve: (specifier, context) => resolve(specifier, context.parentURL),
    esmConditions: ["bun", "node", "import", "default"],
    cjs: Module,
    cjsConditions: new Set(["bun", "node", "require", "default"]),
    modern: true,
  };
}

plugin({
  name: "aicat-dsh-acp",
  setup(build) {
    // Adapt the installed bundle in memory only, before DSH boots its profile.
    const filter = /@deepseek-ai[/\\]dsh-app-boot[/\\]lib[/\\]index\.js$/;
    build.onLoad({ filter }, ({ path }) => {
      const source = readFileSync(path, "utf8");
      const entry = "function internalModules() {";
      if (!source.includes(entry)) throw new Error("Unsupported DSH boot module");
      // Cordis captures the loader when constructing the host, before it
      // calls internalModules() to install the profile's resolution hooks.
      const binding = `import { loaders as aicatLoaders } from ${JSON.stringify(import.meta.path)};
        const aicatModules = aicatLoaders();
        ModuleLoader.fromInternal = () => aicatModules.esm;
`;
      return {
        loader: "js",
        contents: binding + source.replace(entry, entry + "return aicatModules;"),
      };
    });
  },
});
